package downloader

import (
	"sync"
	"weak"

	"github.com/hobeone/gonzbd/internal/job"
)

// articleKey identifies one article of one job instance for try-list and
// in-flight tracking.
//
// The instance is part of the key, not the job ID alone. A retry registers a
// new *job.Job under the same ID while a fetch for the removed instance can
// still be running, and on an ID key that fetch's completion decremented the
// retry's in-flight count and unmarked or cleared the retry's try-list (#665).
// On an instance key it reaches only its own entries.
//
// The instance is held weakly so that an entry left behind by an instance
// does not keep its job and manifest reachable. Weak pointers compare equal
// only when made from the same pointer, even after the object is reclaimed,
// so a later instance cannot alias an earlier one's entry.
//
// jobID is kept beside the instance so the reaper can ask the dispatcher
// which instance is registered under it (Downloader.reapTracker). keyFor
// derives both from one *job.Job, so they cannot disagree.
//
// artIdx rather than the Message-ID because it is the identifier the manifest
// already assigns, it is unique within a job by construction, and it cannot be
// absent. Two jobs sharing a Message-ID therefore have separate entries.
type articleKey struct {
	jobID  string
	inst   weak.Pointer[job.Job]
	artIdx int32
}

// keyFor is the constructor of articleKey. Its zero value, a nil instance,
// is unreachable through it: j.ID() dereferences j.
// `git grep -n 'articleKey{' -- 'internal/downloader/*.go' ':(exclude)*_test.go'`
// finds 2: the literal below, and this comment quoting the pattern.
func keyFor(j *job.Job, artIdx int32) articleKey {
	return articleKey{jobID: j.ID(), inst: weak.Make(j), artIdx: artIdx}
}

// dispatchTracker encapsulates in-memory tracking of article fetch attempts
// and active in-flight requests. Exposes Lock/Unlock to support compound
// read-decide-write transactions in tryDispatch, while worker updates
// (decrement, unmark, clear) are self-locking.
type dispatchTracker struct {
	mu       sync.Mutex
	tryList  map[articleKey]serverMask
	inFlight map[articleKey]int
	// faults counts an article's connection faults per server index; see
	// UnmarkTriedAfterFault.
	faults map[articleKey]map[int]int
}

func newDispatchTracker() *dispatchTracker {
	return &dispatchTracker{
		tryList:  make(map[articleKey]serverMask),
		inFlight: make(map[articleKey]int),
		faults:   make(map[articleKey]map[int]int),
	}
}

// Lock acquires the tracker's lock. Used for compound transactions in tryDispatch.
func (m *dispatchTracker) Lock() { m.mu.Lock() }

// Unlock releases the tracker's lock.
func (m *dispatchTracker) Unlock() { m.mu.Unlock() }

// InFlightLocked returns the active request count for the key.
// Caller must hold Lock().
func (m *dispatchTracker) InFlightLocked(key articleKey) int {
	return m.inFlight[key]
}

// IncrementInFlightLocked increments the active request count for the key.
// Caller must hold Lock().
func (m *dispatchTracker) IncrementInFlightLocked(key articleKey) {
	m.inFlight[key]++
}

// DecrementInFlight decrements the active request count for the key.
// Self-locking.
func (m *dispatchTracker) DecrementInFlight(key articleKey) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inFlight[key] <= 1 {
		delete(m.inFlight, key)
		return
	}
	m.inFlight[key]--
}

// TryListLocked returns the server tried mask for the key.
// Caller must hold Lock().
func (m *dispatchTracker) TryListLocked(key articleKey) (serverMask, bool) {
	mask, ok := m.tryList[key]
	return mask, ok
}

// SetTriedLocked updates the server tried mask for the key.
// Caller must hold Lock().
func (m *dispatchTracker) SetTriedLocked(key articleKey, mask serverMask) {
	m.tryList[key] = mask
}

// UnmarkTried removes a server from the tried mask for the key.
// Self-locking.
func (m *dispatchTracker) UnmarkTried(key articleKey, serverIdx int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mask, ok := m.tryList[key]
	if !ok {
		return
	}
	mask.unset(serverIdx)
	if mask.isEmpty() {
		delete(m.tryList, key)
	} else {
		m.tryList[key] = mask
	}
}

