package main

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// The PR base or default branch is compared with HEAD, independently of the branch's upstream.
type BranchBase struct {
	Branch   string `json:"branch"`
	Tracking string `json:"tracking"`
	Head     string `json:"head"`
	Behind   int    `json:"behind"`
	Note     string `json:"note,omitempty"`
}

func inspectBranchBase(ctx context.Context, s GitStatus, m gitMeta) *BranchBase {
	if m.BaseRef == "" || s.IsMainBranch || m.Initial || m.Branch == "(detached)" {
		return nil
	}
	base := &BranchBase{Branch: m.BaseBranch, Tracking: strings.TrimPrefix(m.BaseRef, "refs/remotes/")}
	base.Head = gitString(ctx, m.Path, "rev-parse", "--verify", m.BaseRef+"^{commit}")
	if base.Head == "" {
		base.Note = "Base branch comparison unavailable"
		return base
	}
	out, err := git(ctx, m.Path, "rev-list", "--count", m.OID+".."+base.Head, "--")
	if err != nil {
		base.Note = "Base branch comparison unavailable"
		return base
	}
	if _, err := fmt.Sscanf(string(out), "%d", &base.Behind); err != nil {
		base.Note = "Base branch comparison unavailable"
	}
	return base
}

// Fetch the base from the latest PR lookup, which can be newer than this reading.
func refreshBaseBranch(ctx context.Context, m gitMeta, c *remoteCache) {
	m = m.withPullRequestBase(c.PRBase)
	if m.BaseRef == "" {
		return
	}
	if m.BaseRef == m.Ref {
		c.BaseChecked, c.BaseError = c.Checked, c.Error
		return
	}
	_, err := fetchTrackingRef(ctx, m.Path, m.DefaultRemote, "refs/heads/"+m.BaseBranch, m.BaseRef, false)
	if err != nil {
		c.BaseError = "Base branch unavailable · cached comparison"
		return
	}
	c.BaseError, c.BaseChecked = "", time.Now()
}

func hasSuggestedActions(s GitStatus) bool {
	push := s.Ahead > 0 && s.Behind == 0 && s.PushTarget != "" && !s.Rewritten
	return s.CanReplaceRemote || canReturnAfterMerge(s) || (s.Rebased && s.PushTarget != "") || (!s.Rebased && (push || s.Behind > 0 || (s.Base != nil && s.Base.Behind > 0)))
}

// The GitHub lookup already matches repository and exact branch name. Only the
// merged tip on a clean checkout is eligible to return to the PR target branch.
func canReturnAfterMerge(s GitStatus) bool {
	return s.MergedPR != nil && s.MergedPR.SameHead && s.MergedPR.Base != "" &&
		s.MergedPR.Base != s.Branch && !s.IsMainBranch && s.Changes == 0 &&
		s.Conflicts == 0 && s.LocalNote == ""
}
