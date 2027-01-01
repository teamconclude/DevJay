package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func prReviewManager() (*siteManager, *gitViewerWindow) {
	viewer := &gitViewerWindow{state: &GitView{Kind: "review", SiteID: "site", Path: "/repo", Branch: "feature"}}
	viewer.prReview = &prReviewWindow{state: prReviewState{LoadID: 1, Snapshot: testPRReviewSnapshot()}}
	snapshot := viewer.prReview.state.Snapshot
	link, _ := pullRequestLink(snapshot.Repo, snapshot.Number, "Open", false)
	site := &siteRuntime{Site: Site{"site", "/repo"}, Ready: true, Git: GitStatus{Branch: "feature", prBranch: snapshot.Branch, PullRequests: []PullRequestLink{link}}}
	return &siteManager{viewers: map[string]*gitViewerWindow{"viewer": viewer}, runtime: map[string]*siteRuntime{"site": site}}, viewer
}

func TestPRReviewIsNotSentAfterSwitchingBranch(t *testing.T) {
	m, viewer := prReviewManager()
	if !m.prReviewCurrent(viewer) {
		t.Fatal("the matching branch was rejected")
	}
	submission := testPRReviewSubmission()
	m.runtime["site"].Git = GitStatus{Branch: "other", prBranch: "other"}
	for _, operation := range []string{"pr-review-submit", "pr-review-retry"} {
		viewer.prReview.state.Error = ""
		m.handlePRReviewRequest("viewer", viewerRequest{Operation: operation, PRSubmission: &submission})
		if s := viewer.prReview.state; s.Submitting || s.Error == "" || s.RequestID != submission.RequestID {
			t.Fatalf("%s reached the previous branch's PR: %+v", operation, s)
		}
	}
	m.handlePRReviewRequest("viewer", viewerRequest{Operation: "pr-review-comment", PRComment: &PRCommentRequest{Token: "token", RequestID: "c"}})
	if c := viewer.prReview.state.Comment; c == nil || c.RequestID != "c" || c.Error == "" {
		t.Fatalf("comment: %+v", c)
	}
}

func TestReloadedPageDoesNotKeepPRDraftGuard(t *testing.T) {
	m, viewer := prReviewManager()
	m.handlePRReviewRequest("viewer", viewerRequest{Operation: "pr-review-draft", Token: viewer.prReview.state.Snapshot.Token, Editing: true})
	if !m.lifecycle.hasDrafts() {
		t.Fatal("no guard")
	}
	now := time.Now()
	m.recovery.views = map[string]*viewRecovery{"viewer": {due: now}}
	m.deferReviewEditorRecovery(now)
	if !m.recovery.views["viewer"].due.After(now) {
		t.Fatal("waking up may reload a window with unsaved PR text")
	}
	m.runtime = nil // Stop the new load before it reaches GitHub.
	m.handlePRReviewRequest("viewer", viewerRequest{Operation: "pr-review-load", PRLoadID: 1, PRNumber: 12})
	if m.lifecycle.hasDrafts() {
		t.Fatal("quitting stays blocked by text that no longer exists")
	}
}

func TestDisableAllHooksTurnsClaudePromptsOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := setClaudeHookSettings(path, "'/Applications/DevJay.app/Contents/MacOS/DevJay' --claude-permission-hook", true); err != nil {
		t.Fatal(err)
	}
	check := func(want bool) {
		t.Helper()
		if got, err := claudeHookEnabled(path, "'/Applications/DevJay.app/Contents/MacOS/DevJay' --claude-permission-hook"); err != nil || got != want {
			t.Fatalf("enabled %v, want %v: %v", got, want, err)
		}
	}
	check(true)
	data, _ := os.ReadFile(path)
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	settings["disableAllHooks"] = true
	data, _ = json.Marshal(settings)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if enabled, err := claudeHookEnabled(path, "x"); enabled || err == nil {
		t.Fatal("unreadable settings count as enabled")
	}
}

func TestBaseIsNotAssumedBeforeGitHubAnswers(t *testing.T) {
	m := gitMeta{GitHubRepo: "team/project", Branch: "feature", DefaultBranch: "main", BaseBranch: "main", Ref: "refs/remotes/origin/feature", Comparable: true}
	s := GitStatus{Branch: "feature", Rebased: true, BranchWork: &BranchWork{}, Base: &BranchBase{Branch: "main"}}
	if got := describeGit(s, m, remoteCache{}); got.Base != nil || got.BranchWork != nil || got.Rebased {
		t.Fatalf("showed comparisons with an assumed base: %+v", got)
	}
	failed := remoteCache{ChecksAttempted: time.Now(), ChecksRetry: true, BaseChecked: time.Now()}
	if got := describeGit(s, m, failed); got.Base == nil || !strings.Contains(got.Base.Note, "GitHub") || !got.baseUnverified {
		t.Fatalf("a failed lookup was not disclosed: %+v", got.Base)
	}
	failed.PRBaseKnown = true
	if got := describeGit(s, m, failed); got.Base.Note != "" || got.baseUnverified {
		t.Fatalf("a base known from earlier was reported as unverified: %+v", got.Base)
	}
}

