---
name: usage-limits
description: "Shows the usage limits and the locked out time of the last 30 days on this machine, then continues a task a limit cut off. Use when the person asks how much time usage limits cost them or wants to continue a cut off task in this agent or another one. Runs the conduit-rescue command installed on this machine."
argument-hint: "[list | resume <# or key> [--to <agent>]]"
allowed-tools: "Bash(conduit-rescue) Bash(conduit-rescue *)"
---

Run the conduit-rescue command on this machine and show the person what it prints, as it is.

The person asked for: $ARGUMENTS

- With nothing more asked, run `conduit-rescue`. It counts the usage limits in this machine's session logs for the last 30 days.
- To see the sessions a limit cut off, run `conduit-rescue list`.
- To continue one, do not run `resume` yourself: it asks a question before it starts an agent, so it needs a terminal of its own. Show the person this command to paste into a terminal: `conduit-rescue resume <# or key>`, with `--to <agent>` added for another agent.

If the shell says conduit-rescue is not found, run nothing else and say only: conduit-rescue is not installed. Install it with npm install -g conduit-rescue, or get the program from github.com/Infivector/conduit-rescue.

Run no other command and do not read the session logs yourself.
