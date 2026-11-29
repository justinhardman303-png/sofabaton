package webapp

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/brunoga/sofabaton/irfile"
	"github.com/brunoga/sofabaton/irsource"
)

// IR code search: the public databases of IR code files (Flipper-IRDB and
// irdb), searched by maker and model, and a file's codes made into a
// device's commands, to start a device from or to add to one.

// irIndexFor is how long a database's list of files is kept.
const irIndexFor = 24 * time.Hour

type irIndex struct {
	mu      sync.Mutex
	entries map[irsource.Source][]irsource.Entry
	read    map[irsource.Source]time.Time
}

// IRSources, when set, replaces the databases' lists and files: for
// tests and the demo.
type IRSources struct {
	Index func(ctx context.Context, s irsource.Source) ([]irsource.Entry, error)
	Fetch func(ctx context.Context, e irsource.Entry) ([]byte, error)
}

func (s *Server) irIndexes(ctx context.Context) ([]irsource.Entry, []string) {
	s.ir.mu.Lock()
	defer s.ir.mu.Unlock()
	if s.ir.entries == nil {
		s.ir.entries, s.ir.read = map[irsource.Source][]irsource.Entry{}, map[irsource.Source]time.Time{}
	}
	var all []irsource.Entry
	var failed []string
	for _, src := range irsource.Sources {
		if time.Since(s.ir.read[src]) > irIndexFor {
			var es []irsource.Entry
			var err error
			if s.opts.IR != nil && s.opts.IR.Index != nil {
				es, err = s.opts.IR.Index(ctx, src)
			} else {
				es, err = irsource.Index(ctx, nil, src)
			}
			if err != nil {
				if s.opts.Log != nil {
					s.opts.Log.Printf("reading %s's list: %v", src, err)
				}
				failed = append(failed, string(src))
			} else {
				s.ir.entries[src], s.ir.read[src] = es, time.Now()
			}
		}
		all = append(all, s.ir.entries[src]...)
	}
	return all, failed
}

// irSearch finds code files by words of the maker, kind and model.
func (s *Server) irSearch(r *http.Request) (any, error) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		return nil, bad("type a maker or a model to look for")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	all, failed := s.irIndexes(ctx)
	if len(all) == 0 {
		return nil, &userError{msg: "The code databases cannot be reached right now. Check that the computer running Baton is online, then try again.", err: errNotFound}
	}
	type entryView struct {
		irsource.Entry
		Name string `json:"name"`
		Type string `json:"type"`
	}
	res := struct {
		Results []entryView `json:"results"`
		Failed  []string    `json:"failed"`
		Credits []string    `json:"credits"`
	}{Results: []entryView{}, Failed: failed}
	if res.Failed == nil {
		res.Failed = []string{}
	}
	for _, e := range irsource.Search(all, q, 60) {
		res.Results = append(res.Results, entryView{Entry: e, Name: e.Name(), Type: e.Type()})
	}
	for _, src := range irsource.Sources {
		res.Credits = append(res.Credits, irsource.Credit(src))
	}
	return res, nil
}

// irFetch reads a code file of a database and makes it a device's
// profile, each command complete in itself (its IR protocol with it), so
// commands can be added to another device.
func (s *Server) irFetch(r *http.Request) (any, error) {
	var e irsource.Entry
	if err := decode(r, &e); err != nil {
		return nil, err
	}
	if e.Path == "" || (e.Source != irsource.IRDB && e.Source != irsource.Flipper) {
		return nil, bad("say which file of which database")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	var data []byte
	var err error
	if s.opts.IR != nil && s.opts.IR.Fetch != nil {
		data, err = s.opts.IR.Fetch(ctx, e)
	} else {
		data, err = irsource.Fetch(ctx, nil, e)
	}
	if err != nil {
		return nil, &userError{msg: "That file could not be fetched. Try again in a moment.", err: err}
	}
	sigs, err := irfile.Read(e.File(), bytes.NewReader(data))
	if err != nil {
		return nil, bad("%v", err)
	}
	d, skipped := irfile.Device(e.Name(), sigs)
	if len(d.Commands) == 0 {
		return nil, bad("none of the file's %d codes can be sent by the hub", len(sigs))
	}
	d.Brand = e.Brand
	for i := range d.Commands {
		if c := &d.Commands[i]; c.Code != nil && c.IR == nil && d.IR != nil {
			ir := *d.IR
			c.IR = &ir
		}
	}
	v, err := deviceView(d)
	if err != nil {
		return nil, err
	}
	res := struct {
		profileView
		Skipped []string `json:"skipped"`
		Credit  string   `json:"credit"`
	}{profileView: v, Skipped: []string{}, Credit: irsource.Credit(e.Source)}
	for _, k := range skipped {
		res.Skipped = append(res.Skipped, k.Name+": "+k.Why)
	}
	return res, nil
}
