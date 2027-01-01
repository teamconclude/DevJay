package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSyncedReturnWithoutPR(t *testing.T) {
	ctx := context.Background()
	for _, scenario := range []string{"delete", "keep", "untracked file", "remote changed", "remote removed after switch", "default changed after switch", "diverged default"} {
		t.Run(scenario, func(t *testing.T) {
			repo, seed := rebaseFixture(t, false)
			// Exercise a differently named published branch on a non-origin remote.
			fixtureGit(t, repo, "remote", "rename", "origin", "team")
			fixtureGit(t, repo, "branch", "-m", "topic")
			local, meta := inspectLocal(ctx, repo)
			status := describeGit(local, meta, remoteCache{Checked: time.Now()})
			menu := cardMenuRequest{Kind: "sync-status", SiteID: "s"}
			option := makeCardGitOption(menu, status)
			req, ok := option.request("s", status)
			if !ok || req.Kind != "synced" || !req.DeleteBranch || req.TargetBranch != "develop" || option.title() != "Return to develop & delete local branch…" {
				t.Fatalf("missing in-sync cleanup: %+v", option)
			}
			for _, kind := range []string{"sync-status", "auto", "site"} {
				menu.Kind = kind
				items := cardMenuActions(menu, status, makeCardGitOption(menu, status))
				if len(items) == 0 || items[0].Action == cardMenuGitAction || !validCardMenuSelection(items, menu, cardMenuGitAction, PullRequestLink{}, status) {
					t.Fatalf("unexpected cleanup menu for %s: %+v", kind, items)
				}
			}
			if scenario == "diverged default" {
				fixtureGit(t, repo, "branch", "-f", "develop", req.Head)
				if _, err := prepareCheckoutAction(ctx, repo, req, nil); err == nil || fixtureGit(t, repo, "rev-parse", "develop") != req.Head {
					t.Fatal("prepared replacement of the local default branch")
				}
				return
			}
			req.DeleteBranch = scenario != "keep"
			plan, err := prepareCheckoutAction(ctx, repo, req, nil)
			if err != nil {
				t.Fatal(err)
			}
			if fixtureGit(t, repo, "branch", "--show-current") != "topic" {
				t.Fatal("preparation switched branches")
			}
			switch scenario {
			case "untracked file":
				writeFixture(t, repo, "untracked", "unfinished")
			case "remote changed":
				fixtureGit(t, seed, "fetch", "origin", "feature")
				fixtureGit(t, seed, "switch", "--detach", "FETCH_HEAD")
				fixtureGit(t, seed, "commit", "--allow-empty", "-m", "advance remote feature")
				fixtureGit(t, seed, "push", "origin", "HEAD:feature")
				if _, err := prepareCheckoutAction(ctx, repo, req, nil); err == nil {
					t.Fatal("a stale remote-tracking ref authorized preparation")
				}
			case "remote removed after switch", "default changed after switch":
				t.Setenv("DEVJAY_TEST_SOURCE_REMOTE", meta.RemoteURL)
				t.Setenv("DEVJAY_TEST_RETURN_SCENARIO", scenario)
				installGitShim(t, `for arg in "$@"; do if test "$arg" = merge; then
 "$DEVJAY_TEST_GIT" "$@" || exit $?
 if test "$DEVJAY_TEST_RETURN_SCENARIO" = "default changed after switch"; then
   exec "$DEVJAY_TEST_GIT" -C "$2" symbolic-ref refs/remotes/team/HEAD refs/remotes/team/feature
 fi
 exec "$DEVJAY_TEST_GIT" --git-dir="$DEVJAY_TEST_SOURCE_REMOTE" update-ref -d refs/heads/feature
fi; done`)
			}
			result := applyCheckoutAction(ctx, plan)
			tip, err := refHead(ctx, repo, "refs/heads/topic")
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "untracked file", "remote changed":
				if result.Status != "failed" || result.CurrentBranch != "topic" || result.Recovery != "" || tip != req.Head {
					t.Fatalf("stale confirmation changed the checkout: %+v", result)
				}
			case "remote removed after switch", "default changed after switch":
				if result.Status != "failed" || result.CurrentBranch != "develop" || tip != req.Head || !strings.Contains(result.Message, "kept the local branch") {
					t.Fatalf("did not preserve local branch after the switch: %+v", result)
				}
			default:
				if result.Status != "complete" || result.CurrentBranch != "develop" || result.CurrentHead != plan.TargetHead ||
					(req.DeleteBranch && tip != "") || (!req.DeleteBranch && tip != req.Head) {
					t.Fatalf("wrong checkout or branch retention: %+v, tip %q", result, tip)
				}
				if !remoteBranchAt(ctx, repo, "team", "refs/heads/feature", req.Head) || fixtureGit(t, repo, "rev-parse", result.Recovery) != req.Head {
					t.Fatal("missing published branch or recovery commit")
				}
			}
		})
	}
}

