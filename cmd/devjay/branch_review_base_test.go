package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewFollowsPullRequestBaseUntilUserChooses(t *testing.T) {
	ctx := context.Background()
	repo, _ := publishedDefaultFixture(t)
	_, m := inspectLocal(ctx, repo)
	v := GitView{Kind: "review", Path: repo}
	if err := loadGitView(ctx, &v, true); err != nil {
		t.Fatal(err)
	}
	v.prBase = pullRequestBase{m.key(), "develop"}
	if err := refreshGitView(ctx, &v); err != nil || v.Review.BaseRef != "origin/develop" {
		t.Fatalf("kept the base chosen before the PR was known: %+v %v", v.Review, err)
	}
	if err := loadBranchReview(ctx, &v, "origin/production", false); err != nil {
		t.Fatal(err)
	}
	if err := refreshGitView(ctx, &v); err != nil || v.Review.BaseRef != "origin/production" {
		t.Fatalf("replaced the user's choice: %+v %v", v.Review, err)
	}
}

func TestReviewReportsMissingPullRequestBase(t *testing.T) {
	ctx := context.Background()
	repo, _ := publishedDefaultFixture(t)
	_, m := inspectLocal(ctx, repo)
	fixtureGit(t, repo, "update-ref", "-d", "refs/remotes/origin/develop")
	v := GitView{Kind: "review", Path: repo, prBase: pullRequestBase{m.key(), "develop"}}
	if err := loadGitView(ctx, &v, true); err == nil || !strings.Contains(err.Error(), "develop") {
		t.Fatalf("compared with another branch: %+v %v", v.Review, err)
	}
	fixtureGit(t, repo, "fetch", "origin", "develop")
	if err := refreshGitView(ctx, &v); err != nil || v.Review.BaseRef != "origin/develop" {
		t.Fatalf("did not recover: %+v %v", v.Review, err)
	}
}

func openReviewFile(t *testing.T) (string, *GitView) {
	t.Helper()
	repo := branchReviewFixture(t)
	writeFixture(t, repo, "app.go", "initial\n")
	v := &GitView{Path: repo, Kind: "review"}
	if err := loadBranchReview(context.Background(), v, "main", false); err != nil {
		t.Fatal(err)
	}
	branchReviewSelectPath(t, v, "app.go")
	return repo, v
}

func TestReviewSaveKeepsConcurrentEditorSave(t *testing.T) {
	ctx := context.Background()
	repo, v := openReviewFile(t)
	t.Setenv("DEVJAY_TEST_SITE", repo)
	t.Setenv("DEVJAY_TEST_COUNT", filepath.Join(t.TempDir(), "count"))
	// Save from "the editor" during every slow check; the last one must win.
	installGitShim(t, `case "$*" in *"symbolic-ref --quiet HEAD"*) echo x >> "$DEVJAY_TEST_COUNT"; if [ "$(wc -l < "$DEVJAY_TEST_COUNT")" -ge 2 ]; then printf 'editor\n' > "$DEVJAY_TEST_SITE/app.go"; fi;; esac`)
	err := saveBranchReviewFile(ctx, v, v.Review.Selected.Token, "DevJay\n")
	data, _ := os.ReadFile(filepath.Join(repo, "app.go"))
	if err == nil || string(data) != "editor\n" {
		t.Fatalf("overwrote the editor: %q %v", data, err)
	}
}

func TestReplacementIsUndoneWhenAnotherFileWasDisplaced(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "app.go", "editor\n")
	writeFixture(t, dir, "draft", "DevJay\n")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	refused := os.ErrExist
	if err := replaceReviewedFile(root, "draft", "app.go", func() error { return refused }); err != refused {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "app.go")); string(data) != "editor\n" {
		t.Fatalf("lost the displaced file: %q", data)
	}
	if err := replaceReviewedFile(root, "draft", "app.go", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "app.go")); string(data) != "DevJay\n" {
		t.Fatalf("did not save: %q", data)
	}
}

func TestReviewSaveRefusesReadOnlyAndHardLinkedFiles(t *testing.T) {
	for name, change := range map[string]func(string) error{
		"read-only":   func(path string) error { return os.Chmod(path, 0400) },
		"hard-linked": func(path string) error { return os.Link(path, path+".link") },
	} {
		t.Run(name, func(t *testing.T) {
			repo, v := openReviewFile(t)
			path := filepath.Join(repo, "app.go")
			if err := change(path); err != nil {
				t.Fatal(err)
			}
			if err := loadBranchReview(context.Background(), v, "main", false); err != nil {
				t.Fatal(err)
			}
			branchReviewSelectPath(t, v, "app.go")
			if err := saveBranchReviewFile(context.Background(), v, v.Review.Selected.Token, "DevJay\n"); err == nil {
				t.Fatal("replaced the file")
			}
			if data, _ := os.ReadFile(path); string(data) != "initial\n" {
				t.Fatalf("changed: %q", data)
			}
		})
	}
}
