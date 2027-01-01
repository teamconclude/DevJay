package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Runs a command once, just before the Git command matching pattern.
func interruptGit(t *testing.T, pattern, command string) {
	t.Helper()
	t.Setenv("DEVJAY_TEST_ONCE", filepath.Join(t.TempDir(), "once"))
	installGitShim(t, `case "$*" in `+pattern+`) if [ ! -e "$DEVJAY_TEST_ONCE" ]; then : > "$DEVJAY_TEST_ONCE"; `+command+`; fi;; esac`)
}

func TestCommitMadeDuringActionIsNotOrphaned(t *testing.T) {
	commit := `"$DEVJAY_TEST_GIT" -C "$DEVJAY_TEST_SITE" commit --quiet --allow-empty -m "other terminal" >/dev/null 2>&1`
	for name, pattern := range map[string]string{
		"before the check": `*"symbolic-ref --quiet HEAD"*`,
		"after the check":  `*"switch --no-guess"*"-- feature"`,
	} {
		t.Run(name, func(t *testing.T) {
			repo, _ := rebaseFixture(t, false)
			p := prepareForTest(t, repo, "rebase")
			t.Setenv("DEVJAY_TEST_SITE", repo)
			// Only the detached moment matters, so skip earlier matches.
			interruptGit(t, pattern, `if "$DEVJAY_TEST_GIT" -C "$DEVJAY_TEST_SITE" symbolic-ref --quiet HEAD >/dev/null; then rm -f "$DEVJAY_TEST_ONCE"; else `+commit+`; fi`)
			result := applyCheckoutAction(context.Background(), p)
			if _, err := os.Stat(os.Getenv("DEVJAY_TEST_ONCE")); err != nil {
				t.Fatalf("the action was never interrupted: %+v", result)
			}
			if result.Status == "complete" {
				t.Fatalf("the extra commit was not reported: %+v", result)
			}
			reachable := fixtureGit(t, repo, "log", "--format=%s", "--all", "HEAD")
			if !strings.Contains(reachable, "other terminal") {
				t.Fatalf("the commit is only in the reflog: %s\n%s", result.Message, reachable)
			}
		})
	}
}

func TestRemoteHeadRequiresExactName(t *testing.T) {
	out := []byte("aaa\trefs/heads/x/refs/heads/main\nbbb\trefs/heads/main\n")
	if got := listedRemoteHead(out, "refs/heads/main"); got != "bbb" {
		t.Fatalf("got %q", got)
	}
	if got := listedRemoteHead(out[:33], "refs/heads/main"); got != "" {
		t.Fatalf("accepted another branch: %q", got)
	}
}

func TestBranchBeingRebasedElsewhereIsHeld(t *testing.T) {
	ctx := context.Background()
	repo, _ := rebaseFixture(t, true)
	other := filepath.Join(t.TempDir(), "other")
	fixtureGit(t, repo, "switch", "-c", "elsewhere")
	fixtureGit(t, repo, "worktree", "add", other, "feature")
	fixtureGit(t, repo, "fetch", "origin")
	if _, err := git(ctx, other, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "rebase", "origin/develop"); err == nil {
		t.Fatal("expected a conflict")
	}
	if list := fixtureGit(t, repo, "worktree", "list", "--porcelain"); strings.Contains(list, "branch refs/heads/feature") {
		t.Skip("this Git lists the branch itself")
	}
	if !branchInOtherWorktree(ctx, repo, "feature") {
		t.Fatal("a branch being rebased in another worktree looked free")
	}
	if branchInOtherWorktree(ctx, repo, "develop") {
		t.Fatal("an unrelated branch looked busy")
	}
}

// The base cherry-picked this branch's commit and later reverted it. A plain
// rebase then drops the commit and the push removes it from the remote.
func TestRebaseAndPushKeepsPatchTheBaseReverted(t *testing.T) {
	repo, seed := rebaseFixture(t, false)
	writeFixture(t, repo, "important", "published change\n")
	fixtureGit(t, repo, "add", "important")
	fixtureGit(t, repo, "commit", "-m", "important")
	fixtureGit(t, repo, "push", "origin", "feature")
	fixtureGit(t, seed, "fetch", "origin", "feature")
	fixtureGit(t, seed, "cherry-pick", "FETCH_HEAD")
	fixtureGit(t, seed, "revert", "--no-edit", "HEAD")
	fixtureGit(t, seed, "push", "origin", "develop")
	p := prepareForTest(t, repo, "rebase-push")
	if result := applyCheckoutAction(context.Background(), p); result.Status != "complete" {
		t.Fatalf("%+v", result)
	}
	origin := fixtureGit(t, repo, "remote", "get-url", "origin")
	if files := fixtureGit(t, origin, "ls-tree", "--name-only", "feature"); !strings.Contains("\n"+files+"\n", "\nimportant\n") {
		t.Fatalf("the published file is gone: %s", files)
	}
}

// A change that the base still has must not be applied a second time.
func TestRebaseDropsPatchTheBaseStillHas(t *testing.T) {
	repo, seed := rebaseFixture(t, false)
	fixtureGit(t, seed, "fetch", "origin", "feature")
	fixtureGit(t, seed, "cherry-pick", "FETCH_HEAD")
	fixtureGit(t, seed, "push", "origin", "develop")
	writeFixture(t, repo, "second", "more\n")
	fixtureGit(t, repo, "add", "second")
	fixtureGit(t, repo, "commit", "-m", "second")
	p := prepareForTest(t, repo, "rebase")
	if result := applyCheckoutAction(context.Background(), p); result.Status != "complete" {
		t.Fatalf("%+v", result)
	}
	if log := fixtureGit(t, repo, "log", "--format=%s", "origin/develop..HEAD"); log != "second" {
		t.Fatalf("unexpected commits: %s", log)
	}
}

