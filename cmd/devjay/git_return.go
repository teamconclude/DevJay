package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const pinnedPRFields = "number,state,isDraft,reviewDecision,headRefName,baseRefName,headRepository,headRepositoryOwner,headRefOid"

// The confirmation displays the number. The backend pins the repository, refs,
// and commit so it can recheck the same PR before deleting a local branch.
type branchPR struct {
	Number int `json:"number"`
	// Nobody approved the PR and GitHub requires no review. Only a PR merge
	// accepts this, and its confirmation has to say so.
	Unreviewed               bool `json:"unreviewed,omitempty"`
	repo, branch, base, head string
}

// An empty decision means that no review is required and none was decisive.
// Required reviews and requested changes are never pinned.
func (pr pullRequest) pin(repo string) *branchPR {
	if pr.State != "OPEN" || pr.IsDraft || (pr.ReviewDecision != "APPROVED" && pr.ReviewDecision != "") || pr.Number <= 0 ||
		pr.HeadRefName == "" || pr.BaseRefName == "" || pr.HeadRefName == pr.BaseRefName || pr.HeadRefOid == "" ||
		repo == "" || !strings.EqualFold(pr.HeadRepository.NameWithOwner, repo) {
		return nil
	}
	return &branchPR{Number: pr.Number, Unreviewed: pr.ReviewDecision == "", repo: repo, branch: pr.HeadRefName, base: pr.BaseRefName, head: pr.HeadRefOid}
}

func (p *CheckoutPlan) returnsToBranch() bool {
	return p.Kind == "merged" || p.Kind == "approved" || p.Kind == "synced" || p.Kind == "merge-pr"
}

// This also runs after switching, when HEAD describes the destination. Read
// the original branch by name and verify its configured remote ref directly.
func (p *CheckoutPlan) verifySyncedBranch(ctx context.Context) error {
	// The PR base was pinned at preparation. Without one, follow the default.
	target := p.prBase.branch
	if target == "" {
		var err error
		if target, err = defaultBranch(ctx, p.path, p.upstreamRemote); err != nil {
			return errors.New("The default branch could not be verified.")
		}
	}
	if target != p.Target {
		return errors.New("The return branch changed.")
	}
	source, err := readSwitchBranch(ctx, p.path, p.Branch)
	if err != nil || source.head != p.Head || source.generation != p.branchGeneration ||
		source.upstream != p.upstreamRef || source.remote != p.upstreamRemote || source.merge != p.upstreamMerge {
		return fmt.Errorf("Local branch %s or its upstream configuration changed.", p.Branch)
	}
	if gitString(ctx, p.path, "remote", "get-url", p.upstreamRemote) != p.remoteURL ||
		!remoteBranchAt(ctx, p.path, p.upstreamRemote, p.upstreamMerge, p.Head) {
		return fmt.Errorf("Could not verify that %s still matches its published upstream commit.", p.Branch)
	}
	return nil
}

// The PR names its own base. verifyPublished checks on GitHub that it still does.
func (pr *branchPR) matchesCheckout(s GitStatus, m gitMeta) bool {
	return pr != nil && pr.head == m.OID && pr.base != "" && pr.base != m.Branch && strings.EqualFold(pr.repo, m.GitHubRepo) &&
		pr.branch == trackedPullRequestBranch(m.Remote, m.Merge) && strings.HasPrefix(m.Ref, "refs/remotes/") &&
		m.Comparable && s.Ahead == 0 && s.Behind == 0 && !s.IsMainBranch
}

// Approval can be withdrawn while the dialog is open, independently of Git.
// Verify both the pinned PR and the published feature tip before proceeding.
func (pr *branchPR) verifyPublished(ctx context.Context, p *CheckoutPlan) error {
	out, err := runCommand(ctx, 15*time.Second, "gh", "pr", "view", strconv.Itoa(pr.Number), "--repo", "github.com/"+pr.repo, "--json", pinnedPRFields)
	var current pullRequest
	if err != nil || json.Unmarshal(out, &current) != nil {
		return fmt.Errorf("Could not verify PR #%d on GitHub. Refresh the Site and try again.", pr.Number)
	}
	if latest := current.pin(pr.repo); latest == nil || *latest != *pr {
		return fmt.Errorf("PR #%d changed. Review its approval, branches, and latest commit before returning.", pr.Number)
	}
	if !remoteBranchAt(ctx, p.path, p.upstreamRemote, p.upstreamMerge, p.Head) {
		return fmt.Errorf("Could not verify that the remote branch for PR #%d still matches the local commit.", pr.Number)
	}
	return nil
}

// A confirmed return can replace a diverged target branch. Its old tip may
// contain unique work, so keep it outside the rolling successful-action backups.
// No patch-equivalence claim or destructive checkout is needed for preservation.
func replaceTargetForReturn(ctx context.Context, p *CheckoutPlan, result *CheckoutAction) error {
	if !p.returnsToBranch() || !p.ReplaceDefault || p.targetLocalHead == "" {
		return errors.New("The target branch replacement was not prepared. Review the return again.")
	}
	// Retain the historical namespace for target backups, including non-default bases.
	backup := "refs/devjay/default-backups/" + p.ID
	if _, err := actionGit(ctx, p.path, "update-ref", "--no-deref", "--create-reflog", "-m", "DevJay: preserve "+p.Target+" before return", backup, p.targetLocalHead, ""); err != nil {
		return fmt.Errorf("Could not preserve local %s. Both branches were kept; no checkout changes were made.", p.Target)
	}
	result.DefaultRecovery = backup
	// Recheck both branches and the remote after saving recovery, before loading
	// files. Git itself protects edits and ignored-file collisions during switch.
	if err := validateCheckoutPlan(ctx, p, true); err != nil {
		return err
	}
	if _, err := actionGit(ctx, p.path, "switch", "--detach", "--no-overwrite-ignore", "--no-recurse-submodules", p.TargetHead); err != nil {
		return errors.New("Could not load the target branch's remote files safely. Local work and both branches were kept; inspect the checkout before retrying.")
	}
	state, current := inspectLocal(ctx, p.path)
	if current.ReadError != nil || current.Branch != "(detached)" || current.OID != p.TargetHead || state.Changes != 0 || state.Conflicts != 0 {
		return errors.New("The checkout changed while loading the remote files. Stopped before moving or deleting either branch. Inspect the checkout manually.")
	}
	target, err := readSwitchBranch(ctx, p.path, p.Target)
	if err != nil || target != p.switchTarget || branchInOtherWorktree(ctx, p.path, p.Target) {
		return fmt.Errorf("Local %s changed or is now in use elsewhere. The checkout is detached; both branches and recovery references were kept.", p.Target)
	}
	if head, err := refHead(ctx, p.path, backup); err != nil || head != p.targetLocalHead {
		return errors.New("The target-branch recovery reference changed. The checkout is detached; both branches were kept. Finish manually.")
	}
	if _, err := actionGit(ctx, p.path, "update-ref", "--no-deref", "-m", "DevJay: return to confirmed target", "refs/heads/"+p.Target, p.TargetHead, p.targetLocalHead); err != nil {
		return fmt.Errorf("Local %s changed during the return. The checkout is detached; the feature branch and recovery references were kept. Finish manually.", p.Target)
	}
	if _, err := actionGit(ctx, p.path, "switch", "--no-guess", "--no-overwrite-ignore", "--no-recurse-submodules", "--", p.Target); err != nil {
		return fmt.Errorf("Local %s was updated, but could not be checked out. Its previous tip is preserved in the target-branch recovery reference. The feature branch was kept; finish manually.", p.Target)
	}
	return nil
}
