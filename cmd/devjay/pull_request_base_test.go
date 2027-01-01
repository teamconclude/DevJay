package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The remote's default is production, which only receives "publish" merges that
// never return to develop. Work starts from develop and merges into develop.
func publishedDefaultFixture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	origin, seed, checkout := filepath.Join(root, "origin.git"), filepath.Join(root, "seed"), filepath.Join(root, "checkout")
	fixtureGit(t, root, "init", "--bare", "--initial-branch=production", origin)
	fixtureGit(t, root, "clone", origin, seed)
	writeFixture(t, seed, "file", "original\n")
	fixtureGit(t, seed, "add", ".")
	fixtureGit(t, seed, "commit", "-m", "initial")
	fixtureGit(t, seed, "push", "-u", "origin", "production")
	fixtureGit(t, seed, "switch", "-c", "develop")
	fixtureGit(t, seed, "push", "-u", "origin", "develop")
	for _, name := range []string{"first", "second", "third"} {
		advanceDevelop(t, seed, name)
		fixtureGit(t, seed, "switch", "production")
		fixtureGit(t, seed, "merge", "--no-ff", "-m", "publish", "develop")
		fixtureGit(t, seed, "push")
		fixtureGit(t, seed, "switch", "develop")
	}
	fixtureGit(t, root, "clone", origin, checkout)
	fixtureGit(t, checkout, "switch", "--no-track", "-c", "feature", "origin/develop")
	writeFixture(t, checkout, "feature", "feature work\n")
	fixtureGit(t, checkout, "add", ".")
	fixtureGit(t, checkout, "commit", "-m", "feature work")
	fixtureGit(t, checkout, "push", "-u", "origin", "feature")
	return checkout, seed
}

func advanceDevelop(t *testing.T, seed, name string) {
	t.Helper()
	writeFixture(t, seed, name, name+"\n")
	fixtureGit(t, seed, "add", ".")
	fixtureGit(t, seed, "commit", "-m", "develop "+name)
	fixtureGit(t, seed, "push", "origin", "develop")
}

func pullRequestInto(bases ...string) string {
	var prs []string
	for i, base := range bases {
		prs = append(prs, `{"number":`+string(rune('1'+i))+`,"state":"OPEN","headRefOid":"head","headRefName":"feature","baseRefName":"`+base+`","headRepositoryOwner":{"login":"team"}}`)
	}
	return "[" + strings.Join(prs, ",") + "]"
}

// Only GitHub's identity and replies are substituted. Every Git network read
// still uses the fixture's local bare remote. An empty reply is a failure.
func installPullRequestReply(t *testing.T) func(string) {
	t.Helper()
	installGitShim(t, `case "$*" in *" remote get-url origin") echo https://github.com/team/project.git; exit 0;; esac`)
	dir := t.TempDir()
	t.Setenv("DEVJAY_PR_REPLY", filepath.Join(dir, "reply"))
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	script := "#!/bin/sh\ntest \"$1 $2\" = 'pr list' || exit 1\ntest -s \"$DEVJAY_PR_REPLY\" || exit 1\ncat \"$DEVJAY_PR_REPLY\"\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return func(reply string) { writeFixture(t, dir, "reply", reply) }
}

func TestOpenPullRequestBaseMustBeUnambiguous(t *testing.T) {
	foreign := `[{"number":1,"baseRefName":"develop","headRepositoryOwner":{"login":"other"}}]`
	for _, tc := range []struct{ data, want string }{
		{pullRequestInto("develop"), "develop"}, {pullRequestInto("develop", "develop"), "develop"},
		{pullRequestInto("develop", "production"), ""}, {pullRequestInto("develop", ""), ""},
		{"[]", ""}, {"{", ""}, {foreign, ""},
	} {
		if got := openPullRequestBase([]byte(tc.data), "team/project"); got != tc.want {
			t.Fatalf("%s: base %q, want %q", tc.data, got, tc.want)
		}
	}
}

