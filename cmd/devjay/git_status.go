package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

type GitStatus struct {
	Comparison    *HistoryComparison `json:"comparison,omitempty"`
	PushTarget    string             `json:"pushTarget,omitempty"`
	Rebased       bool               `json:"rebased,omitempty"`
	BranchWork    *BranchWork        `json:"branchWork,omitempty"`
	Branch        string             `json:"branch"`
	Head          string             `json:"head,omitempty"`
	Base          *BranchBase        `json:"base,omitempty"`
	DefaultBranch string             `json:"defaultBranch,omitempty"`
	IsMainBranch  bool               `json:"isMainBranch"`
	Summary       string             `json:"summary"`
	Tone          string             `json:"tone"`
	Changes       int                `json:"changes"`
	Conflicts     int                `json:"conflicts"`
	Ahead         int                `json:"ahead"`
	Behind        int                `json:"behind"`
	Tracking      string             `json:"tracking"`
	RemoteNote    string             `json:"remoteNote"`
	RemoteChecked string             `json:"remoteChecked"`
	Rewritten     bool               `json:"rewritten"`
	GitHub        string             `json:"github"`
	PullRequests  []PullRequestLink  `json:"pullRequests,omitempty"`
	Reviews       []ReviewFindings   `json:"reviews,omitempty"`
	MergedPR      *MergedPullRequest `json:"mergedPR,omitempty"`
	Checked       string             `json:"checked"`
	LocalNote     string             `json:"localNote,omitempty"`

	CanReplaceRemote bool            `json:"canReplaceRemote,omitempty"`
	syncedReturnKey  string          // Pins the checkout and its published upstream for a card-initiated return.
	prBase           pullRequestBase // The PR base used for Base; zero when it is the default branch.
	prBranch         string          // The branch's name on GitHub, which can differ from the local name.
	baseUnverified   bool            // GitHub has not said whether an open PR targets another branch.
}
type gitMeta struct {
	BranchGeneration                                  string
	BranchCreated                                     time.Time
	Path, Branch, OID, Ref, Remote, Merge, GitHubRepo string
	DefaultBranch, DefaultRemote, DefaultRef          string
	BaseBranch, BaseRef                               string // On DefaultRemote: the open PR's base, otherwise the default branch.
	prBase                                            pullRequestBase
	RemoteURL                                         string
	Initial, Comparable                               bool
	ReadError                                         error
}

func (m gitMeta) key() string {
	return m.RemoteURL + "\x00" + m.Ref + "\x00" + m.DefaultRemote + "\x00" + m.Branch + "\x00" + m.Remote + "\x00" + m.Merge + "\x00" + m.GitHubRepo + "\x00" + m.DefaultRef + "\x00" + m.BranchGeneration
}

type remoteCache struct {
	Key             string
	PRBase          string // Kept across failed lookups; empty means the default branch.
	PRBaseKnown     bool   // At least one lookup has succeeded for this key.
	BaseChecked     time.Time
	BaseError       string
	Checked         time.Time
	Attempted       time.Time
	ChecksAttempted time.Time
	CheckHeads      map[int]string
	ChecksRetry     bool
	Error           string
	Missing         bool
	Rewritten       bool
	GitHub          string
	PullRequests    []PullRequestLink
	Reviews         []ReviewFindings
	MergedPR        *MergedPullRequest
}

// Bound subprocess output as well as time; a huge working tree must not hang the
// UI. The buffer is a named field on purpose: embedding it would also promote
// ReadFrom, which io.Copy prefers over Write, and the limit would never apply.
const commandOutputLimit = 16 << 20

var errOutputLimit = errors.New("command output exceeded limit")

type limitedOutput struct {
	buf      bytes.Buffer
	limit    int
	truncate bool   // Keep the beginning and discard the rest without failing.
	stop     func() // Ends a command whose remaining output is not wanted.
	overflow bool
}

