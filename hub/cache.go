package hub

import (
	"fmt"
	"sync"
	"time"

	"github.com/brunoga/sofabaton/wire"
)

// ReadCache keeps the hub's answers to reads, so reading the same thing
// again does not ask the hub, which answers slowly (a device's profile
// takes a request per command). It is shared by the clients given it
// (Options.Cache), so it outlives a connection.
//
// Any frame a client sends that may change the hub's configuration
// clears it: every family but the reads and the ones that only run
// something (a command, a macro, learning). Entries also expire: the
// device and activity lists after ListTTL, as the hub keeps their power
// state in them, the rest after TTL, as another app may change the hub.
type ReadCache struct {
	// TTL and ListTTL default to 10 minutes and 30 seconds.
	TTL, ListTTL time.Duration

	mu sync.Mutex
	m  map[string]cached
}

type cached struct {
	bodies [][]byte
	err    error
	at     time.Time
	list   bool
}

// Clear forgets everything.
func (rc *ReadCache) Clear() {
	rc.mu.Lock()
	rc.m = nil
	rc.mu.Unlock()
}

func cacheKey(req wire.Frame, fam wire.Family) string {
	return fmt.Sprintf("%02x/%02x/%x", byte(req.Family), byte(fam), req.Payload)
}

// ExpireLists forgets the device and activity lists read more than age
// ago, for a read that needs their power state fresh.
func (rc *ReadCache) ExpireLists(age time.Duration) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	for k, e := range rc.m {
		if e.list && time.Since(e.at) > age {
			delete(rc.m, k)
		}
	}
}

func (rc *ReadCache) get(req wire.Frame, fam wire.Family) ([][]byte, error, bool) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	e, ok := rc.m[cacheKey(req, fam)]
	if !ok {
		return nil, nil, false
	}
	ttl, list := rc.TTL, rc.ListTTL
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	if list <= 0 {
		list = 30 * time.Second
	}
	if e.list {
		ttl = list
	}
	if time.Since(e.at) > ttl {
		delete(rc.m, cacheKey(req, fam))
		return nil, nil, false
	}
	out := make([][]byte, len(e.bodies))
	for i, b := range e.bodies {
		out[i] = append([]byte(nil), b...)
	}
	return out, e.err, true
}

func (rc *ReadCache) put(req wire.Frame, fam wire.Family, bodies [][]byte, err error) {
	keep := make([][]byte, len(bodies))
	for i, b := range bodies {
		keep[i] = append([]byte(nil), b...)
	}
	list := req.Family == wire.FamReqDevices || req.Family == wire.FamReqActivities
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.m == nil {
		rc.m = map[string]cached{}
	}
	rc.m[cacheKey(req, fam)] = cached{bodies: keep, err: err, at: time.Now(), list: list}
}

// keepsCache lists the families sent to the hub that change nothing it
// holds: reads, and running a command, a macro or learning.
var keepsCache = map[wire.Family]bool{
	wire.FamReqBanner: true, wire.FamReqDevices: true, wire.FamReqActivities: true,
	wire.FamReqActivityMap: true, wire.FamReqButtons: true, wire.FamReqCommands: true,
	wire.FamReqBlob: true, wire.FamReqMacros: true, wire.FamReqOrder: true,
	wire.FamReqActivityInputs: true, wire.FamReqIdleBehavior: true, wire.FamReqVersion: true,
	wire.FamReqRemoteList: true, wire.FamReqHubName: true, wire.FamReqMatterCode: true,
	wire.FamReqMatterDevice: true, wire.FamHubMQTTStatus: true,
	wire.FamRunMacro: true, wire.FamActivate: true, wire.FamFindRemote: true,
	wire.FamLearnEnter: true, wire.FamLearnExit: true, wire.FamRFLearn: true,
}