func TestSyncedReturnMenuRequiresCleanPublishedBranch(t *testing.T) {
	ctx := context.Background()
	repo, _ := rebaseFixture(t, false)
	menu := cardMenuRequest{Kind: "sync-status"}
	check := func(cache remoteCache, want bool) {
		t.Helper()
		local, meta := inspectLocal(ctx, repo)
		status := describeGit(local, meta, cache)
		option := makeCardGitOption(menu, status)
		if got := option != nil && option.Kind == "synced"; got != want {
			t.Fatalf("synced cleanup offered = %t for %+v", got, status)
		}
	}
	fresh := remoteCache{Checked: time.Now()}
	check(fresh, true)
	check(remoteCache{}, false)
	check(remoteCache{Checked: time.Now(), Error: "offline"}, false)
	writeFixture(t, repo, "edits", "unfinished")
	check(fresh, false)
	fixtureGit(t, repo, "add", "edits")
	check(fresh, false)
	fixtureGit(t, repo, "commit", "-m", "unpublished")
	check(fresh, false)
	fixtureGit(t, repo, "branch", "local-copy")
	fixtureGit(t, repo, "branch", "--set-upstream-to=local-copy")
	check(fresh, false)
	fixtureGit(t, repo, "branch", "--unset-upstream")
	check(fresh, false)
	fixtureGit(t, repo, "switch", "develop")
	check(fresh, false)
}

