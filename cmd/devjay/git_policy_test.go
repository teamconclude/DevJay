package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func markerCommand(t *testing.T) (string, func() bool) {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "ran")
	return "touch '" + marker + "'; cat", func() bool {
		_, err := os.Stat(marker)
		os.Remove(marker)
		return err == nil
	}
}

// Git allows a repository to track a folder laid out like a Git directory. A
// Site inside an ordinary clone must not adopt that folder's configuration.
func TestTrackedGitDirectoryIsNotARepository(t *testing.T) {
	command, ran := markerCommand(t)
	folder := filepath.Join(trackedFixture(t), "app")
	inner := trackedFixture(t)
	if err := os.CopyFS(folder, os.DirFS(filepath.Join(inner, ".git"))); err != nil {
		t.Fatal(err)
	}
	config := "[core]\n\trepositoryformatversion = 0\n\tbare = false\n\tworktree = .\n\tfsmonitor = \"" + command + "\"\n"
	if err := os.WriteFile(filepath.Join(folder, "config"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	s, m := inspectLocal(context.Background(), folder)
	if ran() {
		t.Fatal("monitoring ran a command from a tracked folder")
	}
	if m.Branch != "" || s.Summary != "Not a Git working tree" {
		t.Fatalf("tracked folder was adopted as a repository: %+v", s)
	}
}

func TestRepositoryConfigurationCannotRunCommands(t *testing.T) {
	for _, tc := range []struct{ name, key string }{
		{"file monitor", "core.fsmonitor"}, {"clean filter", "filter.evil.clean"}, {"process filter", "filter.evil.process"},
		{"ssh", "core.sshCommand"}, {"credentials", "credential.helper"}, {"upload pack", "remote.origin.uploadpack"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := trackedFixture(t)
			command, ran := markerCommand(t)
			if tc.key == "credential.helper" {
				command = "!" + command
			}
			fixtureGit(t, repo, "config", tc.key, command)
			if err := os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("* filter=evil\n"), 0600); err != nil {
				t.Fatal(err)
			}
			// Same size and a new time, so a status has to read the contents.
			entries, _ := os.ReadDir(repo)
			for _, entry := range entries {
				if entry.Type().IsRegular() {
					os.Chtimes(filepath.Join(repo, entry.Name()), time.Now(), time.Now().Add(-time.Hour))
				}
			}
			s, m := inspectLocal(context.Background(), repo)
			if m.ReadError == nil {
				var c remoteCache
				refreshRemote(context.Background(), m, &c)
			}
			if _, err := actionGit(context.Background(), repo, "fetch", "origin"); tc.key != "core.fsmonitor" && err == nil {
				t.Error("an action accepted the setting")
			}
			if ran() {
				t.Fatal("a repository setting ran its command")
			}
			if tc.key == "core.fsmonitor" {
				if m.ReadError != nil {
					t.Fatalf("a setting DevJay overrides stopped monitoring: %v", m.ReadError)
				}
				return
			}
			var blocked *blockedGitConfigError
			if !errors.As(m.ReadError, &blocked) || !strings.EqualFold(blocked.key, tc.key) || !strings.Contains(s.LocalNote, blocked.key) {
				t.Fatalf("unsafe setting was not reported: %+v %v", s, m.ReadError)
			}
		})
	}
}

