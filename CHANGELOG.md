# Changes

What is new in each version of AIPM, newest first. The version at the top may still be on its way.

## 0.2.0

- The main copy of a project's todo list is now the file `TODO.md` in the project, kept and committed by the agents, so the list outlives anything AIPM stores. `aipm todo sync` (tool `todo_sync`) mirrors it on the board and writes into it what you added or ticked off there; after a loss of data it fills the board again, with the same codes. Run `aipm install claude` or `aipm install codex` again to give your agents the new instructions. See [TODO.md and the board](README.md#todomd-and-the-board).
- Mirroring a list no longer undoes what you changed, ticked off or removed on the board.
- Claude Code and Codex are found when they are only an extension in VS Code or Cursor, with no command on the `PATH`: by `aipm install`, by the offer after `aipm connect`, and when an ended session is woken.
- `aipm hook` typed by hand says what it is for instead of waiting for ever.
- The README has a chapter on [secure access from other machines](README.md#secure-access-from-other-machines), with every way to set it up.

## 0.1.0

The first public version.

- One binary with everything in it: server, web UI, command line, MCP server, and the hooks and skill it installs into Claude Code and Codex.
- Agents register projects, upload plans and report progress by themselves; every module and phase has a title a person understands.
- Questions from all agents are answered in one place, on a desktop or a phone, and the answer is pushed back into the agent's session.
- Rounds, a morning catch-up, standing answers, instructions lined up for the next idle agent, and a send-off for the evening.
- A todo list per project, for you, the agents and anybody else, with chores that come back.
- Use from other machines: sign-in, TLS, and pairing with a code that you approve.
- An open browser tab says when the server was updated.
- Everything that happens is written to an audit log on your own machine, kept for 7 days.
