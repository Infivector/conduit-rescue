// Package gitread holds, as data, the guard the engine puts on every git command it runs in a
// checkout it does not own, and the function that makes a repo path safe to print. It runs no
// git itself, so it links no process runner. The engine's worktree code and any command
// that reads a checkout take the guard from here, so there is one copy.
package gitread

import "os"

// Read flags. A read the engine makes in a checkout carries them where the git command takes
// them.
const (
	// NoOptionalLocks keeps a read from taking the index lock that the owner's own git may
	// hold. It goes before the subcommand.
	NoOptionalLocks = "--no-optional-locks"
	// NoExtDiff stops a diff from running an external diff driver the repository names.
	NoExtDiff = "--no-ext-diff"
	// NoTextconv stops a diff from running a text converter the repository names.
	NoTextconv = "--no-textconv"
)

// configArgs precede every engine git invocation. Both keys name a program git executes and
// both are set in the repository's own config, which is repo-controlled content in an
// untrusted checkout: core.hooksPath points at a hook directory (the husky shape, fires on
// merge and checkout) and core.fsmonitor is executed by `git status`. An empty or
// non-directory value disables them for the invocation without touching stored config.
var configArgs = []string{
	"-c", "core.hooksPath=" + os.DevNull,
	"-c", "core.fsmonitor=",
}

// envAllowed is the environment an engine git command inherits. Git resolves helpers, filters
// and pagers through the environment, so the engine's full env is both an injection surface
// and a secret-leak channel into any subprocess git spawns. Worktree operations are entirely
// local (no fetch or push), so no credential or transport variable belongs here.
var envAllowed = []string{
	"PATH", // git needs to resolve its own subcommands
	"HOME", // git refuses some operations with no home
	"TMPDIR", "TEMP", "TMP",
	"SYSTEMROOT", "windir", "ComSpec", "PATHEXT", "USERPROFILE", // windows git needs these
	"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL",
	"GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL",
}

// envPinned are the non-interactive settings every engine git command gets, so git never
// opens an editor or pager, never prompts for credentials (a prompt would hang the turn) and
// never fetches a missing object on its own.
var envPinned = []string{
	"GIT_TERMINAL_PROMPT=0",
	"GIT_ASKPASS=",
	"GIT_EDITOR=true",
	"GIT_PAGER=cat",
	"GIT_NO_LAZY_FETCH=1",
}

// ConfigArgs returns a copy of the -c overrides every engine git invocation carries. Prepend
// them before the subcommand.
func ConfigArgs() []string { return append([]string(nil), configArgs...) }

// Env builds the minimal environment for an engine git command: each allowed variable lookup
// finds, then the pinned settings. Pass os.LookupEnv.
func Env(lookup func(string) (string, bool)) []string {
	env := make([]string, 0, len(envAllowed)+4)
	for _, k := range envAllowed {
		if v, ok := lookup(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return append(env, envPinned...)
}