func TestPullRequestBaseUpdateKeepsFreshnessAndRejectsUnsafeNames(t *testing.T) {
	ctx, repo := context.Background(), trackedFixture(t)
	m := gitMeta{Path: repo, GitHubRepo: "team/project", Branch: "feature", DefaultBranch: "production"}
	checked := time.Unix(100, 0)
	cache := remoteCache{BaseChecked: checked}
	if cache.updatePullRequestBase(ctx, m, []byte(pullRequestInto("production"))) || cache.PRBase != "" || cache.BaseChecked != checked {
		t.Fatalf("the default branch is not a separate base: %+v", cache)
	}
	release := m
	release.Branch = "production"
	if cache.updatePullRequestBase(ctx, release, []byte(pullRequestInto("stable"))) || cache.PRBase != "" {
		t.Fatal("the default branch followed its own release PR")
	}
	cache.BaseError = "old failure"
	if !cache.updatePullRequestBase(ctx, m, []byte(pullRequestInto("develop"))) || cache.PRBase != "develop" || !cache.BaseChecked.IsZero() || cache.BaseError != "" {
		t.Fatalf("new base kept the previous base's freshness: %+v", cache)
	}
	cache.BaseChecked = checked
	if cache.updatePullRequestBase(ctx, m, []byte(pullRequestInto("develop"))) || cache.BaseChecked != checked {
		t.Fatal("an unchanged base lost its freshness")
	}
	for _, name := range []string{"@{-1}", "-delete", "a..b", "a b", "refs/heads/x:y"} {
		if cache.updatePullRequestBase(ctx, m, []byte(pullRequestInto(name))) || cache.PRBase != "develop" {
			t.Fatalf("accepted unsafe base %q: %+v", name, cache)
		}
	}
	if !cache.updatePullRequestBase(ctx, m, []byte("[]")) || cache.PRBase != "" {
		t.Fatal("a closed PR kept its base")
	}
}

func TestCardComparesBranchWithPullRequestBase(t *testing.T) {
	ctx := context.Background()
	repo, seed := publishedDefaultFixture(t)
	reply := installPullRequestReply(t)
	var cache remoteCache
	var last GitStatus
	read := func() (GitStatus, gitMeta) {
		t.Helper()
		s, m := inspectLocalBase(ctx, repo, pullRequestBase{cache.Key, cache.PRBase})
		status, ok := applyLocalReading(s, m, &cache, &last)
		if !ok {
			t.Fatalf("local reading failed: %+v", s)
		}
		return status, m
	}
	refresh := func() GitStatus {
		t.Helper()
		_, m := read()
		refreshRemote(ctx, m, &cache)
		checked := cache.BaseChecked
		for range 3 { // Applying the base must not reset the cache that holds it.
			read()
		}
		if cache.Key != m.key() || cache.BaseChecked != checked || cache.Attempted.IsZero() {
			t.Fatalf("repeated readings reset the cache: %+v", cache)
		}
		status, _ := read()
		return status
	}
	titles := func(status GitStatus) string {
		var all []string
		for _, kind := range []string{"auto", "site", "branch", "sync-status"} {
			req := cardMenuRequest{SiteID: "s", Kind: kind}
			for _, item := range cardMenuActions(req, status, makeCardGitOption(req, status)) {
				all = append(all, item.Title, item.Hint)
			}
		}
		return strings.Join(all, "\n")
	}

	if status, _ := read(); status.Base != nil || hasSuggestedActions(status) {
		t.Fatalf("showed the default branch before the PR was read: %+v", status.Base)
	}
	// A base that was never fetched still has to be compared.
	fixtureGit(t, repo, "update-ref", "-d", "refs/remotes/origin/develop")
	reply(pullRequestInto("develop"))
	status := refresh()
	if status.Base == nil || status.Base.Branch != "develop" || status.Base.Tracking != "origin/develop" || status.Base.Behind != 0 || status.Base.Note != "" || hasSuggestedActions(status) {
		t.Fatalf("up-to-date branch reported newer commits: %+v", status.Base)
	}
	if status.DefaultBranch != "production" || status.IsMainBranch {
		t.Fatalf("the PR base replaced the default branch: %+v", status)
	}
	if menu := titles(status); strings.Contains(menu, "production") || strings.Contains(menu, "Rebase") || !strings.Contains(menu, "Return to develop & delete local branch") {
		t.Fatalf("wrong actions for an up-to-date branch:\n%s", menu)
	}

	advanceDevelop(t, seed, "fourth")
	status = refresh()
	req := cardMenuRequest{SiteID: "s", Kind: "branch", BaseBranch: "develop"}
	option := makeCardGitOption(req, status)
	if status.Base.Behind != 1 || option == nil || option.Kind != "rebase-push" || option.Target != "develop" || option.returnOption == nil || option.returnOption.Target != "develop" {
		t.Fatalf("missing develop update: %+v, %+v", status.Base, option)
	}
	if menu := titles(status); strings.Contains(menu, "production") {
		t.Fatalf("an action still targets the default branch:\n%s", menu)
	}

	reply("") // A failed lookup must not jump back to the default branch.
	if status = refresh(); !cache.ChecksRetry || status.Base.Branch != "develop" || status.Base.Behind != 1 {
		t.Fatalf("GitHub failure lost the known base: %+v", status.Base)
	}
	for _, prs := range []string{"[]", pullRequestInto("develop", "production")} {
		reply(prs)
		if status = refresh(); status.Base.Branch != "production" || status.Base.Behind != 3 || status.prBase != (pullRequestBase{}) {
			t.Fatalf("%s: expected the default branch: %+v", prs, status.Base)
		}
	}

	// Lightweight polling notices a retargeted PR and requests its fetch.
	reply(pullRequestInto("develop"))
	refresh()
	reply(pullRequestInto("release"))
	_, m := read()
	if !refreshPullRequestChecks(ctx, m, &cache) || cache.PRBase != "release" || !cache.BaseChecked.IsZero() {
		t.Fatalf("retargeted PR kept its old base: %+v", cache)
	}
	// Another branch never inherits the base, not even from the same cache.
	stale := pullRequestBase{m.key(), "develop"}
	fixtureGit(t, repo, "switch", "-c", "other")
	if s, other := inspectLocalBase(ctx, repo, stale); s.prBase != (pullRequestBase{}) || other.BaseBranch != "production" {
		t.Fatalf("base carried over to another branch: %+v", s)
	}
}

