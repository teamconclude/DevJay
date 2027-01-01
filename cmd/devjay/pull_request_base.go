package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// A feature branch is compared with the branch its open PR merges into. The
// monitor learns that name from GitHub and pins it to the checkout identity it
// was read for, so it can never carry over to another branch, upstream or
// remote. The zero value means the repository's default branch.
type pullRequestBase struct{ key, branch string }

// Only an unambiguous base is used. Several open PRs with different bases, or
// none at all, leave the default branch as the comparison base.
func openPullRequestBase(data []byte, repo string) string {
	var prs []pullRequest
	if json.Unmarshal(data, &prs) != nil {
		return ""
	}
	owner, _, _ := strings.Cut(repo, "/")
	base := ""
	for _, pr := range prs {
		if pr.Number <= 0 || !strings.EqualFold(pr.HeadRepositoryOwner.Login, owner) {
			continue
		}
		if pr.BaseRefName == "" || (base != "" && base != pr.BaseRefName) {
			return ""
		}
		base = pr.BaseRefName
	}
	return base
}

// Call only with a successful PR list: a failed lookup must keep the last known
// base. The base is deliberately not part of gitMeta.key(), which resets this
// cache. Report a change so the caller can fetch and compare the new branch.
func (c *remoteCache) updatePullRequestBase(ctx context.Context, m gitMeta, prs []byte) bool {
	base := openPullRequestBase(prs, m.GitHubRepo)
	// The default branch itself is never compared, even with its own release PR.
	if base == m.DefaultBranch || base == m.Branch || m.Branch == m.DefaultBranch {
		base = ""
	}
	if base == c.PRBase {
		return false
	}
	if base != "" && !exactBranchName(ctx, m.Path, base) {
		return false
	}
	c.PRBase, c.BaseChecked, c.BaseError = base, time.Time{}, ""
	return true
}

// GitHub names are used in refs and commands. --branch also expands shorthand
// such as @{-1}, so require the exact name back.
func exactBranchName(ctx context.Context, path, name string) bool {
	out, err := git(ctx, path, "check-ref-format", "--branch", name)
	return err == nil && strings.TrimSpace(string(out)) == name
}

// The PR may target another branch than the default. Until GitHub has answered
// or failed once, the default-branch count could be unrelated to this branch.
func awaitingPullRequestBase(m gitMeta, c remoteCache) bool {
	return m.GitHubRepo != "" && m.Branch != "(detached)" && !m.Initial && c.ChecksAttempted.IsZero()
}

func (m gitMeta) withPullRequestBase(branch string) gitMeta {
	m.BaseBranch, m.BaseRef = m.DefaultBranch, m.DefaultRef
	if branch != "" && m.DefaultRemote != "" {
		m.BaseBranch, m.BaseRef = branch, "refs/remotes/"+m.DefaultRemote+"/"+branch
	}
	return m
}

func (s GitStatus) baseBranch() string {
	if s.prBase.branch != "" {
		return s.prBase.branch
	}
	return s.DefaultBranch
}

// Merged and approved returns are not listed: they pin the base of their own PR.
func usesComparisonBase(kind string) bool {
	return kind == "rebase" || kind == "synced" || isPublishAction(kind)
}

// A PR can be retargeted while its confirmation is open. The plan still names
// the old base, so it must be prepared and reviewed again.
func (p *CheckoutPlan) baseChanged(s GitStatus) bool {
	return usesComparisonBase(p.Kind) && p.prBase != s.prBase
}
