# Changes

What is new in each version of AIPM, newest first. The version at the top may still be on its way.

## 0.12.0

**AIPM on Windows.** The server, the command and the hooks work on Windows 11: projects in `C:\…` folders are registered and found again, hook commands are written so that `cmd`, Git's `bash` and PowerShell all run them, and Claude Code, Codex and Antigravity are found there. See [On Windows](README.md#on-windows).

**The Vault, to try out.** `aipm vault serve` runs a program of its own that keeps the admin logins of your databases and makes small, temporary accounts from them. Agents ask for one, you grant it with a passkey, or beforehand for one project within limits, and it is removed when its time is up. MySQL, MariaDB, PostgreSQL, Redis, Valkey and Linux servers over SSH work by themselves (`aipm vault ssh V3`), everything else with a driver of your own (`aipm vault driver guide`) or by hand. The vault can give its admin accounts new passwords now and again. You may let agents grant within limits you set: `aipm vault admin` is their command, and `aipm vault admin guide` tells them the job. AIPM shows what waits for you on Home and has an **Access** tab in each project once a vault is connected. Nobody independent has reviewed it yet: use it with test databases until then. See [The Vault](README.md#the-vault-temporary-access-for-agents).

- **Undo for a tick.** A todo that you tick off or close leaves the list, and a misclick was gone before you saw what it was. A notice now says which todo it was and takes the tick back; the row keeps an Undo of its own for ten minutes. The todo is exactly as before, with its due day, without a round that a chore never had, and the agents are told nothing of a tick that was taken back before they read of it. `POST /api/v1/todos/{todo}/undo`.
- **Filters for a long todo list.** From eight todos on: a field that finds words in titles, codes, details and metadata, a choice of who it is for, of which to show (late, with a day, put off, answered, coming back) and of the order, and a click on a value such as a file shows the todos with it. What is chosen stands in the address of the page. Sections fold away.
- **What became of a reply on a todo.** Under each of your replies it says whether an agent has it, which session, and the line the agent said it did with it. `delivery` on a reply in the API.
- **Pictures with what you write.** Paste a screenshot (Cmd+V) into the answer to a question, a request for a revision, a reply on a todo or a note; on a phone, "Add a picture". The agent's message names the pictures, and it looks at each with the `picture` tool or `aipm picture`. PNG, JPEG, WebP and GIF up to 8 MB, read by you and by the agents of that project only. See [Pictures with what you write](README.md#pictures-with-what-you-write).
- **Ask for a revision.** A question that cannot be answered as it stands is sent back to the agent with what you want to know first. It comes back as its next version under the same code, with what changed and the version before to read; until then it waits on the agent and not on you. An answer names the version it is to. Agents revise with `aipm ask --revise D4 --changed "..."` instead of closing a question and asking a new one. A todo that an agent rewords says so, with what it said before. See [A question that has to change](README.md#a-question-that-has-to-change).
- **A format for what agents write.** A todo or a question of an agent that is too long, or whose title is a row of codes, is refused by the server with every point named at once: a title of at most 140 characters with at most three codes, details of at most 1,200 characters, a question of at most 200, a background of at most 2,000, no paragraph or list item over 500, at most six options with short labels. What is longer goes into a file of the project, which the todo names. `aipm todo sync` refuses a list until its new and changed lines fit; what is ticked off, and everything you write yourself, is left alone. Open todos and questions from before say quietly on the board that their agent is asked to shorten them, and agents are told which ones at the start of a session and in `aipm status`. `not_in_format` on a todo and a decision in the API, and the error code `not_in_format`.
- **Where agents ask you what.** One rule that every agent gets by default: a decision for what you have to choose or answer, a todo for what only you can do, and the note of a module or phase for where the work stands. An agent that writes a question as a todo ("Decide: ...") is told to ask it as a decision. See [Where agents ask you what](README.md#where-agents-ask-you-what).
- **Built with Go 1.26.** AIPM asks for Go 1.26.12 and has the fixed versions of the libraries it uses. Go's check for known security holes, `govulncheck`, finds none in it; builds of earlier versions have some, most of them in Go itself. `go install` with an older Go, from 1.21 on, fetches the right one by itself.
- `--help` prints the help wherever it stands. `aipm service install --help` installed the service.
- `aipm connect`, stopped with Ctrl-C at the very moment it asks, withdraws its request then too.
- **A due day is that day for you too.** `--due 2026-12-30` and "(due 2026-12-30)" in `TODO.md` were kept as midnight where the agent runs. Further west the board showed the day before, and everywhere the todo was overdue as soon as its day began. It is noon of that day now.
- **Wake an ended conversation of Antigravity's `agy` command** from the board, as for Claude Code and Codex. The run may use the AIPM tools beside what your `agy` settings allow; what you deny there stays denied. A conversation that was closed counts as ended after a quarter of an hour, no longer after 36 hours. Conversations of Antigravity's app are not resumed.
- `agy` is found in `~/.local/bin` too, where its installer puts it now.
- `aipm install antigravity` and `aipm version` say that Antigravity is there when only its app is installed, without the `agy` command.
- In the rounds on a short screen, the notice "Take it back" no longer lies over the option that the keyboard reaches.
- JSON files and `AIPM.conf` may begin with the invisible mark that PowerShell writes.

## 0.11.0

**Every agent stays in its own project.** An agent reads and changes the project its session works in, and nothing of the others: plans, todos, questions, messages, lists and live events of another project are refused, with words that send the agent to you. The first project a session works in stays its own, wherever it changes directory to. You are not limited, and you can allow work across projects with a switch on the Rules page (`cross_project` in the settings of the API). A session no longer takes over a project that others are at work in, and `aipm status` in a folder that is no project no longer lists the projects there are. See [Every agent in its own project](README.md#every-agent-in-its-own-project).

- **Tools over HTTP need the project in their address now:** `https://aipm.example.com/mcp?project=0x78f`. Your own scripts with an agent token send it as `X-AIPM-Home: 0x78f`. Whoever has the `aipm` command has nothing to change.
- Versions of `aipm` before this one keep working and are held to their project where AIPM knows their session. Update them on every machine to hold them to it everywhere, and run `aipm install claude`, `codex` or `antigravity` again there.
- **A git worktree counts to its repository.** `aipm`, its tools and its hooks find the project of the repository there, also when the branch has no `AIPM.conf`, and `aipm project` in a worktree no longer moves the project's place into it.

**Heatmap.** A new page shows which agents are at work now, and when agents were at work in each project: by the hour for the last 24 hours, in quarters of a day for the last 7 days, or by the day for 4 weeks. It is made from the log of events, so it shows the weeks before the update too (`GET /api/v1/heatmap` in the API). See [When agents are at work](README.md#when-agents-are-at-work).

**One look.** The Classic look, the cartoon look of the versions up to 0.8, is gone, with its picker, its two commands in Cmd+K and the setting `look` of the API. The look that has been the default since 0.9.0 stays as it is, themes included. Every page loads less: the style sheet is a third smaller. Version 0.10.0 is the last one with both looks; it can be installed with its number (`go install github.com/7c/aipm/cmd/aipm@v0.10.0`) and runs on the same data.

**Dates on todos.** Every todo says when it was added, how long it has been waiting, when it is due ("due Nov 23, in 4d", or for how long it is overdue) and, once done, on which day. It does so on a project's Todos tab, on the cards of the rounds and in `aipm todo`; pointing at a date shows the exact time.

## 0.10.0

**Projects in progress and silent.** The server says for every project whether an agent uses AIPM there now (`presence` and `last_sign_at` in the API). The button Group, at the side and on Home in the Clear look, parts the projects by it: in progress, where an agent works, waits at its terminal, is connected or gave a sign in the last 15 minutes; and silent, where agents are probably offline. What needs you stays on top of its group, and the browser remembers the choice.

**New since you looked.** A line of "Since you last looked" opens the roadmap of that project with what agents changed, each with what became of it ("not started → done, a new note"). N, or the button, goes from one to the next, also into another plan, and ends in "I'm caught up", which now can be said for one project alone: the others keep their news. The roadmap has it as the filter New.

**Accept or send back.** Work that an agent put in review is accepted with Enter in the rounds, or sent back with N and what is missing; the roadmap has the same two buttons. Accepted, it is done. Sent back, it is not started again and says why until the agent takes it up. The agent hears of both.

**Two smoke alarms.** A question that you answered before in nearly the same words says so, with your answer and one press to give it again; the agent that asks is told too. And when an agent works on for half an hour, or ends its turn, without acknowledging what you said, Home and the delivery trail tell you: send it again or let it be. The agent gets one reminder before that.

**Added against done.** Each project says how many modules came into its plans in the last 7 days and how many got done; the roadmap says how much of a plan came in after it began, and draws the course of both for up to 8 weeks (`week` of a project, `added` of a plan, `scope` of a project's page in the API).

**In your status line.** `aipm line` says in one line how much needs you across your projects ("AIPM 7 need you · here 1 · Corner shop 3 · +2"). `aipm line install` puts it under Claude Code's prompt, and only if you have no status line of your own; `aipm line uninstall` takes it out. The same numbers are at `GET /api/v1/needs`. See [In Claude Code's status line](README.md#in-claude-codes-status-line).

**What became of your words.** An agent that acknowledges your answer or note can say in one line what it did with it (`aipm ack msg_… -m "v1 is gone"`, `reply` of the `inbox_ack` tool). The line stands in the delivery trail, under your question or message, and in the activity. It is shown as text and goes to no other session. Run `aipm install claude`, `codex` or `antigravity` again so that your agents learn it.

**Faster with many projects.** "Since you last looked" and Home no longer search the whole log and every item again for each project.

## 0.9.0

- A clearer look. What needs you comes first on every page, and amber means that and nothing else. The projects stand at the side, those that need you on top, with the number of things that wait; on a smaller screen they make room for a bar with a … menu, and on a phone the pages are at the bottom. Lines are thin, surfaces calm, text is larger and set in Atkinson Hyperlegible, which keeps 1, I and l and 0 and O apart in refs. The agents keep their faces. Nothing moved out of AIPM: every page, key and address is where it was.
- The look you had is one click away. The **Look** picker at the side (under … on a small screen), or "Look: Classic" in Cmd+K, brings the cartoon look of 0.8 back as it was, in every browser; "Clear" is the new one. The server keeps it as the setting `look` (`PATCH /api/v1/settings`, yours alone). All seven colour themes work in both, light and dark.
- The code beside a title, such as T4 or D2, is easy to find now: bold and on a ground of its own. It is what you say to an agent. Handles of projects stay quiet.
- On a phone, the open tab of a project comes into view when the tabs do not fit side by side.
- House rules: say once what every agent should do. Under **Rules** you write them in your words, for every project or only for some, for projects built with something, or for one kind of agent. Every session is told those that hold for it when it starts, and an open one hears what changed. Every save is a version, with its history and a way back. They stay on the board unless you choose, project by project, to keep them in the repository as well (`AGENTS.md`), where an agent writes and commits them. Where a rule and the project's own instructions disagree, the project's win and the agent asks you. **Make this a house rule** stands under your notes and answers, and what you said in several projects is suggested. Agents read them with `aipm rules` and the `house_rules` tool. See [House rules](README.md#house-rules).
- Agents hear who else is on a server. When a command goes with `ssh`, `scp`, `sftp` or `rsync` to a server on which an agent of another project was in the last half hour, the agent gets one line with the result of that command: who, and where to look before it changes something. `aipm ground db1.example.com` and the `ground` tool show all that is known about a server: who was there in the last 7 days, which projects live on it and the open work that names it, and a project's page names the servers it shares. Only the names of the servers leave the agent's machine, never the command. No command is held back, and you can switch it off for a server or a project. See [Servers that other projects use too](README.md#servers-that-other-projects-use-too).
- Run `aipm install claude`, `codex` or `antigravity` again on every machine: the hook before a shell command, the two tools and what agents are told about both are new.
- **You said before** also stands where you write to one project: under the note box and under Up next. It lists your earlier instructions, those you gave that project first. Picking one puts it in the field, or on a new line after what you wrote; nothing is sent by it.
- In Cmd+K, a screen reader on a touch screen reaches what can be done to a project, module or phase it found: "Actions for …" stands beside the list as a button for each.
- What you said before is yours alone: `GET /api/v1/sendoff` gives an agent an empty `said_before`, as `GET /api/v1/said-before` refuses it.
- The descriptions in `api/openapi.yaml` and in the API reference are whole again; 24 of them ended at their first comma.

## 0.8.0

- Answer a todo with more than a tick. Every todo has **Reply** and **Not needed** beside Edit. Reply asks back or says more; the todo stays open, and "Send and tick off" does both. Not needed closes a todo for good, a recurring one too, with why if you like. Your words, and the tick or close they come with, go to the project's agents as your words, naming the module or phase that waits on the todo. Agents answer on the todo itself (`aipm todo reply T5 "..."`, tool `todo_update` with action `reply`); the exchange shows under the todo as speech bubbles, and the card says "Claude answered". Until you react, the todo is also under "Needs you" on Home and in the rounds (N replies, D ticks off, X is not needed), and a browser that may send you notifications tells you. An agent's words are shown as text and pushed into no other session. In `TODO.md` a todo closed as not needed is crossed out as `- [x] Title (T5, not needed)`, both ways. Update `aipm` on every machine whose agents sync the same `TODO.md`: earlier versions stop at "not needed" there. Agents can close one too: `aipm todo done T5 --not-needed -m "why"`. Run `aipm install claude`, `codex` or `antigravity` again so that your agents learn to answer.
- Go through all your open todos in one run. **Your todos** beside "Start rounds" (or T on home) shows every open todo for you, in all projects, one card at a time, each answered with one key: go ahead, don't, done, later (out of the rounds for a week), not needed, or a reply. When several projects ask for the same thing, it is one card, and your answer goes to each of them. "Go through them" on a project's Todos tab does it for that project alone. See [Your open todos, one at a time](README.md#your-open-todos-one-at-a-time).
- Agents that forget the board are reminded. A session that has reported nothing for 8 turns, or for 30 minutes within one turn, gets one line with the facts: how long, what the board says is in progress, and what to call if that moved. It comes once, and again only after the session has reported and gone quiet once more. A session that has worked for 5 turns in a folder that is not a project is told once how to register it. This needs the hooks, but no new install. Helpers that an agent starts are not reminded, and what you tell the agent waits for the agent itself instead of going to a helper. See [When an agent forgets the board](README.md#when-an-agent-forgets-the-board).
- Google's Antigravity reports to AIPM, in its IDE and with its `agy` command. `aipm install antigravity` puts the AIPM plugin into Antigravity's folder of plugins (hooks, MCP tools and the skill), where Antigravity finds it by itself; `aipm uninstall antigravity` takes it out again. Its conversations show on the board as Antigravity sessions, are told their project and plan when they start, and get your answers and notes at their next step, when they would stop, or with your next message to them. Its hooks send AIPM the name of the event, the ids of the conversation, its folder, model and transcript file, and the names of the machine and the user, never what you type there. `aipm version` and `aipm connect` know Antigravity too, and say when the plugin is switched off. AIPM cannot wake an ended Antigravity conversation yet: open it in Antigravity and write in it. Tried with `agy` 1.6.3; the IDE reads the same plugin but has not been tried yet.

## 0.7.0

- The plan picker shows what is finished. Open it and every plan is under one heading, In progress, Completed, Abandoned or Archived; a completed plan has a green check and says when it was completed and how much is done ("completed 3d ago · 2/2 modules"). Beside the picker, the plan shown says how it ended, and you can archive or restore it. On a phone the picker and its entries are comfortable 44 px tap targets. See [Finished plans](README.md#finished-plans).
- Finished plans can be archived, and the agents decide. Fourteen days after a plan was finished, `aipm status` and the start of each session ask its agent whether it is still relevant: the agent archives it (`aipm plan archive PL1`, tool `plan_archive`) or keeps it and is asked again 14 days later. An archived plan keeps everything in it and can be restored (`aipm plan restore PL1`), but it is never the current plan again and `aipm status` names it without its modules. Plans finished under an earlier version count from their last change. Run `aipm install claude` or `aipm install codex` again so that your agents get the tool and the instructions.

## 0.6.0

- Agents may tick off your todos too. Most agents keep `TODO.md` themselves, so crossing a box under "For the human" in the file, or `aipm todo done`, now ticks it off on the board as well, and the row says which agent did it. What you ticked off, only you open again; a todo you wrote yourself keeps your words, and an agent still cannot give your todo to someone else. Boxes an agent crossed for you under an earlier version are ticked off at its next sync. A chore that rests says who ticked off its round, and a finished line for you is restored as finished when AIPM fills an empty board from the file. Run `aipm install claude` or `aipm install codex` again so that agents learn the new rule.

## 0.5.0

- Act on what you find, from any page. In Cmd+K, press Tab on a project, module or phase (on a phone, the › at the end of its row) to act on it without going there. For a module or phase: tell its agent about exactly that item, line something up for when the agent finishes, copy a reference for the chat, or open it. For a project: tell its agent, line something up, wake an ended session, copy the prompt, or open it. That works for an agent's shorthand ("P8 of M20") and for a reference pasted from the chat, and a note or Up next entry about an item of another plan reaches that item, whose plan the bar then names. The bar of the step names where the words go and wears that project's colours.
- When you write in Cmd+K, your own earlier instructions are offered, the ones you gave that project first. Enter or Tab puts one in the field, and a second Enter sends it. An instruction of several lines is offered as the one line it becomes.
- Cmd+K offers "Line it up for when the agent finishes…" in the project you are looking at, next to "Tell the agent…".
- Going back to the list in Cmd+K (Escape, Backspace in an empty field, or Back) puts back what you had typed there, and what it had found, and the keyboard stays in the field. A note, an Up next entry or an answer that could not be sent stays in the field, and Tab while writing no longer leaves it.
- Cmd+K puts the title that holds every word you typed first: "act 2" finds the project Act 2 before Act 1.
- Copying from Cmd+K works on a plain http address too, as the roadmap's copy button does.
- When you answer a question in Cmd+K, the bar names it title first, with its ref beside it, and the project it comes from, in that project's colours.
- On a phone, every row of Cmd+K is a comfortable 44 px tap target.

## 0.4.0

- A small button on every row of the roadmap copies a reference to that module or phase, to name it in the chat: "Retry logic (P8) of Billing webhooks (M20), AIPM 0x995/PL1/M20/P8". The agent's `resolve` tool and `aipm resolve` find the item from the whole line, also in a plan that is not the current one. Run `aipm install claude` or `aipm install codex` again so that your agents know what such a reference is.

## 0.3.0

- When a proxy in front of AIPM fails, the `aipm` command says so, with the size of the request and where to look, instead of only "HTTP 500", which looked like a fault in AIPM.
- Work that waits on you is answered where you see it. Under the item on the roadmap, under "Needs you" on Home and in the rounds, you tick off the todo it waits on or reply about it, instead of answering in the chat; the agent is told either way and moves the item on itself. An agent that sets an item to wait on you without saying what for is told to ask a question or to name your todo. Run `aipm install claude` or `aipm install codex` again to give your agents the new instructions. See [Work that waits on you](README.md#work-that-waits-on-you).
- A note or an Up next entry about a module or phase of a plan that is not the current one reaches that item, and no longer an item with the same ref in the current plan.
- The nginx example in the README keeps large requests in memory. Without that, nginx answers long plans and long todo lists with HTTP 500 when it may not write to its temporary folder. If you use the example, add `client_body_buffer_size 16m;`.

## 0.2.0

- The main copy of a project's todo list is now the file `TODO.md` in the project, kept and committed by the agents, so the list outlives anything AIPM stores. `aipm todo sync` (tool `todo_sync`) mirrors it on the board and writes into it what you added or ticked off there; after a loss of data it fills the board again, with the same codes. Run `aipm install claude` or `aipm install codex` again to give your agents the new instructions. See [TODO.md and the board](README.md#todomd-and-the-board).
- A question that you answered in the chat stops waiting on the board. The agent records what you said (`aipm close`, tool `decision_close`) and is reminded to whenever you type in a session that has open questions; you can close questions yourself with **Dismiss**, one or all of a project, and in rounds with C and X. See [Questions you answered in the chat](README.md#questions-you-answered-in-the-chat).
- A key pressed in an open menu on the rounds no longer answers the question behind it.
- Mirroring a list no longer undoes what you changed, ticked off or removed on the board.
- Claude Code and Codex are found when they are only an extension in VS Code or Cursor, with no command on the `PATH`: by `aipm install`, by the offer after `aipm connect`, and when an ended session is woken.
- `aipm version` shows everything that has a version: this command, the server, Claude Code and Codex on this machine and what they got from AIPM, in words, with what to do when something is out of step. `aipm install`, `aipm uninstall`, `aipm connect` and `aipm service` say the versions they deal with. A script that reads the version takes `aipm --version`, which still prints one line, or `aipm version --json`.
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