func TestGitMonitorNeverPublishesDefaultBranchForPullRequestIntoAnotherBase(t *testing.T) {
	repo, seed := publishedDefaultFixture(t)
	advanceDevelop(t, seed, "fourth")
	installPullRequestReply(t)(pullRequestInto("develop"))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	statuses, done := make(chan GitStatus, 32), make(chan struct{})
	go func() {
		defer close(done)
		watchGitWithControl(ctx, repo, newGitWatchControl(), func(s GitStatus) { statuses <- s })
	}()
	for {
		select {
		case s := <-statuses:
			if s.Base != nil && s.Base.Branch != "develop" {
				t.Fatalf("published an unrelated base: %+v", s.Base)
			}
			if s.Base == nil || s.Base.Behind != 1 || s.Base.Note != "" {
				continue
			}
			cancel()
			<-done
			return
		case <-ctx.Done():
			t.Fatal("the PR base was never compared")
		}
	}
}

func TestRebaseAndPushTargetsPullRequestBase(t *testing.T) {
	ctx := context.Background()
	repo, seed := publishedDefaultFixture(t)
	advanceDevelop(t, seed, "fourth")
	origin := fixtureGit(t, repo, "remote", "get-url", "origin")
	_, m := inspectLocal(ctx, repo)
	req := actionRequest(t, repo, "rebase-push")
	req.TargetBranch, req.TargetRemote, req.prBase = "develop", "origin", pullRequestBase{m.key(), "develop"}

	before := checkoutFingerprint(t, repo)
	for name, change := range map[string]func(*ActionRequest){
		"default target": func(r *ActionRequest) { r.TargetBranch = "production" },
		"other identity": func(r *ActionRequest) { r.prBase.key += "changed" },
		"unpinned base":  func(r *ActionRequest) { r.prBase = pullRequestBase{} },
	} {
		changed := req
		change(&changed)
		if _, err := prepareCheckoutAction(ctx, repo, changed, nil); err == nil {
			t.Fatalf("prepared a rebase with %s", name)
		}
	}
	// Without a target, a pinned base still must not become the default branch.
	changed := req
	changed.TargetBranch, changed.prBase.key = "", "other"
	if _, err := prepareCheckoutAction(ctx, repo, changed, nil); err == nil {
		t.Fatal("silently rebased onto the default branch")
	}
	plan, err := prepareCheckoutAction(ctx, repo, req, nil)
	if err != nil {
		t.Fatal(err)
	}
	if plan.PublishBase != "develop" || plan.Commits != 1 || checkoutFingerprint(t, repo)["head"] != before["head"] {
		t.Fatalf("wrong rebase plan: %+v", plan)
	}
	status, _ := inspectLocalBase(ctx, repo, req.prBase)
	if plan.baseChanged(status) {
		t.Fatal("an unchanged base invalidated the confirmation")
	}
	for _, retargeted := range []pullRequestBase{{}, {m.key(), "release"}} {
		status.prBase = retargeted
		if !plan.baseChanged(status) {
			t.Fatalf("confirmation survived a base change to %+v", retargeted)
		}
	}
	if (&CheckoutPlan{Kind: "push"}).baseChanged(status) || (&CheckoutPlan{Kind: "merged"}).baseChanged(status) {
		t.Fatal("an action without a comparison base was refused")
	}
	result := applyCheckoutAction(ctx, plan)
	if result.Status != "complete" || fixtureGit(t, origin, "rev-parse", "feature") != result.CurrentHead {
		t.Fatalf("rebase and push failed: %+v", result)
	}
	if count := fixtureGit(t, repo, "rev-list", "--count", "origin/develop..refs/heads/feature"); count != "1" || fixtureGit(t, repo, "rev-parse", "origin/develop") != fixtureGit(t, seed, "rev-parse", "develop") {
		t.Fatalf("the PR would contain %s commits", count)
	}
	if out := fixtureGit(t, repo, "rev-list", "--merges", "refs/heads/feature"); out != "" {
		t.Fatalf("production's publish merges entered the branch: %s", out)
	}
}

