package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A repository's own configuration is data from whoever supplied the folder:
// an archive, a shared disk, or a tracked folder laid out like a Git directory.
// Git runs several of its settings as commands, even for a plain status.
//
// These values are forced on every Git command. The environment ranks above
// repository configuration, keeps argument positions unchanged, and also
// reaches the Git processes that Git itself starts inside submodules.
var gitForcedConfig = [][2]string{
	{"safe.bareRepository", "explicit"}, // Never adopt a tracked folder as a Git directory.
	{"core.fsmonitor", "false"},
	{"log.showSignature", "false"},
}

type gitHookNamesKey struct{}

// Git 2.54 can define hooks in configuration. They ignore core.hooksPath and
// can only be turned off by name.
func withoutConfiguredHooks(ctx context.Context, names []string) context.Context {
	return context.WithValue(ctx, gitHookNamesKey{}, names)
}

func gitCommandEnvironment(ctx context.Context, env []string) []string {
	pairs := slices.Clone(gitForcedConfig)
	names, _ := ctx.Value(gitHookNamesKey{}).([]string)
	for _, name := range names {
		pairs = append(pairs, [2]string{"hook." + name + ".enabled", "false"})
	}
	// Keep entries inherited from the user's environment; later ones win.
	count := 0
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		value, ok := strings.CutPrefix(entry, "GIT_CONFIG_COUNT=")
		if ok {
			count = 0
			if n, err := strconv.Atoi(value); err == nil && n > 0 {
				count = n
			}
		}
		return ok
	})
	for i, pair := range pairs {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", count+i, pair[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", count+i, pair[1]))
	}
	return append(env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", count+len(pairs)))
}

type gitPolicy struct {
	ssh     string   // Effective core.sshCommand.
	hooks   []string // Every hook defined in configuration, in any scope.
	prePush bool     // One of them runs before a push.
	blocked string   // A repository setting that would run an unrecognized command.
}

type blockedGitConfigError struct{ key string }

func (e *blockedGitConfigError) Error() string {
	return "This repository's Git config can run a command (" + e.key + "). Move that setting to your global Git config if you trust it."
}

func (p gitPolicy) err() error {
	if p.blocked == "" {
		return nil
	}
	return &blockedGitConfigError{p.blocked}
}

// Listing configuration runs none of it. Only the repository's own scopes are
// restricted: system, global and environment settings belong to the user.
func readGitPolicy(ctx context.Context, path string) (gitPolicy, error) {
	out, err := git(ctx, path, "config", "--list", "-z", "--show-scope")
	if err != nil {
		return gitPolicy{}, err
	}
	return parseGitPolicy(string(out))
}

func parseGitPolicy(data string) (gitPolicy, error) {
	p := gitPolicy{}
	fields := strings.Split(strings.TrimSuffix(data, "\x00"), "\x00")
	if data == "" {
		return p, nil
	}
	if len(fields)%2 != 0 {
		return p, errors.New("incomplete Git configuration")
	}
	for i := 0; i < len(fields); i += 2 {
		scope := fields[i]
		key, value, _ := strings.Cut(fields[i+1], "\n")
		section, name, ok := strings.Cut(key, ".")
		if !ok {
			continue
		}
		subsection := ""
		if last := strings.LastIndex(name, "."); last >= 0 {
			subsection, name = name[:last], name[last+1:]
		}
		if section == "hook" && subsection != "" {
			if !slices.Contains(p.hooks, subsection) {
				p.hooks = append(p.hooks, subsection)
			}
			p.prePush = p.prePush || (name == "event" && value == "pre-push")
		}
		if key == "core.sshcommand" {
			p.ssh = value
		}
		if (scope == "local" || scope == "worktree") && p.blocked == "" && runsUnknownCommand(section, subsection, name, value) {
			p.blocked = key
		}
	}
	return p, nil
}

func runsUnknownCommand(section, subsection, name, value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	switch section {
	case "core":
		switch name {
		case "sshcommand":
			return !plainSSHCommand(value)
		case "gitproxy", "alternaterefscommand":
			return true
		}
	case "filter":
		return (name == "clean" || name == "smudge" || name == "process") && !plainCommand(value, "git-lfs", "git-crypt", "git-annex")
	case "credential":
		return name == "helper" && !plainCredentialHelper(value)
	case "remote":
		switch name {
		case "uploadpack":
			return !plainCommand(value, "git-upload-pack")
		case "receivepack":
			return !plainCommand(value, "git-receive-pack")
		case "vcs":
			return true
		}
	case "gpg":
		return name == "program" && !plainCommand(value, "gpg", "gpg2", "gpgsm", "ssh-keygen", "op-ssh-sign")
	case "protocol":
		return name == "allow" && (subsection == "" || subsection == "ext") && value != "never"
	}
	return false
}