// The base was amended after this branch started from it. Its old commit would
// be replayed as if it were this branch's work.
func TestRebaseStopsWhenBaseWasRewritten(t *testing.T) {
	repo, seed := rebaseFixture(t, false)
	writeFixture(t, seed, "secret", "must be removed\n")
	fixtureGit(t, seed, "add", "secret")
	fixtureGit(t, seed, "commit", "-m", "mistake")
	fixtureGit(t, seed, "push", "origin", "develop")
	fixtureGit(t, repo, "fetch", "origin")
	fixtureGit(t, repo, "switch", "--no-track", "-c", "stacked", "origin/develop")
	writeFixture(t, repo, "stacked", "own work\n")
	fixtureGit(t, repo, "add", "stacked")
	fixtureGit(t, repo, "commit", "-m", "own work")
	fixtureGit(t, repo, "push", "-u", "origin", "stacked")
	fixtureGit(t, seed, "reset", "--hard", "HEAD~1")
	fixtureGit(t, seed, "commit", "--allow-empty", "-m", "replacement")
	fixtureGit(t, seed, "push", "--force", "origin", "develop")
	for _, kind := range []string{"rebase", "rebase-push"} {
		_, err := prepareCheckoutAction(context.Background(), repo, actionRequest(t, repo, kind), nil)
		if err == nil || !strings.Contains(err.Error(), "rewritten") {
			t.Errorf("%s: %v", kind, err)
		}
	}
}

func TestPushDisclosesSkippedHookAndRefusesLFS(t *testing.T) {
	repo, _ := pushFixture(t)
	if p := prepareForTest(t, repo, "push"); p.SkipsPrePush {
		t.Fatal("reported a hook that does not exist")
	}
	hook := filepath.Join(repo, ".git", "hooks", "pre-push")
	if err := os.MkdirAll(filepath.Dir(hook), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	p := prepareForTest(t, repo, "push")
	if !p.SkipsPrePush {
		t.Fatal("the skipped hook was not disclosed")
	}
	if result := applyCheckoutAction(context.Background(), p); result.Status != "complete" {
		t.Fatalf("%+v", result)
	}
	if err := os.MkdirAll(filepath.Join(repo, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, repo, "assets/.gitattributes", "*.psd filter=lfs diff=lfs merge=lfs -text\n")
	fixtureGit(t, repo, "add", ".")
	fixtureGit(t, repo, "commit", "-m", "track images")
	if _, err := prepareCheckoutAction(context.Background(), repo, actionRequest(t, repo, "push"), nil); err == nil || !strings.Contains(err.Error(), "LFS") {
		t.Fatalf("pushed LFS pointers: %v", err)
	}
}

func TestInterruptedPushReportsUnknownOutcome(t *testing.T) {
	repo, _ := pushFixture(t)
	p := prepareForTest(t, repo, "push")
	ctx, cancel := context.WithCancel(context.Background())
	stop := filepath.Join(t.TempDir(), "stop")
	t.Setenv("DEVJAY_TEST_STOP", stop)
	installGitShim(t, `case "$*" in *" push "*) : > "$DEVJAY_TEST_STOP"; sleep 20;; esac`)
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(stop); !errors.Is(err, os.ErrNotExist) {
				cancel()
			}
		}
	}()
	defer cancel()
	result := applyCheckoutAction(ctx, p)
	if result.Status == "complete" || !strings.Contains(result.Message, "unknown") {
		t.Fatalf("%+v", result)
	}
}

func TestRetargetedPullRequestStopsConfirmedAction(t *testing.T) {
	ctx := context.Background()
	repo, _ := publishedDefaultFixture(t)
	reply := installPullRequestReply(t)
	reply(pullRequestInto("develop"))
	_, m := inspectLocal(ctx, repo)
	request := func() ActionRequest {
		r := actionRequest(t, repo, "rebase-push")
		r.prBase = pullRequestBase{m.key(), "develop"}
		return r
	}
	fixtureGit(t, repo, "commit", "--allow-empty", "-m", "extra")
	for name, next := range map[string]string{"retargeted": pullRequestInto("production"), "unreachable": ""} {
		t.Run(name, func(t *testing.T) {
			reply(pullRequestInto("develop"))
			p := &CheckoutPlan{Kind: "rebase-push", prBase: request().prBase}
			if err := verifyPullRequestBase(ctx, p, m); err != nil {
				t.Fatal(err)
			}
			reply(next)
			if err := verifyPullRequestBase(ctx, p, m); err == nil {
				t.Fatal("continued with an outdated target branch")
			}
		})
	}
	reply("")
	if err := verifyPullRequestBase(ctx, &CheckoutPlan{Kind: "rebase", BaseUnverified: true}, m); err != nil {
		t.Fatalf("a disclosed unverified base must stay usable without gh: %v", err)
	}
	if err := verifyPullRequestBase(ctx, &CheckoutPlan{Kind: "push"}, m); err != nil {
		t.Fatalf("a plain push does not depend on the base: %v", err)
	}
}
