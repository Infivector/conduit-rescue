# conduit-rescue

[![CI](https://github.com/Infivector/conduit-rescue/actions/workflows/ci.yml/badge.svg)](https://github.com/Infivector/conduit-rescue/actions/workflows/ci.yml)
[![npm](https://img.shields.io/npm/v/conduit-rescue)](https://www.npmjs.com/package/conduit-rescue)
[![Licence](https://img.shields.io/badge/licence-Apache--2.0-blue)](LICENSE)

Hit a usage limit in Claude Code or Codex? Continue the task in another agent, or in the
same one after the reset. It also shows how many hours usage limits cost you.

```
npx conduit-rescue list                    # the sessions a limit cut off
npx conduit-rescue resume 1 --to codex     # continue the first one in Codex
npx conduit-rescue resume 1                # continue it in the agent it began in
```

`list` reads the session logs the agents already keep on your computer. It shows when each
session stopped and when its limit resets. If the reset is close, waiting is often the
better choice.

`resume` takes a session's number or key from `list`. It shows the exact command and asks
before it starts anything. In another agent it first writes a handover file with your last
request, the files git shows as changed and a record of the conversation, and the other
agent starts in the session's folder. In the same agent it continues the agent's own
session.

You can continue in Claude Code, Codex, OpenCode or Hermes Agent.

It links none of Go's network packages, needs no account and sends nothing over the network.
The agent you continue in reads the handover, so that text goes to that agent's provider.
The screen says this before you answer. It runs on macOS and Linux.

## See what usage limits cost you

```
npx conduit-rescue
```

It prints one screen for the last 30 days. This is the screen for a set of made-up logs:

```
Last 30 days on this machine

  Agent         Sessions   Usage limits   Cut off mid-task   Locked out
  Claude Code         16      7 (Fable)                  8    27 h 22 m
  Codex                2              1                  1     2 h 25 m

  Claude Code logs here start on Tue 24 Nov, so its figures cover 29 days.
  Codex logs here start on Wed 9 Dec, so its figures cover 14 days.
  Also seen: 1 short rate limit and 1 billing stop. Not counted above.
  Still locked out: Claude Code until Wed 30 Dec 17:30. Counted up to now.
  Not read in this version: Hermes Agent and OpenCode.

Hit a usage limit 8 times. 9 sessions were cut off mid-task.
Locked out for 29 h 47 m in all. That includes nights: it runs from each stop to
the reset time the agent gave, or to the next reply when one came sooner.

See the sessions cut off mid-task: conduit-rescue list
Read from the session logs on this machine. Nothing was sent over the network.

Switch agents mid-task without the terminal: Conduit,
infivector.com/products/conduit
```

- **Sessions.** The sessions each agent's logs hold for the period.
- **Usage limits.** How many times the agent recorded that you had reached a usage limit,
  with the model the limit named when it named one.
- **Cut off mid-task.** Sessions a limit stopped in the middle of a task.
- **Locked out.** The time from each stop to the reset time the agent gave, or to the
  agent's next reply when that came sooner. It includes nights, and the screen says so.

The lines under the table say what the figures leave out:

- when an agent's logs start later than the period, since the agents delete old logs
- short rate limits and billing stops, which are not usage limits
- a lockout that is still running, which is counted up to now
- a session file that could not be read
- the agents this version does not read

`--days N` changes the period. `--json` prints the same figures for scripts. `--share`
prints the screen as plain text to post, with counts only.

## More on continuing a session

Add `--dry-run` to see what `resume` would read, write and run: it reads the session logs
to find the session and writes and runs nothing. Add `--print` to get everything ready and
see the command to paste, with no agent started. For another agent that still writes the
handover file, deletes handover files older than 7 days and reads git.

## What it does with your data

- The command links none of Go's network packages and runs with the network denied. Two of
  the proofs in Tests below check these two claims.
- The first screen and `list` read only the agents' own session logs.
- Continuing in another agent also runs read-only git commands in that session's folder, to
  list the files that changed.
- To continue in another agent it writes a handover file in your user cache folder. Known
  secret shapes are removed first, which cannot catch every secret. The agent you continue
  in reads that file, so the text goes to that agent's provider. The screen says this
  before you answer. Handover files older than 7 days are deleted the next time you
  continue a session in another agent, and answering no deletes the one just written.
- The first screen and `--share` hold counts only. `list` shows folder names, and
  `--titles` adds the first line of each request.

## Install

With Node.js 18 or later, run it with no global install:

```
npx conduit-rescue
```

Or install it, which the plugins below need:

```
npm install -g conduit-rescue
```

Or download the program from the releases of this repository: one macOS program for Intel
and Apple silicon, signed and notarized, and Linux programs for x86_64 and arm64, each with
a minisign signature. `SHA256SUMS` holds the checksums of the three programs. The release
notes give the line that checks a signature. There is no Windows build.

## Commands

```
Usage:
  conduit-rescue                      count the usage limits in your agents' logs
  conduit-rescue list                 the sessions a limit cut off mid-task
  conduit-rescue resume <# or key>    continue one of them
  conduit-rescue hook <agent>         for agent plugins: read a hook event on standard input

Options:
  --days N       how many days back to count, 30 by default, at most 365
  --json         the first screen as JSON, for scripts
  --share        the first screen as plain text to post
  --all          list: also the sessions picked up again later
  --titles       list: add the first line of each request
  --to <agent>   resume: continue in another agent, by name
  --print        resume: show the command to paste and start no agent
  --dry-run      say what it would read, write and run. Writes and runs nothing
  --help         this help
  --version      the version

Exit codes:
  0  done, or you answered no
  1  could not do it
  2  wrong usage
  When resume starts an agent, the agent's own exit code.

It reads the session logs on this machine and sends nothing over the network.
```

## Plugins

This repository is also a plugin marketplace for Claude Code and Codex. Each plugin is a
thin wrapper: it holds no program and runs `conduit-rescue` when it is on your PATH. So the
plugins need the command on your PATH first:

```
npm install -g conduit-rescue
```

Or download the program from the releases of this repository and put it on your PATH.
`npx conduit-rescue` alone is not enough for the plugins: it runs the command once and
installs nothing.

### Claude Code

In a Claude Code session:

```
/plugin marketplace add Infivector/conduit-rescue
/plugin install conduit-rescue@conduit-rescue
```

On Claude Code 2.1.275 or later one line does both:

```
/plugin install conduit-rescue --marketplace Infivector/conduit-rescue
```

From a shell:

```
claude plugin marketplace add Infivector/conduit-rescue
claude plugin install conduit-rescue@conduit-rescue
```

Then type `/conduit-rescue:usage-limits` to see the usage limits and the locked out time of
the last 30 days, or `/conduit-rescue:usage-limits list` to see the sessions a limit cut off.
Claude runs the command and shows what it prints. To continue a session it shows the
`resume` command for you to paste into a terminal, because resume asks before it starts an
agent.

The plugin also has a hook. When a turn ends on a usage limit, your terminal shows a desktop
notification: "Claude Code hit its usage limit. Run conduit-rescue list in a terminal, then
conduit-rescue resume to continue in another agent." It needs no reply from Claude, so it
works at the limit. It is sent as one OSC 9 notification, which iTerm2, Kitty, Ghostty and
WezTerm show. macOS Terminal, the VS Code terminal panel and the Claude Code desktop app do
not, and then nothing shows. Inside tmux it shows only with passthrough turned on
(`allow-passthrough`, tmux 3.3 or later). It shows only while the Claude Code screen is open.
The hook reads only
the event Claude Code passes it and stores nothing.

At the limit the slash command cannot run, since it needs a reply from Claude. Type
`! conduit-rescue list` in the prompt instead: Claude Code runs it in your shell and shows
the output. Claude's reply to that output fails while the limit holds.

Other ways back exist too. The Claude Code desktop app can continue a session by itself when
a limit resets, if you turn that on. Claude Code deletes session logs after 30 days by default
(`cleanupPeriodDays`), so older limits are not counted.

### Codex

From a shell:

```
codex plugin marketplace add Infivector/conduit-rescue
codex plugin add conduit-rescue@conduit-rescue
```

Or start Codex, type `/plugins` and install `conduit-rescue` from there. Start a new session,
then ask Codex how much time usage limits cost you, or pick `usage-limits` from `/skills`.
Codex runs the command and shows what it prints. The Codex plugin is a skill only, with no
notification: Codex has no event for a turn that ends on a usage limit.

## Questions

**Will this get my account banned?** It reads files the agents wrote on your own disk and
makes no network call. It uses no account of yours. Continuing starts the other agent's
own program with your own sign-in, the same as typing the command yourself. We cannot
speak for any vendor's terms.

**Why not wait for the reset?** Often you should. `list` shows each reset time.

**The locked out time looks high.** It includes nights. It stops at the agent's next reply
or at the reset, whichever came first.

**It says my logs start later than 30 days ago.** The agents delete old logs. Claude Code
keeps 30 days unless you changed that. The screen says when each agent's logs start.

**It asked whether I trust the folder.** That is the agent you continued in. An agent asks
that the first time it opens a folder.

**Which logs does it read?** Claude Code and Codex. It honours `CLAUDE_CONFIG_DIR` and
`CODEX_HOME`. Logs of other agents are not read in this version.

## Build

You need Go at the version in `go.mod`. From the root of this repository:

```
scripts/release/rescue/build.sh rescue-v<version> out
```

`out` then holds the macOS universal binary, the Linux x86_64 and arm64 binaries and
`SHA256SUMS`. The build uses no cgo, no paths and no build id, so the same source and Go
version give the same bytes.

The script builds with the `go` first on your PATH, whatever `GOTOOLCHAIN` says, and prints
the version it used. Another Go version gives different bytes, so put the release's Go
version first on your PATH before you compare.

## Check a release

Build the tag of the release with the Go version its notes name, then compare your
`SHA256SUMS` lines for the Linux binaries with the published ones. The published macOS
binary is signed after the build, so its bytes differ from an unsigned build.

## Tests

```
go test ./...
```

The tests include five proofs:

1. It links none of Go's network packages (`net`, the packages under `net/`, `crypto/tls`
   and `golang.org/x/net`) and only an allowlist of other packages.
2. It runs with the network denied: the first screen, `--share`, `--json`, `list`, the dry
   run, `resume --to <another agent> --print` and the hook print the same inside a sandbox
   with no network as outside it.
3. A run changes nothing in the agents' logs or the work folders, also when those folders
   are denied for writing.
4. The first screen, `--share`, `--json`, the error messages and the hook print no planted
   secret, home path, folder name, request text or session id.
5. A real run opens no more session files than its `--dry-run` counts, runs only the git
   and agent commands it lists and deletes only the old handovers it names.

A proof that cannot run on your machine is skipped; set `CONDUIT_RESCUE_PROOFS=required` to
make it fail instead.

## About this repository

This repository is a copy of the command's source, made from the Conduit source at each
release. Changes are made there and copied here, so pull requests here are not merged.
`CONTRIBUTING.md` says how to report a problem and `SECURITY.md` how to report a vulnerability.

## Licence

See `LICENSE`.

`THIRD_PARTY_NOTICES` holds the licences of the code the program links: the Go standard
library and `golang.org/x/sys`.

## From the makers of Conduit

[Conduit](https://infivector.com/products/conduit/) runs the coding agents you already use
as one engineering team, in your environment. In the app you can switch agents in the
middle of a session when one hits its limit.