// One program and literal arguments: no quoting tricks, expansion, redirection
// or second command. Only the program itself may be quoted, as git-crypt does.
var literalCommand = regexp.MustCompile(`^(?:"([^"$` + "`" + `\\]+)"|([A-Za-z0-9._/+-]+))((?:[ \t]+[A-Za-z0-9%._/=:,@+~-]+)*)$`)

// Bare names are found on PATH, which never includes the repository. Absolute
// paths must be where the system and package managers install programs.
func literalProgram(value string) (program string, arguments []string) {
	match := literalCommand.FindStringSubmatch(value)
	if match == nil {
		return "", nil
	}
	program = match[1] + match[2]
	if strings.Contains(program, "/") {
		trusted := slices.ContainsFunc([]string{"/usr/", "/bin/", "/opt/homebrew/", "/opt/local/", "/Applications/", "/Library/Developer/"}, func(prefix string) bool {
			return strings.HasPrefix(program, prefix)
		})
		if !trusted || filepath.Clean(program) != program {
			return "", nil
		}
	}
	return program, strings.Fields(match[3])
}

func plainCommand(value string, programs ...string) bool {
	program, _ := literalProgram(value)
	return program != "" && slices.Contains(programs, filepath.Base(program))
}

// Choosing a key or port is ordinary per-repository setup. ProxyCommand,
// LocalCommand, PKCS11Provider and a custom config file can all run programs.
func plainSSHCommand(value string) bool {
	program, arguments := literalProgram(value)
	if program == "" || filepath.Base(program) != "ssh" {
		return false
	}
	for i := 0; i < len(arguments); i++ {
		option := arguments[i]
		switch {
		case slices.Contains([]string{"-4", "-6", "-a", "-C", "-q", "-T", "-v", "-x"}, option):
		case slices.Contains([]string{"-i", "-p", "-l"}, option):
			i++
			if i == len(arguments) {
				return false
			}
		case strings.HasPrefix(option, "-o"):
			setting := strings.TrimPrefix(option, "-o")
			if setting == "" {
				i++
				if i == len(arguments) {
					return false
				}
				setting = arguments[i]
			}
			name, _, ok := strings.Cut(strings.ToLower(setting), "=")
			if !ok || !slices.Contains([]string{"addkeystoagent", "batchmode", "connecttimeout", "hostname", "identitiesonly", "identityagent", "identityfile",
				"port", "preferredauthentications", "serveralivecountmax", "serveraliveinterval", "stricthostkeychecking", "user", "userknownhostsfile"}, name) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func plainCredentialHelper(value string) bool {
	if command, ok := strings.CutPrefix(value, "!"); ok {
		program, arguments := literalProgram(command)
		return program != "" && filepath.Base(program) == "gh" && slices.Equal(arguments, []string{"auth", "git-credential"})
	}
	// A name selects git-credential-<name>; an absolute path runs as is.
	program, _ := literalProgram(value)
	return program != ""
}

// Ref updates hold lock files. Cancelling one can leave its lock behind, which
// blocks the ref until somebody deletes it by hand, so finish what was started.
func updateRef(ctx context.Context, path string, args ...string) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	ctx = context.WithoutCancel(ctx)
	policy, err := readGitPolicy(ctx, path)
	if err == nil {
		err = policy.err()
	}
	if err != nil {
		return nil, err
	}
	return git(withoutConfiguredHooks(ctx, policy.hooks), path, append([]string{"-c", "core.hooksPath=/dev/null", "update-ref"}, args...)...)
}

func partialPacks(directory string) []string {
	files, _ := filepath.Glob(filepath.Join(directory, "tmp_*"))
	return files
}

// An interrupted fetch leaves its partial pack behind and the next one starts
// again from zero. Remove only files that appeared during our own attempt and
// that no process has open, since another Git client may be fetching as well.
func removeAbandonedPacks(ctx context.Context, directory string, before []string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	for _, file := range partialPacks(directory) {
		if slices.Contains(before, file) {
			continue
		}
		if info, err := os.Lstat(file); err != nil || !info.Mode().IsRegular() {
			continue
		}
		// lsof exits 1 without output when nothing has the file open.
		out, err := runCommandWithSlots(ctx, commandSlots, 5*time.Second, "/usr/sbin/lsof", "-w", "-t", "--", file)
		if exitedWith(err, 1) && len(out) == 0 {
			os.Remove(file)
		}
	}
}