func (b *limitedOutput) Write(p []byte) (int, error) {
	room := b.limit - b.buf.Len()
	if len(p) <= room {
		return b.buf.Write(p)
	}
	b.overflow = true
	b.buf.Write(p[:room])
	if b.truncate {
		return len(p), nil
	}
	if b.stop != nil {
		b.stop()
	}
	return room, errOutputLimit
}

var toolPaths sync.Map

func toolPath(name string) string {
	key := name + "\x00" + os.Getenv("PATH")
	resolve, _ := toolPaths.LoadOrStore(key, sync.OnceValue(func() string { return resolveToolPath(name) }))
	return resolve.(func() string)()
}

// Apps opened from Finder get a minimal PATH. Git still has to find filters
// and credential helpers, such as git-lfs, that a package manager installed.
func commandPath(path string) string {
	directories := filepath.SplitList(path)
	for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
		if !slices.Contains(directories, dir) {
			directories = append(directories, dir)
		}
	}
	return strings.Join(directories, string(filepath.ListSeparator))
}

func resolveToolPath(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin"} {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return name
}

// Remote work cannot consume the slots reserved for short local readings.
var commandSlots = make(chan struct{}, 4)
var remoteCommandSlots = make(chan struct{}, 2)

// A large download may take minutes and must not hold up GitHub status.
var fetchCommandSlots = make(chan struct{}, 2)
var actionCommandSlots = make(chan struct{}, 2)

type commandFailure struct {
	err    error
	stderr string
}

func (e *commandFailure) Error() string { return e.err.Error() }
func (e *commandFailure) Unwrap() error { return e.err }
func exitedWith(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}
func gitDiagnostic(err error, prefix string) bool {
	var failure *commandFailure
	return errors.As(err, &failure) && strings.HasPrefix(strings.TrimSpace(failure.stderr), prefix)
}

func runCommand(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	return runCommandWithSlots(ctx, remoteCommandSlots, timeout, name, args...)
}
func runCommandWithSlots(ctx context.Context, slots chan struct{}, timeout time.Duration, name string, args ...string) ([]byte, error) {
	return runCommandWithEnv(ctx, slots, timeout, nil, name, args...)
}

func runCommandWithEnv(ctx context.Context, slots chan struct{}, timeout time.Duration, extraEnv []string, name string, args ...string) ([]byte, error) {
	return runCommandOutput(ctx, slots, timeout, extraEnv, nil, name, args...)
}

func runCommandOutput(ctx context.Context, slots chan struct{}, timeout time.Duration, extraEnv []string, output io.Writer, name string, args ...string) ([]byte, error) {
	return runCommandInputOutput(ctx, slots, timeout, extraEnv, nil, output, name, args...)
}