func TestRebasedPublishAndSyncedReturnUsePullRequestBase(t *testing.T) {
	ctx := context.Background()
	t.Run("publish", func(t *testing.T) {
		repo, seed := publishedDefaultFixture(t)
		advanceDevelop(t, seed, "fourth")
		_, m := inspectLocal(ctx, repo)
		fixtureGit(t, repo, "fetch", "origin")
		fixtureGit(t, repo, "rebase", "origin/develop")
		req := actionRequest(t, repo, "publish")
		req.prBase = pullRequestBase{m.key(), "develop"}
		plan, err := prepareCheckoutAction(ctx, repo, req, nil)
		if err != nil || plan.PublishBase != "develop" || plan.Commits != 1 {
			t.Fatalf("rebased branch not verified against its base: %+v, %v", plan, err)
		}
		if result := applyCheckoutAction(ctx, plan); result.Status != "complete" {
			t.Fatalf("publish failed: %+v", result)
		}
	})
	t.Run("synced", func(t *testing.T) {
		repo, seed := publishedDefaultFixture(t)
		advanceDevelop(t, seed, "fourth")
		_, m := inspectLocal(ctx, repo)
		status, _ := inspectLocalBase(ctx, repo, pullRequestBase{m.key(), "develop"})
		status = describeGit(status, m, remoteCache{Checked: time.Now(), BaseChecked: time.Now()})
		req, ok := syncedRequest(status)
		if !ok || req.TargetBranch != "develop" {
			t.Fatalf("return does not follow the PR base: %+v", req)
		}
		req.prBase = status.prBase
		plan, err := prepareCheckoutAction(ctx, repo, req, nil)
		if err != nil {
			t.Fatal(err)
		}
		result := applyCheckoutAction(ctx, plan)
		if result.Status != "complete" || result.CurrentBranch != "develop" || result.CurrentHead != fixtureGit(t, seed, "rev-parse", "develop") {
			t.Fatalf("return failed: %+v", result)
		}
	})
}

func syncedRequest(status GitStatus) (ActionRequest, bool) {
	option := makeCardGitOption(cardMenuRequest{SiteID: "s", Kind: "sync-status"}, status)
	return option.request("s", status)
}

func TestReviewAndBranchHistoryExcludeUnpublishedBaseCommits(t *testing.T) {
	ctx := context.Background()
	repo, seed := publishedDefaultFixture(t)
	advanceDevelop(t, seed, "unpublished") // On develop, not yet on production.
	fixtureGit(t, repo, "fetch", "origin")
	fixtureGit(t, repo, "rebase", "origin/develop")
	_, m := inspectLocal(ctx, repo)
	for _, tc := range []struct {
		base           pullRequestBase
		ref            string
		files, commits int
	}{{pullRequestBase{m.key(), "develop"}, "origin/develop", 1, 1}, {pullRequestBase{}, "origin/production", 2, 2}} {
		review := GitView{Path: repo, Kind: "review", prBase: tc.base}
		if err := loadBranchReview(ctx, &review, "", false); err != nil {
			t.Fatal(err)
		}
		if review.Review.BaseRef != tc.ref || len(review.Files) != tc.files {
			t.Fatalf("review base %s with files %+v, want %s", review.Review.BaseRef, review.Files, tc.ref)
		}
		history := GitView{Path: repo, Kind: "branch", BranchOnly: true, prBase: tc.base}
		if err := loadGitView(ctx, &history, true); err != nil {
			t.Fatal(err)
		}
		if history.BranchDiff == nil || history.BranchDiff.Target != tc.ref || len(history.Commits) != tc.commits {
			t.Fatalf("history base %+v with commits %+v, want %s", history.BranchDiff, history.Commits, tc.ref)
		}
	}
}