// maxConnFaultsPerArticle is how many connection faults one article may
// suffer on one server before that server counts as tried for it. SABnzbd's
// max_art_tries default is the same figure.
const maxConnFaultsPerArticle = 3

// UnmarkTriedAfterFault is UnmarkTried for a fetch that ended in a connection
// fault, bounded per article and server: the article's
// maxConnFaultsPerArticle-th fault on serverIdx leaves serverIdx marked
// instead, so an article that faults every time moves on to the next server,
// or to ErrNoServersLeft, rather than being retried on this one without end.
// Faults on one server do not count toward another's bound. It reports
// whether serverIdx was left marked. Self-locking.
func (m *dispatchTracker) UnmarkTriedAfterFault(key articleKey, serverIdx int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	perServer := m.faults[key]
	if perServer == nil {
		perServer = make(map[int]int)
		m.faults[key] = perServer
	}
	perServer[serverIdx]++
	if perServer[serverIdx] >= maxConnFaultsPerArticle {
		delete(perServer, serverIdx)
		if len(perServer) == 0 {
			delete(m.faults, key)
		}
		return true
	}
	mask, ok := m.tryList[key]
	if !ok {
		return false
	}
	mask.unset(serverIdx)
	if mask.isEmpty() {
		delete(m.tryList, key)
	} else {
		m.tryList[key] = mask
	}
	return false
}

// ClearTried removes the entire tried mask entry for the key, and its
// connection-fault count. Self-locking.
func (m *dispatchTracker) ClearTried(key articleKey) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.tryList, key)
	delete(m.faults, key)
}

// instanceRef names one job instance that has entries in the tracker.
type instanceRef struct {
	jobID string
	inst  weak.Pointer[job.Job]
}

// Instances returns each instance that has a try-list, in-flight or
// connection-fault entry, once.
func (m *dispatchTracker) Instances() []instanceRef {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := make(map[weak.Pointer[job.Job]]struct{})
	var out []instanceRef
	add := func(k articleKey) {
		if _, ok := seen[k.inst]; ok {
			return
		}
		seen[k.inst] = struct{}{}
		out = append(out, instanceRef{jobID: k.jobID, inst: k.inst})
	}
	for k := range m.tryList {
		add(k)
	}
	for k := range m.inFlight {
		add(k)
	}
	for k := range m.faults {
		add(k)
	}
	return out
}

// DropInstances removes every try-list, in-flight and connection-fault entry
// made for one of the given instances. It is the tracker's one deleter of
// whole instances' entries; the per-article deleters are DecrementInFlight,
// UnmarkTried, UnmarkTriedAfterFault and ClearTried, and ClearInFlight drops
// all in-flight entries on Downloader.Stop. Downloader.reapTracker is its caller:
// `git grep -n 'DropInstances(' -- '*.go' ':!*_test.go'` finds 3 lines: that
// call, this declaration, and the line quoting the pattern.
func (m *dispatchTracker) DropInstances(stale map[weak.Pointer[job.Job]]struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.tryList {
		if _, ok := stale[k.inst]; ok {
			delete(m.tryList, k)
		}
	}
	for k := range m.inFlight {
		if _, ok := stale[k.inst]; ok {
			delete(m.inFlight, k)
		}
	}
	for k := range m.faults {
		if _, ok := stale[k.inst]; ok {
			delete(m.faults, k)
		}
	}
}

// TriedCounts returns, per instance, how many try-list entries it has. O(entries).
func (m *dispatchTracker) TriedCounts() map[weak.Pointer[job.Job]]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[weak.Pointer[job.Job]]int)
	for k := range m.tryList {
		out[k.inst]++
	}
	return out
}

// InFlightCounts returns, per instance, the number of active in-flight
// article fetches. O(in-flight entries).
func (m *dispatchTracker) InFlightCounts() map[instanceRef]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[instanceRef]int)
	for k, n := range m.inFlight {
		out[instanceRef{jobID: k.jobID, inst: k.inst}] += n
	}
	return out
}

// ClearInFlight drops every in-flight entry. Called by Downloader.Stop after
// all workers have exited, so requests still buffered in workCh do not keep
// reporting as in-flight while a reload drains before swapping downloaders.
func (m *dispatchTracker) ClearInFlight() {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.inFlight)
}

// Len returns the number of tracked entries. Self-locking.
func (m *dispatchTracker) Len() (tryListLen, inFlightLen int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.tryList), len(m.inFlight)
}