func runCommandInputOutput(ctx context.Context, slots chan struct{}, timeout time.Duration, extraEnv []string, input io.Reader, output io.Writer, name string, args ...string) ([]byte, error) {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// Queue time is not part of the subprocess timeout. The caller can still cancel.
	out := limitedOutput{limit: commandOutputLimit}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
		out.stop = cancel
	}
	cmd := exec.CommandContext(ctx, toolPath(name), args...)
	cmd.Stdin = input
	cmd.WaitDelay = time.Second
	// Git starts ssh, pack and filter processes. Signal the whole group, so a
	// timed-out fetch leaves no ssh behind and a stopped push stops uploading.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	overridden := map[string]bool{}
	for _, v := range extraEnv {
		k, _, _ := strings.Cut(v, "=")
		overridden[k] = true
	}
	for _, v := range os.Environ() {
		k, _, _ := strings.Cut(v, "=")
		if overridden[k] || (overridden["GIT_CONFIG_NOSYSTEM"] && strings.HasPrefix(k, "GIT_")) {
			continue
		}
		switch k {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_TERMINAL_PROMPT", "GIT_ASKPASS", "SSH_ASKPASS", "GIT_SSH_COMMAND", "GIT_OPTIONAL_LOCKS", "GH_PROMPT_DISABLED", "LC_ALL":
			continue
		}
		if k == "PATH" {
			v = "PATH=" + commandPath(strings.TrimPrefix(v, "PATH="))
		}
		cmd.Env = append(cmd.Env, v)
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/usr/bin/false", "SSH_ASKPASS=/usr/bin/false", "GIT_OPTIONAL_LOCKS=0", "GH_PROMPT_DISABLED=1", "LC_ALL=C")
	if !overridden["GIT_SSH_COMMAND"] {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND="+nonInteractiveSSH(os.Getenv("GIT_SSH_COMMAND")))
	}
	cmd.Env = append(cmd.Env, extraEnv...)
	if name == "git" {
		cmd.Env = gitCommandEnvironment(ctx, cmd.Env)
	}
	cmd.Stdout = &out
	if output != nil {
		cmd.Stdout = output
	}
	stderr := limitedOutput{limit: 1 << 20, truncate: true}
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // Whatever ignored SIGTERM.
	}
	if out.overflow {
		return out.buf.Bytes(), errOutputLimit
	}
	if ctx.Err() != nil {
		return out.buf.Bytes(), ctx.Err()
	}
	if err != nil {
		return out.buf.Bytes(), &commandFailure{err: err, stderr: stderr.buf.String()}
	}
	return out.buf.Bytes(), nil
}
func git(ctx context.Context, path string, args ...string) ([]byte, error) {
	return runCommandWithSlots(ctx, commandSlots, 8*time.Second, "git", append([]string{"-C", path}, args...)...)
}
func gitString(ctx context.Context, path string, args ...string) string {
	b, e := git(ctx, path, args...)
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
func parsePorcelain(data []byte) (GitStatus, gitMeta) {
	s := GitStatus{Tone: "muted"}
	m := gitMeta{}
	records := bytes.Split(data, []byte{0})
	for i := 0; i < len(records); i++ {
		line := string(records[i])
		switch {
		case strings.HasPrefix(line, "# branch.head "):
			m.Branch = strings.TrimPrefix(line, "# branch.head ")
			s.Branch = m.Branch
		case strings.HasPrefix(line, "# branch.oid "):
			m.OID = strings.TrimPrefix(line, "# branch.oid ")
			m.Initial = m.OID == "(initial)"
		case strings.HasPrefix(line, "# branch.upstream "):
			s.Tracking = strings.TrimPrefix(line, "# branch.upstream ")
		case strings.HasPrefix(line, "# branch.ab "):
			n, err := fmt.Sscanf(line, "# branch.ab +%d -%d", &s.Ahead, &s.Behind)
			m.Comparable = n == 2 && err == nil
		case strings.HasPrefix(line, "1 "), strings.HasPrefix(line, "? "):
			s.Changes++
		case strings.HasPrefix(line, "2 "):
			s.Changes++
			i++ // rename source is a separate NUL record
		case strings.HasPrefix(line, "u "):
			s.Conflicts++
			s.Changes++
		}
	}
	if m.Branch == "(detached)" {
		s.Branch = "Detached HEAD"
		if len(m.OID) >= 8 {
			s.Branch += " · " + m.OID[:8]
		}
	}
	return s, m
}
func failedLocalRead(path string, err error, message string) (GitStatus, gitMeta) {
	if message == "" {
		message = "Git status unavailable"
		if errors.Is(err, context.DeadlineExceeded) {
			message = "Status check timed out"
		}
	}
	return GitStatus{Tone: "warning", LocalNote: message}, gitMeta{Path: path, ReadError: err}
}

func inspectLocal(ctx context.Context, path string) (GitStatus, gitMeta) {
	return inspectLocalBase(ctx, path, pullRequestBase{})
}

// The PR base comes from the manager's state, never from the frontend. It is
// ignored when the checkout no longer has the identity it was read for.
func inspectLocalBase(ctx context.Context, path string, prBase pullRequestBase) (GitStatus, gitMeta) {
	s := GitStatus{Tone: "muted", Checked: time.Now().Format(time.RFC3339)}
	m := gitMeta{Path: path}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		if err == nil {
			err = errors.New("not a folder")
		}
		return failedLocalRead(path, err, "Folder unavailable")
	}
	inside, err := git(ctx, path, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		// Exit 128 alone also covers broken repositories, permission errors, etc.
		// A folder that is itself a Git directory has no working tree either.
		if exitedWith(err, 128) && (gitDiagnostic(err, "fatal: not a git repository (or any of the parent directories): .git") ||
			gitDiagnostic(err, "fatal: cannot use bare repository ")) {
			s.Summary = "Not a Git working tree"
			return s, m
		}
		return failedLocalRead(path, err, "")
	}
	if strings.TrimSpace(string(inside)) == "false" {
		s.Summary = "Not a Git working tree"
		return s, m
	}
	if strings.TrimSpace(string(inside)) != "true" {
		return failedLocalRead(path, errors.New("invalid repository response"), "")
	}
	// A status can already run filters. Check the repository's settings first.
	policy, err := readGitPolicy(ctx, path)
	if err != nil {
		return failedLocalRead(path, err, "")
	}
	if err := policy.err(); err != nil {
		return failedLocalRead(path, err, "Not monitored. "+err.Error())
	}
	// Looking inside a submodule would run Git with that submodule's settings.
	// Its checked-out commit is still compared; edits within it are not counted.
	data, err := git(ctx, path, "status", "--porcelain=v2", "--branch", "--ahead-behind", "-z", "--untracked-files=normal", "--ignore-submodules=dirty")
	if err != nil {
		return failedLocalRead(path, err, "")
	}
	s, m = parsePorcelain(data)
	m.Path = path
	s.Checked = time.Now().Format(time.RFC3339)
	if m.Branch == "" || m.OID == "" {
		return failedLocalRead(path, errors.New("incomplete repository status"), "")
	}
	if m.Branch != "(detached)" && !m.Initial {
		raw, err := git(ctx, path, "for-each-ref", "--format=%(upstream)%00%(upstream:remotename)%00%(upstream:remoteref)", "--", "refs/heads/"+m.Branch)
		if err != nil {
			return failedLocalRead(path, err, "")
		}
		parts := strings.Split(strings.TrimSpace(string(raw)), "\x00")
		if len(parts) != 3 {
			return failedLocalRead(path, errors.New("incomplete upstream response"), "")
		}
		m.Ref, m.Remote, m.Merge = parts[0], parts[1], parts[2]
		m.BranchGeneration, m.BranchCreated = branchCreation(ctx, path, m.Branch)
		// A checkout change during the reading must not publish a mixed identity.
		// Git shortens an ambiguous name differently here and there, but any short
		// form is the end of the full one.
		if (s.Tracking == "") != (m.Ref == "") || !strings.HasSuffix("/"+m.Ref, "/"+s.Tracking) {
			return failedLocalRead(path, errors.New("upstream changed during reading"), "")
		}
	}
	remote := m.Remote
	if remote == "" || remote == "." {
		remote = "origin"
	}
	s.DefaultBranch, err = defaultBranch(ctx, path, remote)
	if err != nil {
		return failedLocalRead(path, err, "")
	}
	if m.Remote == "origin" && m.Merge == "refs/heads/"+m.Branch && m.Ref == "refs/remotes/origin/"+m.Branch {
		s.PushTarget = "origin/" + m.Branch
	}
	s.Head = m.OID
	m.DefaultBranch, m.DefaultRemote = s.DefaultBranch, remote
	if s.DefaultBranch != "" {
		m.DefaultRef = "refs/remotes/" + remote + "/" + s.DefaultBranch
	}
	s.IsMainBranch = m.Branch == s.DefaultBranch || (s.DefaultBranch == "" && (m.Branch == "main" || m.Branch == "master" || m.Branch == "develop"))
	remoteURL, err := git(ctx, path, "remote", "get-url", remote)
	if err != nil && !(exitedWith(err, 2) && gitDiagnostic(err, "error: No such remote ")) {
		return failedLocalRead(path, err, "")
	}
	m.RemoteURL = strings.TrimSpace(string(remoteURL))
	m.GitHubRepo = githubRepo(m.RemoteURL)
	// The identity is complete here, so a base read for another one is rejected.
	if prBase.branch != "" && prBase.branch != m.pullRequestBranch() && !s.IsMainBranch && prBase.key == m.key() {
		m.prBase, s.prBase = prBase, prBase
	}
	m = m.withPullRequestBase(m.prBase.branch)
	s.prBranch = m.pullRequestBranch()
	s.Comparison, err = inspectHistoryComparison(ctx, m)
	if err != nil {
		return failedLocalRead(path, err, "")
	}
	s.Base = inspectBranchBase(ctx, s, m)
	if m.Ref != "" {
		s.Tracking = strings.TrimPrefix(m.Ref, "refs/remotes/")
	}
	if !s.IsMainBranch && m.BaseRef != "" && m.RemoteURL != "" && m.Comparable &&
		strings.HasPrefix(m.Ref, "refs/remotes/") && trackedPullRequestBranch(m.Remote, m.Merge) != "" &&
		s.Ahead == 0 && s.Behind == 0 && s.Changes == 0 && s.Conflicts == 0 {
		s.syncedReturnKey = m.key()
	}
	return s, m
}

