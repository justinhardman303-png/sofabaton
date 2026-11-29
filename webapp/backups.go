package webapp

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/brunoga/sofabaton/dump"
	"github.com/brunoga/sofabaton/hub"
)

// Backups Baton keeps on its own, in Options.Backups.
const (
	// nightlyKeep is how many nightly backups are kept, and changeKeep
	// how many taken before a restore or on request.
	nightlyKeep = 14
	otherKeep   = 10
	// nightlyHour is the hour (local time) from which the nightly backup
	// is taken; it is taken later when the hub cannot be reached then.
	nightlyHour = 3
)

// backupFile is a backup in the list.
type backupFile struct {
	Name string    `json:"name"`
	Time time.Time `json:"time"`
	Size int64     `json:"size"`
	// Kind is "nightly", "before-restore" or "manual".
	Kind string `json:"kind"`
}

// dumpHub reads the whole hub as a backup.
func (s *Server) dumpHub(ctx context.Context, c *hub.Client) ([]byte, string, error) {
	d, err := dump.ReadProgress(ctx, c, "sbx serve "+s.opts.Version, io.Discard, nil)
	if err != nil {
		return nil, "", err
	}
	var buf bytes.Buffer
	if err := d.Write(&buf); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), c.Info().Name, nil
}

// saveBackup keeps a backup in the backups' directory, dropping the
// oldest of its kind past the number kept.
func (s *Server) saveBackup(kind string, data []byte, hubName string) (string, error) {
	if s.opts.Backups == "" {
		return "", errNoBackups
	}
	name := fmt.Sprintf("%s-%s-%s.json", kind, safeName(hubName), time.Now().Format("2006-01-02-150405"))
	if err := writeFileAtomic(filepath.Join(s.opts.Backups, name), data); err != nil {
		return "", err
	}
	keep := otherKeep
	if kind == "nightly" {
		keep = nightlyKeep
	}
	var mine []backupFile
	for _, b := range s.backupFiles() {
		if b.Kind == kind {
			mine = append(mine, b)
		}
	}
	for _, b := range mine[min(keep, len(mine)):] {
		_ = os.Remove(filepath.Join(s.opts.Backups, b.Name))
	}
	return name, nil
}

// backupFiles lists the backups kept, newest first.
func (s *Server) backupFiles() []backupFile {
	res := []backupFile{}
	if s.opts.Backups == "" {
		return res
	}
	ents, err := os.ReadDir(s.opts.Backups)
	if err != nil {
		return res
	}
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".json") || n == "changes.json" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		kind := "manual"
		for _, k := range []string{"nightly", "before-restore"} {
			if strings.HasPrefix(n, k+"-") {
				kind = k
			}
		}
		res = append(res, backupFile{Name: n, Time: info.ModTime(), Size: info.Size(), Kind: kind})
	}
	slices.SortFunc(res, func(a, b backupFile) int { return b.Time.Compare(a.Time) })
	return res
}

// nightly takes a backup of the hub each night, from nightlyHour, until
// the server closes.
func (s *Server) nightly() {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
		}
		if !s.hubAddr().IsValid() || !s.nightlyDue(time.Now()) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		var data []byte
		var name string
		err := s.conn.doPriority(ctx, true, true, func(c *hub.Client) error {
			var err error
			data, name, err = s.dumpHub(ctx, c)
			return err
		})
		cancel()
		if err == nil {
			_, err = s.saveBackup("nightly", data, name)
		}
		if err != nil && s.opts.Log != nil {
			s.opts.Log.Printf("the nightly backup: %v", err)
		}
	}
}

// nightlyDue says whether a nightly backup is to be taken now: none was
// taken since the last nightlyHour.
func (s *Server) nightlyDue(now time.Time) bool {
	since := time.Date(now.Year(), now.Month(), now.Day(), nightlyHour, 0, 0, 0, now.Location())
	if now.Before(since) {
		since = since.AddDate(0, 0, -1)
	}
	for _, b := range s.backupFiles() {
		if b.Kind == "nightly" {
			return b.Time.Before(since)
		}
	}
	return true
}

func (s *Server) backupList(*http.Request) (any, error) {
	return struct {
		Kept  bool         `json:"kept"`
		Files []backupFile `json:"files"`
	}{s.opts.Backups != "", s.backupFiles()}, nil
}

// backupNow takes a backup and keeps it.
func (s *Server) backupNow(r *http.Request) (any, error) {
	if s.opts.Backups == "" {
		return nil, errNoBackups
	}
	var data []byte
	var name string
	err := s.read(r, func(ctx context.Context, c *hub.Client) error {
		var err error
		data, name, err = s.dumpHub(ctx, c)
		return err
	})
	if err != nil {
		return nil, err
	}
	file, err := s.saveBackup("manual", data, name)
	if err != nil {
		return nil, err
	}
	return map[string]string{"name": file}, nil
}

// backupGet sends a kept backup.
func (s *Server) backupGet(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if s.opts.Backups == "" || name != filepath.Base(name) || !strings.HasSuffix(name, ".json") || name == "changes.json" {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(filepath.Join(s.opts.Backups, name)) //nolint:gosec // G304: a file of the backups folder, checked above
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	}
	_, _ = w.Write(data)
}