func TestPullRequestSourceIsTheRemoteBranchName(t *testing.T) {
	// Local "develop" publishes "feature", whose PR merges into develop.
	m := gitMeta{GitHubRepo: "team/project", Branch: "develop", DefaultBranch: "production", Remote: "origin", Merge: "refs/heads/feature"}
	if got := m.comparisonBase([]byte(pullRequestInto("develop"))); got != "develop" {
		t.Fatalf("base %q", got)
	}
}

func TestReviewShowsChangesHiddenByAttributes(t *testing.T) {
	repo := branchReviewFixture(t)
	writeFixture(t, repo, ".gitattributes", "app.go -diff\n")
	writeFixture(t, repo, "app.go", "package main\n\nfunc main() {\n\tprintln(\"changed\")\n}\n")
	v := GitView{Path: repo, Kind: "review"}
	if err := loadBranchReview(context.Background(), &v, "main", false); err != nil {
		t.Fatal(err)
	}
	if f := branchReviewSelectPath(t, &v, "app.go"); f.Binary || len(f.Hunks) == 0 || !strings.Contains(f.NewText, "changed") {
		t.Fatalf("a repository attribute hid the change: %+v", f)
	}
}

func TestReviewWorksDetachedAndWithSameNamedTag(t *testing.T) {
	for _, scenario := range []string{"tag", "detached"} {
		t.Run(scenario, func(t *testing.T) {
			repo := branchReviewFixture(t)
			if scenario == "tag" {
				fixtureGit(t, repo, "tag", "feature/review")
			} else {
				fixtureGit(t, repo, "switch", "--detach")
			}
			writeFixture(t, repo, "app.go", "changed\n")
			v := GitView{Path: repo, Kind: "review"}
			if err := loadBranchReview(context.Background(), &v, "main", false); err != nil {
				t.Fatal(err)
			}
			if f := branchReviewSelectPath(t, &v, "app.go"); len(f.Hunks) == 0 {
				t.Fatalf("%+v", f)
			}
		})
	}
}

func TestPermissionTextShowsInvisibleCharacters(t *testing.T) {
	for _, hidden := range []string{"\u202e", "\u200b", "\u2066", "\u3164", "\ufe0f", "\x1b", "\u00ad"} {
		if got := safePermissionText("rm" + hidden + "x"); strings.Contains(got, hidden) || got == "rmx" {
			t.Errorf("%U is invisible in %q", []rune(hidden)[0], got)
		}
	}
	if got := safePermissionText("echo 'æ 漢字'\n\tnext"); got != "echo 'æ 漢字'\n\tnext" {
		t.Errorf("changed ordinary text: %q", got)
	}
	if jsonDepth([]byte(`{"a":"[[[[","b":[{}]}`)) != 3 || jsonDepth([]byte(strings.Repeat("[", 5000))) != 5000 {
		t.Error("wrong nesting depth")
	}
}

func TestReviewReportsFromOutsidersAreIgnored(t *testing.T) {
	if _, err := os.Stat("/usr/bin/jq"); err != nil {
		t.Skip("needs jq, which gh has built in")
	}
	cmd := exec.Command("/usr/bin/jq", "-c", trustedReviewPosts+" | map(.body)")
	cmd.Stdin = strings.NewReader(`[{"body":"member","author_association":"MEMBER","user":{"type":"User"}},
		{"body":"stranger","author_association":"NONE","user":{"type":"User"}},
		{"body":"past contributor","author_association":"CONTRIBUTOR","user":{"type":"User"}},
		{"body":"action","author_association":"NONE","user":{"type":"Bot"}},{"body":"deleted","author_association":"NONE","user":null}]`)
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != `["member","action"]` {
		t.Fatalf("%s %v", out, err)
	}
}

func TestSavingKeepsLinkedSettingsFile(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "dotfiles.json"), filepath.Join(dir, "sites.json")
	if err := os.WriteFile(real, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := saveSites(link, SiteConfig{}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("replaced the link")
	}
	if data, _ := os.ReadFile(real); len(data) < 3 {
		t.Fatal("did not save")
	}
}