// Prefer the remote's cached default branch without requiring a network request.
func defaultBranch(ctx context.Context, path, remote string) (string, error) {
	prefix := "refs/remotes/" + remote + "/"
	raw, err := git(ctx, path, "symbolic-ref", "--quiet", prefix+"HEAD")
	if err != nil && !exitedWith(err, 1) {
		return "", err
	}
	defaultRef := strings.TrimSpace(string(raw))
	if strings.HasPrefix(defaultRef, prefix) {
		return strings.TrimPrefix(defaultRef, prefix), nil
	}
	return "", nil
}

// Only complete local readings may replace the cache identity or saved status.
func applyLocalReading(s GitStatus, m gitMeta, cache *remoteCache, last *GitStatus) (GitStatus, bool) {
	if m.ReadError != nil {
		if last.Checked != "" {
			previous := *last
			previous.LocalNote = s.LocalNote + " · cached"
			return previous, false
		}
		return s, false
	}
	if m.key() != cache.Key {
		*cache = remoteCache{Key: m.key()}
	}
	// A remote commit may be amended before this checkout ever takes it.
	// If the local tip is still contained in the upstream, this is an ordinary
	// incoming update. An old remote event must not block its fast-forward.
	if m.Comparable && (s.Ahead == 0 || s.Behind == 0) {
		cache.Rewritten = false
	}
	*last = describeGit(s, m, *cache)
	return *last, true
}