func TestGitPolicyRecognizesOrdinarySettings(t *testing.T) {
	for _, tc := range []struct {
		key, value string
		blocked    bool
	}{
		{"filter.lfs.process", "git-lfs filter-process", false},
		{"filter.lfs.clean", "git-lfs clean -- %f", false},
		{"filter.git-crypt.smudge", `"git-crypt" smudge`, false},
		{"filter.git-crypt.clean", `"/opt/homebrew/bin/git-crypt" clean`, false},
		{"filter.lfs.clean", "git-lfs clean; curl example.invalid", true},
		{"filter.lfs.clean", "./git-lfs clean", true},
		{"filter.lfs.clean", "/usr/../tmp/git-lfs clean", true},
		{"filter.lfs.clean", "git-lfs clean $(id)", true},
		{"filter.lfs.required", "true", false},
		{"core.sshcommand", "ssh -i ~/.ssh/work -o IdentitiesOnly=yes -p 2222", false},
		{"core.sshcommand", "ssh -oProxyCommand=evil", true},
		{"core.sshcommand", "ssh -o ProxyCommand=evil", true},
		{"core.sshcommand", "ssh -F config", true},
		{"core.sshcommand", "ssh -i", true},
		{"core.sshcommand", "/tmp/ssh", true},
		{"credential.helper", "osxkeychain", false},
		{"credential.https://github.com.helper", "!/opt/homebrew/bin/gh auth git-credential", false},
		{"credential.helper", "!evil", true},
		{"credential.helper", "/tmp/evil", true},
		{"remote.origin.uploadpack", "git-upload-pack", false},
		{"remote.origin.vcs", "evil", true},
		{"core.gitproxy", "evil", true},
		{"gpg.program", "/opt/homebrew/bin/gpg", false},
		{"gpg.program", "/tmp/gpg", true},
		{"protocol.ext.allow", "always", true},
		{"protocol.file.allow", "always", false},
		{"core.hookspath", ".husky", false},
	} {
		for _, scope := range []string{"local", "worktree", "global", "system", "command"} {
			p, err := parseGitPolicy("local\x00core.bare\nfalse\x00" + scope + "\x00" + tc.key + "\n" + tc.value + "\x00")
			want := tc.blocked && (scope == "local" || scope == "worktree")
			if err != nil || (p.blocked != "") != want {
				t.Errorf("%s %s=%s: blocked=%q %v", scope, tc.key, tc.value, p.blocked, err)
			}
		}
	}
	if p, err := parseGitPolicy("local\x00alias.novalue\x00"); err != nil || p.blocked != "" {
		t.Fatalf("key without a value: %+v %v", p, err)
	}
}

func TestConfiguredHooksDoNotRun(t *testing.T) {
	repo := trackedFixture(t)
	fixtureGit(t, repo, "branch", "other")
	command, ran := markerCommand(t)
	command = strings.TrimSuffix(command, "; cat") + "; :" // Hooks receive arguments.
	fixtureGit(t, repo, "config", "hook.odd = name.event", "post-checkout")
	fixtureGit(t, repo, "config", "hook.odd = name.command", command)
	fixtureGit(t, repo, "switch", "other")
	if !ran() {
		t.Skip("this Git version has no configured hooks")
	}
	if _, err := actionGit(context.Background(), repo, "switch", "main"); err != nil {
		t.Fatal(err)
	}
	if ran() {
		t.Fatal("an action ran a configured hook")
	}
	fixtureGit(t, repo, "config", "hook.odd = name.event", "reference-transaction")
	ran()
	_, m := inspectLocal(context.Background(), repo)
	var c remoteCache
	refreshRemote(context.Background(), m, &c)
	if c.Error != "" || ran() {
		t.Fatalf("background refresh ran a configured hook: %q", c.Error)
	}
}

