package main

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestUnansweredFolderIsWaitedForOnce(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	r := &folderResolver{limit: 20 * time.Millisecond, resolve: func(path string) (string, error) {
		if path == "/dead" {
			calls.Add(1)
			<-release
		}
		return path, nil
	}}
	if got := r.canonical("/dead"); got != "" {
		t.Fatalf("got %q from a folder that never answered", got)
	}
	started := time.Now()
	for range 100 {
		r.canonical("/dead")
	}
	if calls.Load() != 1 || time.Since(started) > time.Second {
		t.Fatalf("%d reads, waited %s", calls.Load(), time.Since(started))
	}
	if got := r.canonical("/alive"); got != "/alive" {
		t.Fatalf("another folder was affected: %q", got)
	}
	close(release)
	for deadline := time.Now().Add(5 * time.Second); r.canonical("/dead") != "/dead"; {
		if time.Now().After(deadline) {
			t.Fatal("did not recover when the disk came back")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestDeadDiskDoesNotStopOtherFolders(t *testing.T) {
	var stuck sync.Map
	release := make(chan struct{})
	defer close(release)
	read := func(site Site) folderReading {
		if site.ID == "dead" {
			<-release
		}
		return folderReading{site: site, path: site.Path}
	}
	sites := []Site{{"dead", "/dead"}, {"one", "/one"}, {"two", "/two"}}
	for range 3 {
		readings := readFolders(context.Background(), &stuck, 50*time.Millisecond, sites, read)
		if len(readings) != 2 {
			t.Fatalf("got %+v", readings)
		}
	}
}

func TestAddingSiteIgnoresUnavailableSite(t *testing.T) {
	dir := t.TempDir()
	if _, err := newSiteAt(dir, []Site{{"gone", filepath.Join(dir, "missing")}}, time.Second); err != nil {
		t.Fatal(err)
	}
	if _, answered := withinTime(time.Millisecond, func() int { time.Sleep(time.Second); return 1 }); answered {
		t.Fatal("did not stop waiting")
	}
}