func TestNewerCommitsMenuOffersRebaseAndSyncedReturn(t *testing.T) {
	ctx := context.Background()
	repo, seed := rebaseFixture(t, false) // The fixture has already advanced develop by one.
	for range 5 {
		fixtureGit(t, seed, "commit", "--allow-empty", "-m", "advance develop")
	}
	fixtureGit(t, seed, "push")
	fixtureGit(t, repo, "fetch", "origin")
	readStatus := func() GitStatus {
		local, meta := inspectLocal(ctx, repo)
		return describeGit(local, meta, remoteCache{Checked: time.Now(), BaseChecked: time.Now()})
	}
	status := readStatus()
	if status.Base == nil || status.Base.Behind != 6 || status.Summary != "Up to date" {
		t.Fatalf("expected an in-sync feature six commits behind develop: %+v", status)
	}
	row := cardMenuRequest{SiteID: "s", Kind: "branch", BaseBranch: "develop"}
	option := makeCardGitOption(row, status)
	items := cardMenuActions(row, status, option)
	if len(items) < 2 || items[0].Action != cardMenuGitAction || items[0].Title != "Rebase and push…" ||
		items[1].Action != cardMenuReturnBranch || items[1].Title != "Return to develop & delete local branch…" || items[1].Disabled {
		t.Fatalf("wrong newer-commits actions: %+v", items)
	}
	if rebase, ok := option.requestFor(items[0].Action, "s", status); !ok || rebase.Kind != "rebase-push" || rebase.DeleteBranch {
		t.Fatalf("ordinary click lost rebase: %+v", rebase)
	}
	cleanup, ok := option.requestFor(items[1].Action, "s", status)
	if !ok || cleanup.Kind != "synced" || cleanup.TargetBranch != "develop" || !cleanup.DeleteBranch {
		t.Fatalf("wrong cleanup request: %+v", cleanup)
	}
	for _, menu := range []cardMenuRequest{{Kind: "site"}, {Kind: "auto"}} {
		items := cardMenuActions(menu, status, makeCardGitOption(menu, status))
		if !validCardMenuSelection(items, menu, cardMenuReturnBranch, PullRequestLink{}, status) {
			t.Fatalf("missing cleanup on %s: %+v", menu.Kind, items)
		}
	}
	blocked := status
	blocked.PushTarget = "" // Rebase-and-push has stricter publication requirements.
	items = cardMenuActions(row, blocked, makeCardGitOption(row, blocked))
	if !items[0].Disabled || items[1].Disabled || items[1].Action != cardMenuReturnBranch {
		t.Fatalf("blocked rebase should still allow local cleanup: %+v", items)
	}
	staleBase := status
	staleBase.Base = nil
	if _, ok := option.requestFor(cardMenuReturnBranch, "s", staleBase); ok {
		t.Fatal("accepted selection from a vanished base row")
	}
	writeFixture(t, repo, "new-work", "unfinished")
	dirty := readStatus()
	if _, ok := option.requestFor(cardMenuReturnBranch, "s", dirty); ok ||
		validCardMenuSelection(cardMenuActions(row, dirty, makeCardGitOption(row, dirty)), row, cardMenuReturnBranch, PullRequestLink{}, dirty) {
		t.Fatal("offered cleanup after edits appeared")
	}
	if err := os.Remove(filepath.Join(repo, "new-work")); err != nil {
		t.Fatal(err)
	}
	plan, err := prepareCheckoutAction(ctx, repo, cleanup, nil)
	if err != nil {
		t.Fatal(err)
	}
	result := applyCheckoutAction(ctx, plan)
	tip, err := refHead(ctx, repo, "refs/heads/feature")
	if err != nil || result.Status != "complete" || result.CurrentBranch != "develop" || result.CurrentHead != fixtureGit(t, seed, "rev-parse", "HEAD") ||
		tip != "" || !remoteBranchAt(ctx, repo, "origin", "refs/heads/feature", status.Head) || fixtureGit(t, repo, "rev-parse", result.Recovery) != status.Head {
		t.Fatalf("unexpected cleanup result: %+v, source tip %q (%v)", result, tip, err)
	}
}