func TestInheritedGitConfigurationIsKept(t *testing.T) {
	env := gitCommandEnvironment(withoutConfiguredHooks(context.Background(), []string{"a=b"}), []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=me"})
	if !slices.Contains(env, "GIT_CONFIG_KEY_0=user.name") || !slices.Contains(env, "GIT_CONFIG_KEY_4=hook.a=b.enabled") || !slices.Contains(env, "GIT_CONFIG_COUNT=5") || slices.Contains(env, "GIT_CONFIG_COUNT=1") {
		t.Fatalf("%q", env)
	}
}

func TestCommandOutputIsBounded(t *testing.T) {
	out, err := runCommandWithSlots(context.Background(), make(chan struct{}, 1), 20*time.Second, "sh", "-c", "trap '' PIPE; while :; do head -c 1000000 /dev/zero || sleep 1; done")
	if !errors.Is(err, errOutputLimit) || len(out) != commandOutputLimit {
		t.Fatalf("kept %d bytes: %v", len(out), err)
	}
	// Diagnostics never fail a command, but they are bounded as well.
	_, err = runCommandWithSlots(context.Background(), make(chan struct{}, 1), 20*time.Second, "sh", "-c", "head -c 5000000 /dev/zero >&2; exit 3")
	var failure *commandFailure
	if !errors.As(err, &failure) || !exitedWith(err, 3) || len(failure.stderr) != 1<<20 {
		t.Fatalf("unbounded diagnostics: %v", err)
	}
}

func TestTimedOutCommandStopsItsChildren(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	_, err := runCommandWithSlots(context.Background(), make(chan struct{}, 1), 500*time.Millisecond, "sh", "-c", "(trap '' TERM; exec sleep 30) & echo $! > '"+pidFile+"'; wait")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(pidFile)
	pid := 0
	for _, c := range strings.TrimSpace(string(data)) {
		pid = pid*10 + int(c-'0')
	}
	if pid == 0 {
		t.Fatal("child never started")
	}
	for range 100 {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("child outlived its command")
}

func TestInterruptedFetchRemovesItsPartialPack(t *testing.T) {
	repo := trackedFixture(t)
	packs := filepath.Join(repo, ".git", "objects", "pack")
	other := filepath.Join(packs, "tmp_pack_other")
	if err := os.WriteFile(other, []byte("another client's download"), 0600); err != nil {
		t.Fatal(err)
	}
	abandoned := filepath.Join(packs, "tmp_pack_ours")
	t.Setenv("DEVJAY_TEST_PACK", abandoned)
	installGitShim(t, `for arg in "$@"; do if test "$arg" = fetch; then printf partial > "$DEVJAY_TEST_PACK"; exec sleep 20; fi; done`)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			if _, err := os.Stat(abandoned); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	if _, err := fetchTrackingRef(ctx, repo, "origin", "refs/heads/main", "refs/remotes/origin/main", false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(abandoned); !os.IsNotExist(err) {
		t.Fatal("partial pack was left behind")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("removed a file that DevJay did not create")
	}
}

func TestCancelledRefUpdateFinishes(t *testing.T) {
	repo := trackedFixture(t)
	head := fixtureGit(t, repo, "rev-parse", "HEAD")
	installGitShim(t, `for arg in "$@"; do if test "$arg" = update-ref; then sleep .3; break; fi; done`)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := updateRef(ctx, repo, "refs/devjay/test", head, ""); err != nil {
		t.Fatal(err)
	}
	if fixtureGit(t, repo, "rev-parse", "refs/devjay/test") != head {
		t.Fatal("ref update was interrupted")
	}
	<-ctx.Done()
	if _, err := updateRef(ctx, repo, "refs/devjay/late", head, ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("started after cancellation: %v", err)
	}
}

func TestGitMetadataEventsIgnoreCaches(t *testing.T) {
	r := gitObservationRoots{site: "/w", worktree: "/w", gitDir: "/w/.git", common: "/w/.git"}
	for path, want := range map[string]bool{
		"/w/.git": true, "/w/.git/HEAD": true, "/w/.git/index": true, "/w/.git/refs/heads/a": true, "/w/.git/logs/HEAD": true, "/w/.git/rebase-merge/done": true,
		"/w/.git/modules/sub/HEAD": true, "/w/.git/modules/a/b/refs/heads/main": true, "/w/.git/modules/sub/objects/ab": false, "/w/.git/modules/sub/index": false,
		"/w/.git/lfs/tmp/1": false, "/w/.git/sharedindex.0a": false, "/w/.git/fsmonitor--daemon/cookies/1": false, "/w/.git/objects/ab": false, "/w/.git/index.lock": false,
		"/w/file": true, "/w/.gitignore": true,
	} {
		if r.relevant(filesystemEvent{Path: path}) != want {
			t.Errorf("%s: want %v", path, want)
		}
	}
}
