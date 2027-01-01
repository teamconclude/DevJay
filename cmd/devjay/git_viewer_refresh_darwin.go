package main

import (
	"context"
	"sort"
	"time"
)

func (r *gitViewerWindow) cancelViewerRefresh() {
	if r.refreshCancel != nil {
		r.refreshCancel()
		r.refreshCancel = nil
	}
	r.refresh.cancel()
}

func (m *siteManager) siteViewersChanged(siteID string, before, after GitStatus) {
	if !gitStatusChangedForViewer(before, after) {
		return
	}
	for _, r := range m.viewers {
		if r.state.SiteID == siteID {
			r.updateTitle(after)
			r.refresh.pending = true
		}
	}
	m.refreshViewers(time.Now())
}

func (m *siteManager) refreshViewers(now time.Time) {
	active := 0
	var due []string
	for id, r := range m.viewers {
		if m.recovery.paused || !m.monitor.visibility[id] {
			r.cancelPrefetch()
			r.cancelViewerRefresh()
			continue
		}
		if r.refresh.running {
			active++
		}
		if r.refresh.due(now, r.ready, r.state.Loading || r.editorOpening || r.reviewEditing || r.reviewSaving, false) {
			due = append(due, id)
		}
	}
	// Refresh the oldest completed window first so a busy Site cannot starve
	// other windows when several refreshes are waiting for the shared slots.
	sort.Slice(due, func(i, j int) bool {
		left, right := m.viewers[due[i]].refresh.lastFinished, m.viewers[due[j]].refresh.lastFinished
		if left.Equal(right) {
			return due[i] < due[j]
		}
		return left.Before(right)
	})
	for _, id := range due {
		if active >= viewerRefreshLimit {
			break
		}
		m.startViewerRefresh(id)
		active++
	}
}

func (m *siteManager) nextViewerRefresh(now time.Time) time.Time {
	if m.recovery.paused {
		return time.Time{}
	}
	active := 0
	for _, viewer := range m.viewers {
		if viewer.refresh.running {
			active++
		}
	}
	if active >= viewerRefreshLimit {
		return time.Time{}
	}
	var due time.Time
	for id, viewer := range m.viewers {
		if !m.monitor.visibility[id] || !viewer.ready || viewer.state.Loading || viewer.editorOpening || viewer.reviewEditing || viewer.reviewSaving || viewer.refresh.running {
			continue
		}
		next := viewer.refresh.lastFinished.Add(viewerRefreshInterval)
		if viewer.refresh.pending {
			next = now
		}
		due = earlierDeadline(due, next)
	}
	return due
}

func (m *siteManager) startViewerRefresh(id string) {
	r := m.viewers[id]
	epoch := r.refresh.start()
	version := r.generation
	next := *r.state
	if site := m.runtime[next.SiteID]; site != nil {
		next.RemoteNote, next.Rebased, next.prBase = site.Git.RemoteNote, site.Git.Rebased, site.Git.prBase
		if next.Kind == "review" {
			next.ReviewPRs = nil
			if next.Branch != "" && next.Branch == site.Git.Branch {
				next.ReviewPRs = site.Git.PullRequests
			}
		}
	}
	ctx, cancel := context.WithCancel(m.app.Context())
	r.refreshCancel = cancel
	go func() {
		err := refreshGitView(ctx, &next)
		cancel()
		m.send(func() {
			if m.viewers[id] != r || !r.completeViewerRefresh(epoch, version, next, err, m.recovery.paused, time.Now()) {
				return
			}
			m.emitViewer(id)
			m.refreshViewerEditor(id)
		})
	}()
}

func (r *gitViewerWindow) completeViewerRefresh(epoch, version uint64, next GitView, err error, paused bool, now time.Time) bool {
	if !r.refresh.finish(epoch, now) {
		return false
	}
	r.refreshCancel = nil
	if version != r.generation || r.state.Loading || r.editorOpening || r.reviewEditing || r.reviewSaving || paused {
		r.refresh.pending = true
		return false
	}
	if err != nil {
		// Keep the last readable selection on a transient read failure.
		next = *r.state
		next.Error = err.Error()
	}
	if gitViewContentEqual(*r.state, next) {
		if err == nil && next.Kind == "review" {
			// Refresh private inode guards without invalidating the user's
			// unchanged visible contents, cache, or current request version.
			fresh := *r.state
			fresh.Review = next.Review
			r.state = &fresh
		}
		return false
	}
	r.generation++
	next.Version = r.generation
	next.Editor = nil
	r.state = &next
	return true
}