func divergedReturnFixture(t *testing.T) (string, string, *CheckoutPlan) {
	t.Helper()
	repo, seed := rebaseFixture(t, false)
	fixtureGit(t, seed, "push", "origin", "HEAD:production")
	fixtureGit(t, repo, "fetch", "origin")
	fixtureGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/production")
	fixtureGit(t, repo, "switch", "develop")
	writeFixture(t, repo, "local-default", "orgID\n")
	fixtureGit(t, repo, "add", ".")
	fixtureGit(t, repo, "commit", "-m", "fix organization")
	writeFixture(t, repo, "local-default", "orgID, channel\n")
	fixtureGit(t, repo, "commit", "-am", "fix channel")
	fixtureGit(t, repo, "switch", "feature")
	// Both fixes were published on a refactored base under different commit IDs.
	writeFixture(t, seed, "local-default", "org.id, channel\n")
	fixtureGit(t, seed, "add", ".")
	fixtureGit(t, seed, "commit", "-m", "fix organization and channel on newer code")
	fixtureGit(t, seed, "fetch", "origin", "feature")
	fixtureGit(t, seed, "merge", "--squash", "origin/feature")
	fixtureGit(t, seed, "commit", "-m", "merge feature PR")
	fixtureGit(t, seed, "push")
	req := actionRequest(t, repo, "merged")
	req.DeleteBranch = true
	oldDefault := fixtureGit(t, repo, "rev-parse", "develop")
	before := checkoutFingerprint(t, repo)
	p, err := prepareCheckoutAction(context.Background(), repo, req, &MergedPullRequest{Number: 1, Head: req.Head, Base: "develop", MergedAt: time.Now().Add(time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	after := checkoutFingerprint(t, repo)
	for key, value := range before {
		if key != "refs" && after[key] != value {
			t.Fatalf("preparation changed %s", key)
		}
	}
	if !p.ReplaceDefault || p.LocalAhead != 2 || p.RemoteAhead == 0 || p.RemoteTarget != "origin/develop" || p.targetLocalHead != oldDefault {
		t.Fatalf("missing explicit replacement plan: %+v", p)
	}
	if fixtureGit(t, repo, "rev-parse", "develop") != oldDefault || fixtureGit(t, repo, "for-each-ref", "--format=%(refname)", "refs/devjay/default-backups/") != "" {
		t.Fatal("prepare moved or backed up default before confirmation")
	}
	return repo, seed, p
}

func TestReturnReplacesDivergedDefaultAndKeepsBothRecoveries(t *testing.T) {
	for _, remove := range []bool{false, true} {
		t.Run(fmt.Sprint(remove), func(t *testing.T) {
			repo, _, p := divergedReturnFixture(t)
			p.DeleteBranch = remove
			result := applyCheckoutAction(context.Background(), p)
			if result.Status != "complete" || result.CurrentBranch != "develop" || result.CurrentHead != p.TargetHead {
				t.Fatalf("%+v", result)
			}
			if result.DefaultRecovery != "refs/devjay/default-backups/"+p.ID || fixtureGit(t, repo, "rev-parse", result.DefaultRecovery) != p.targetLocalHead {
				t.Fatal("old default not preserved")
			}
			if fixtureGit(t, repo, "show", result.DefaultRecovery+":local-default") != "orgID, channel" {
				t.Fatal("lost old default contents")
			}
			if fixtureGit(t, repo, "rev-parse", result.Recovery) != p.Head {
				t.Fatal("merged branch not preserved")
			}
			remaining, err := refHead(context.Background(), repo, "refs/heads/feature")
			if err != nil || (remaining == "") != remove {
				t.Fatalf("wrong branch deletion: %q %v", remaining, err)
			}
			if fixtureGit(t, repo, "status", "--porcelain") != "" || fixtureGit(t, repo, "rev-parse", "@{upstream}") != p.TargetHead {
				t.Fatal("dirty checkout or lost tracking")
			}
			if result := applyCheckoutAction(context.Background(), p); result.Status != "failed" {
				t.Fatal("replayed confirmation")
			}
			for i := 0; i < 12; i++ {
				id := fmt.Sprintf("later-%d", i)
				ref := "refs/devjay/backups/" + id
				fixtureGit(t, repo, "update-ref", ref, p.TargetHead)
				finishRecovery(context.Background(), &CheckoutPlan{path: repo, ID: id, Head: p.TargetHead}, &CheckoutAction{Recovery: ref})
			}
			if fixtureGit(t, repo, "rev-parse", result.DefaultRecovery) != p.targetLocalHead {
				t.Fatal("default recovery pruned by later actions")
			}
		})
	}
}

func TestReturnReplacementStopsForChangedState(t *testing.T) {
	for _, scenario := range []string{"dirty", "staged", "untracked", "default", "source-default", "tracking", "feature", "remote", "worktree", "expired", "backup-failed", "ignored"} {
		t.Run(scenario, func(t *testing.T) {
			repo, seed, p := divergedReturnFixture(t)
			switch scenario {
			case "dirty", "staged":
				writeFixture(t, repo, "feature", "unsaved work\n")
				if scenario == "staged" {
					fixtureGit(t, repo, "add", "feature")
				}
			case "untracked":
				writeFixture(t, repo, "untracked", "unsaved work\n")
			case "default":
				fixtureGit(t, repo, "update-ref", "refs/heads/develop", p.Head)
			case "source-default":
				fixtureGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/feature")
			case "tracking":
				fixtureGit(t, repo, "config", "branch.develop.merge", "refs/heads/other")
			case "feature":
				fixtureGit(t, repo, "commit", "--allow-empty", "-m", "new work")
			case "remote":
				fixtureGit(t, seed, "commit", "--allow-empty", "-m", "remote moved")
				fixtureGit(t, seed, "push")
			case "worktree":
				fixtureGit(t, repo, "worktree", "add", filepath.Join(t.TempDir(), "other"), "develop")
			case "expired":
				p.Expires = time.Now().Add(-time.Second)
			case "backup-failed":
				fixtureGit(t, repo, "update-ref", "refs/devjay/default-backups/"+p.ID, p.Head)
			case "ignored":
				if err := os.WriteFile(filepath.Join(repo, ".git", "info", "exclude"), []byte("local-default\n"), 0600); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, repo, "local-default", "ignored local work\n")
			}
			before := checkoutFingerprint(t, repo)
			oldDefault := fixtureGit(t, repo, "rev-parse", "develop")
			result := applyCheckoutAction(context.Background(), p)
			if result.Status != "failed" {
				t.Fatalf("unsafe return: %+v", result)
			}
			after := checkoutFingerprint(t, repo)
			for _, key := range []string{"head", "status", "file", "feature", ".git/index", ".git/config"} {
				if before[key] != after[key] {
					t.Fatalf("failed return changed %s: %+v", key, result)
				}
			}
			if fixtureGit(t, repo, "rev-parse", "develop") != oldDefault || fixtureGit(t, repo, "rev-parse", "feature") != after["head"] {
				t.Fatal("branch changed after failed check")
			}
			if scenario == "ignored" {
				b, _ := os.ReadFile(filepath.Join(repo, "local-default"))
				if string(b) != "ignored local work\n" {
					t.Fatal("ignored file overwritten")
				}
			}
		})
	}
}

func TestReturnReplacementStopsDuringApplication(t *testing.T) {
	for _, scenario := range []string{"default-after-detach", "default-at-update", "edits-after-detach", "reattach"} {
		t.Run(scenario, func(t *testing.T) {
			repo, _, p := divergedReturnFixture(t)
			t.Setenv("DEVJAY_TEST_REPO", repo)
			t.Setenv("DEVJAY_TEST_RETURN_SCENARIO", scenario)
			t.Setenv("DEVJAY_TEST_OTHER_HEAD", p.Head)
			installGitShim(t, `detach=false
reattach=false
for arg in "$@"; do
 if test "$arg" = --detach; then detach=true; fi
 if test "$arg" = --no-guess; then reattach=true; fi
 if test "$arg" = 'DevJay: return to confirmed target' && test "$DEVJAY_TEST_RETURN_SCENARIO" = default-at-update; then
  "$DEVJAY_TEST_GIT" -C "$DEVJAY_TEST_REPO" update-ref refs/heads/develop "$DEVJAY_TEST_OTHER_HEAD" || exit $?
 fi
done
if $reattach && test "$DEVJAY_TEST_RETURN_SCENARIO" = reattach; then exit 79; fi
if $detach; then
 "$DEVJAY_TEST_GIT" "$@" || exit $?
 case "$DEVJAY_TEST_RETURN_SCENARIO" in
 default-after-detach) "$DEVJAY_TEST_GIT" -C "$DEVJAY_TEST_REPO" update-ref refs/heads/develop "$DEVJAY_TEST_OTHER_HEAD" ;;
 edits-after-detach) printf 'new edits\n' > "$DEVJAY_TEST_REPO/feature" ;;
 esac
 exit 0
fi`)
			result := applyCheckoutAction(context.Background(), p)
			if result.Status != "failed" || result.DefaultRecovery == "" {
				t.Fatalf("unsafe partial return: %+v", result)
			}
			if fixtureGit(t, repo, "rev-parse", "feature") != p.Head || fixtureGit(t, repo, "rev-parse", result.DefaultRecovery) != p.targetLocalHead {
				t.Fatal("lost original commits")
			}
			expected := p.targetLocalHead
			if strings.HasPrefix(scenario, "default-") {
				expected = p.Head
			}
			if scenario == "reattach" {
				expected = p.TargetHead
			}
			if fixtureGit(t, repo, "rev-parse", "develop") != expected {
				t.Fatal("overwrote an unexpected default tip")
			}
			if scenario == "edits-after-detach" {
				b, _ := os.ReadFile(filepath.Join(repo, "feature"))
				if string(b) != "new edits\n" {
					t.Fatal("lost new edits")
				}
			}
		})
	}
}
