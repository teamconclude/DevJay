package main

import (
	"context"
	"path/filepath"
	"sync"
	"time"
)

// A folder on a network or external disk can stop answering. Nothing can cancel
// such a read, so the caller stops waiting and at most one read per folder stays
// behind. A late answer is used the next time.

const folderReadLimit = 10 * time.Second

func withinTime[T any](limit time.Duration, read func() T) (T, bool) {
	result := make(chan T, 1)
	go func() { result <- read() }()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case value := <-result:
		return value, true
	case <-timer.C:
		var none T
		return none, false
	}
}

type folderLookup struct {
	done  chan struct{}
	value string
	late  bool
}

// Agent discovery runs on the manager queue and must not wait for a dead disk.
type folderResolver struct {
	mu      sync.Mutex
	pending map[string]*folderLookup
	limit   time.Duration
	resolve func(string) (string, error)
}

var agentFolders = &folderResolver{limit: 250 * time.Millisecond, resolve: filepath.EvalSymlinks}

func (r *folderResolver) canonical(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	r.mu.Lock()
	lookup := r.pending[path]
	if lookup == nil {
		lookup = &folderLookup{done: make(chan struct{})}
		if r.pending == nil {
			r.pending = map[string]*folderLookup{}
		}
		r.pending[path] = lookup
		go func() {
			real, err := r.resolve(path)
			r.mu.Lock()
			if err == nil {
				lookup.value = filepath.Clean(real)
			}
			delete(r.pending, path)
			r.mu.Unlock()
			close(lookup.done)
		}()
	}
	late := lookup.late
	r.mu.Unlock()
	if late {
		return "" // Already waited for this read once.
	}
	timer := time.NewTimer(r.limit)
	defer timer.Stop()
	select {
	case <-lookup.done:
		return lookup.value
	case <-timer.C:
		r.mu.Lock()
		lookup.late = true
		r.mu.Unlock()
		return ""
	}
}

// Read all Sites at once, so one dead disk delays the others only by the limit.
// A Site without an answer is left out and keeps its previous state.
func readFolders(ctx context.Context, stuck *sync.Map, limit time.Duration, sites []Site, read func(Site) folderReading) []folderReading {
	results := make(chan folderReading, len(sites))
	started := 0
	for _, site := range sites {
		if _, waiting := stuck.LoadOrStore(site.ID, true); waiting {
			continue
		}
		started++
		go func() {
			reading := read(site)
			stuck.Delete(site.ID)
			results <- reading
		}()
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	readings := make([]folderReading, 0, started)
	for range started {
		select {
		case reading := <-results:
			readings = append(readings, reading)
		case <-timer.C:
			return readings
		case <-ctx.Done():
			return readings
		}
	}
	return readings
}