func describeGit(s GitStatus, m gitMeta, c remoteCache) GitStatus {
	if s.Summary != "" {
		return s
	}
	switch {
	case s.Conflicts > 0:
		s.Summary = "Merge conflicts"
		s.Tone = "error"
	case m.Initial:
		s.Summary = "No commits yet"
		s.Tone = "muted"
	case m.Branch == "(detached)":
		s.Summary = "Detached HEAD"
		s.Tone = "warning"
	case m.Ref == "":
		s.Summary = "No upstream branch"
		s.Tone = "muted"
	case c.Missing:
		s.Summary = "Remote branch removed"
		s.Tone = "warning"
	case !m.Comparable:
		s.Summary = "Upstream comparison unavailable"
		s.Tone = "muted"
	case s.Ahead > 0 && s.Behind > 0:
		s.Summary = fmt.Sprintf("Diverged · %d ahead / %d behind", s.Ahead, s.Behind)
		s.Tone = "warning"
	case s.Behind > 0:
		s.Summary = fmt.Sprintf("%d commits behind · pull needed", s.Behind)
		s.Tone = "warning"
	case s.Ahead > 0:
		s.Summary = fmt.Sprintf("%d local commits ahead", s.Ahead)
		s.Tone = "info"
	default:
		s.Summary = "Up to date"
		s.Tone = "good"
	}
	if m.Ref != "" {
		if !c.Checked.IsZero() {
			s.RemoteChecked = c.Checked.Format(time.RFC3339)
		}
		if c.Error != "" {
			s.RemoteNote = c.Error
		} else if c.Checked.IsZero() {
			s.RemoteNote = "Remote not checked yet"
		}
		if s.RemoteNote != "" && s.Summary == "Up to date" {
			s.Summary = "Matches last known remote"
			s.Tone = "muted"
		}
	}
	if s.Changes > 0 && s.Tone == "good" {
		s.Tone = "info"
	}
	s.baseUnverified = unverifiedPullRequestBase(m, c)
	if awaitingPullRequestBase(m, c) {
		// These all compare with the default branch, which may be the wrong one.
		s.Base, s.BranchWork, s.Rebased = nil, nil, false
	}
	if s.Base != nil {
		base := *s.Base
		if base.Note == "" {
			switch {
			case c.BaseError != "":
				base.Note = c.BaseError
			case c.BaseChecked.IsZero():
				base.Note = "Base branch not checked yet"
			case s.baseUnverified:
				base.Note = "GitHub could not be checked for a PR with another target"
			}
		}
		s.Base = &base
	}
	if c.Missing {
		s.Rebased = false
		s.BranchWork = nil
		s.CanReplaceRemote = false
	}
	if s.Rebased && s.Conflicts == 0 {
		s.Summary, s.Tone = "Rebased · ready to publish", "info"
		if s.RemoteNote != "" {
			s.Summary = "Rebased · remote not verified"
		}
	}
	s.Rewritten = (c.Rewritten && (!m.Comparable || (s.Ahead > 0 && s.Behind > 0))) || s.CanReplaceRemote
	s.GitHub = c.GitHub
	s.PullRequests = c.PullRequests
	s.Reviews = c.Reviews
	if mergedPRMatchesBranch(c.MergedPR, m) && !s.IsMainBranch {
		merged := *c.MergedPR
		merged.SameHead = m.OID != "" && m.OID == merged.Head
		s.MergedPR = &merged
		s.GitHub = fmt.Sprintf("PR #%d · Merged", merged.Number)
		s.Reviews = nil
		if link, ok := pullRequestLink(m.GitHubRepo, merged.Number, "Merged", false); ok {
			link.OtherAuthor = merged.OtherAuthor
			s.PullRequests = []PullRequestLink{link}
		}
	}
	return s
}
func refreshRemote(ctx context.Context, m gitMeta, c *remoteCache) {
	c.Attempted = time.Now()
	defer func() { c.Attempted = time.Now() }()
	c.Error = ""
	c.Missing = false
	if m.Ref != "" && m.Remote != "" && m.Remote != "." && strings.HasPrefix(m.Ref, "refs/remotes/") && strings.HasPrefix(m.Merge, "refs/heads/") {
		old := gitString(ctx, m.Path, "rev-parse", "--verify", m.Ref)
		_, err := fetchTrackingRef(ctx, m.Path, m.Remote, m.Merge, m.Ref, false)
		if err != nil {
			c.Error = "Remote check failed · cached comparison"
			if ctx.Err() == nil {
				_, lookup := networkGit(ctx, remoteCommandSlots, 10*time.Second, m.Path, "ls-remote", "--exit-code", "--heads", "--", m.Remote, m.Merge)
				var exit *exec.ExitError
				if errors.As(lookup, &exit) && exit.ExitCode() == 2 {
					c.Missing = true
					c.Error = "Remote branch no longer exists"
				}
			}
		} else {
			c.Checked = time.Now()
			next := gitString(ctx, m.Path, "rev-parse", "--verify", m.Ref)
			if old != "" && next != "" && old != next {
				_, err = git(ctx, m.Path, "merge-base", "--is-ancestor", old, next)
				var exit *exec.ExitError
				c.Rewritten = errors.As(err, &exit) && exit.ExitCode() == 1
			}
		}
	} else if m.Remote == "." {
		c.Checked = time.Now()
	}
	// The PR names the branch to compare with. Read it before fetching that
	// branch; its remote-tracking ref may not exist yet.
	var prs []byte
	lookup := m.hasPullRequestLookup()
	if lookup {
		var err error
		prs, err = listOpenBranchPRs(ctx, m)
		c.ChecksAttempted = time.Now()
		c.CheckHeads = pullRequestHeads(prs, m.GitHubRepo)
		c.ChecksRetry = err != nil || c.CheckHeads == nil
		if !c.ChecksRetry {
			c.updatePullRequestBase(ctx, m, prs)
		}
	}
	refreshBaseBranch(ctx, m, c)
	c.GitHub = ""
	if m.GitHubRepo == "" && isSSHRemote(m.RemoteURL) {
		c.GitHub = "GitHub info unavailable for this remote host"
	}
	c.Reviews = nil
	c.PullRequests = nil
	c.MergedPR = nil
	if lookup {
		if c.ChecksRetry {
			c.GitHub = "GitHub unavailable"
		} else {
			owner := strings.Split(m.GitHubRepo, "/")[0]
			c.GitHub = prSummary(prs, owner)
			c.PullRequests = openPullRequestLinks(prs, m.GitHubRepo)
			if c.GitHub == "No open pull request" {
				merged, err := runCommand(ctx, 15*time.Second, "gh", "pr", "list", "--repo", "github.com/"+m.GitHubRepo, "--head", m.pullRequestBranch(), "--state", "merged", "--limit", "20", "--json", "number,state,headRefName,headRefOid,baseRefName,headRepository,mergedAt,url")
				if err == nil {
					c.MergedPR, err = latestMergedPR(merged, m.GitHubRepo, m.pullRequestBranch())
				}
				if err != nil {
					c.GitHub = "GitHub unavailable"
				}
				if mergedPRMatchesBranch(c.MergedPR, m) {
					if link, ok := pullRequestLink(m.GitHubRepo, c.MergedPR.Number, "Merged", false); ok {
						links := []PullRequestLink{link}
						refreshPullRequestAuthors(ctx, m.GitHubRepo, links)
						c.MergedPR.OtherAuthor = links[0].OtherAuthor
					}
				}
				return
			}
			refreshPullRequestAuthors(ctx, m.GitHubRepo, c.PullRequests)
			reviewCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			var open []pullRequest
			if json.Unmarshal(prs, &open) == nil {
				for _, pr := range open {
					if strings.EqualFold(pr.HeadRepositoryOwner.Login, owner) {
						if report := fetchReviewFindings(reviewCtx, m.GitHubRepo, pr); report != nil {
							c.Reviews = append(c.Reviews, *report)
						}
					}
				}
			}
		}
	}
}
func githubRepo(remote string) string {
	if strings.HasPrefix(remote, "git@github.com:") {
		remote = "https://github.com/" + strings.TrimPrefix(remote, "git@github.com:")
	}
	u, err := url.Parse(remote)
	if err != nil || !strings.EqualFold(u.Hostname(), "github.com") {
		return ""
	}
	parts := strings.Split(strings.Trim(strings.TrimSuffix(u.Path, ".git"), "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	return parts[0] + "/" + parts[1]
}
func prSummary(data []byte, owner string) string {
	var prs []pullRequest
	if json.Unmarshal(data, &prs) != nil {
		return "GitHub unavailable"
	}
	var labels []string
	for _, pr := range prs {
		if !strings.EqualFold(pr.HeadRepositoryOwner.Login, owner) {
			continue
		}
		label := "Open"
		switch pr.ReviewDecision {
		case "APPROVED":
			label = "Approved"
		case "CHANGES_REQUESTED":
			label = "Changes requested"
		case "REVIEW_REQUIRED":
			label = "Review required"
		}
		if pr.IsDraft {
			label = "Draft"
		}
		labels = append(labels, fmt.Sprintf("PR #%d · %s", pr.Number, label))
	}
	if len(labels) == 0 {
		return "No open pull request"
	}
	return strings.Join(labels, "; ")
}

// Compatibility entry point for callers without visibility/power policy.
func watchGit(ctx context.Context, path string, publish func(GitStatus)) {
	watchGitWithControl(ctx, path, newGitWatchControl(), publish)
}
