package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Actions load their result with a detached HEAD, move the branch by
// compare-and-swap, then return to it. Another terminal or agent can commit in
// that moment. Such a commit belongs to no branch, and switching away would
// leave it reachable only from the reflog, so look before and after.
func reattachBranch(ctx context.Context, p *CheckoutPlan, branch, expected, failure string) error {
	head := gitString(ctx, p.path, "rev-parse", "--verify", "HEAD^{commit}")
	_, symbolicErr := git(ctx, p.path, "symbolic-ref", "--quiet", "HEAD")
	if head != expected || !exitedWith(symbolicErr, 1) {
		return errors.New("Another program changed the checkout during the action, such as by committing. DevJay stopped and left that work checked out. " + branch + " already points to the new version; move or keep the extra work before switching to it.")
	}
	if _, err := actionGit(ctx, p.path, "switch", "--no-guess", "--no-overwrite-ignore", "--no-recurse-submodules", "--", branch); err != nil {
		return errors.New(failure)
	}
	// The newest reflog entry is this switch; the one before it is what HEAD was.
	previous, err := refHead(ctx, p.path, "HEAD@{1}")
	if err != nil || previous == "" || previous == expected {
		return nil
	}
	if _, err := git(ctx, p.path, "merge-base", "--is-ancestor", previous, "refs/heads/"+branch); err == nil {
		return nil
	}
	ref := "refs/devjay/recovered/" + p.ID
	if _, err := actionGit(ctx, p.path, "update-ref", "--no-deref", "--create-reflog", "-m", "DevJay: commit made during an action", ref, previous, ""); err != nil {
		return errors.New("Another program committed " + previous + " during the action, and it is on no branch. Save it now with git branch <name> " + previous + ".")
	}
	return errors.New("Another program committed during the action. That commit is on no branch; it is kept as " + ref + ". Recover it with git cherry-pick " + ref + ".")
}

// ls-remote patterns match the end of a name, so another ref such as
// refs/heads/x/refs/heads/main can be listed as well. Accept the exact name.
func listedRemoteHead(out []byte, ref string) string {
	for _, line := range strings.Split(string(out), "\n") {
		if head, name, ok := strings.Cut(line, "\t"); ok && name == ref {
			return head
		}
	}
	return ""
}

// A branch being rebased or bisected elsewhere is not listed as checked out,
// yet moving it would be undone, or would lose work, when that finishes.
func worktreeHoldsBranch(gitDir, branch string) bool {
	for _, name := range []string{"rebase-merge/head-name", "rebase-apply/head-name", "BISECT_START"} {
		data, err := os.ReadFile(filepath.Join(gitDir, name))
		if err == nil && strings.TrimPrefix(strings.TrimSpace(string(data)), "refs/heads/") == branch {
			return true
		}
	}
	return false
}

// The parent of a stacked branch may have been rewritten. Its old commits then
// look like this branch's own work, and replaying them would bring back what
// the rewrite removed. Stop unless the new base still has every such change.
func commitsDroppedFromBase(ctx context.Context, path, baseRef, source, target string, trial func(...string) ([]byte, error)) (string, error) {
	out, err := git(ctx, path, "merge-base", "--fork-point", baseRef, source)
	if exitedWith(err, 1) {
		return "", nil // No recorded former tip of the base is part of this branch.
	}
	if err != nil {
		return "", err
	}
	former := strings.TrimSpace(string(out))
	out, err = trial("rev-list", "--right-only", "--cherry-pick", "--no-merges", target+"..."+former, "--")
	return strings.TrimSpace(string(out)), err
}

// DevJay publishes exactly one confirmed commit and runs no hooks. Say so when
// the repository has a pre-push hook. Git LFS uploads its files from that hook:
// without it the push would publish pointers to content that nobody can fetch.
func inspectPrePush(ctx context.Context, p *CheckoutPlan) error {
	policy, err := readGitPolicy(ctx, p.path)
	if err != nil {
		return errors.New("Could not read the repository configuration.")
	}
	p.SkipsPrePush = policy.prePush
	hook := gitString(ctx, p.path, "rev-parse", "--path-format=absolute", "--git-path", "hooks/pre-push")
	if info, err := os.Stat(hook); err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0 {
		p.SkipsPrePush = true
	}
	_, err = git(ctx, p.path, "grep", "--quiet", "--fixed-strings", "-e", "filter=lfs", p.Head, "--", ":(top,glob)**/.gitattributes")
	if err == nil {
		return errors.New("This repository uses Git LFS, which uploads files from a pre-push hook that DevJay does not run. Push manually.")
	}
	if !exitedWith(err, 1) {
		return errors.New("Could not check whether this repository uses Git LFS. Push manually.")
	}
	return nil
}
