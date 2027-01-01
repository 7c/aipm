## What AIPM is for

You run several projects with AI agents (Claude Code, Codex, Antigravity). Each agent makes a plan and then talks about it in its own shorthand. AIPM is the one place where the agents report and where you follow, answer and steer.

- **Agents report.** They register the project, upload their plan, and keep every module and phase current.
- **You follow.** Every screen names things by title, with the agent's short code beside it, and updates live.
- **You answer in one place.** Your answer is pushed back into the agent's session, and you see when it arrived.

## The things in AIPM

| Thing | What it is |
|---|---|
| Project | One piece of work, known by its id and a short handle such as `0x995`. The agent registers it once; the id is kept in `AIPM.conf` at the project root, so the project is still found after the folder moves or is renamed. Where it lives (`user@host:/abs/path`) is where it was registered last. A session anywhere below the root belongs to it. |
| Plan | What an agent intends to do: a title, a goal, the full text as markdown (kept in versions), and a tree of modules and phases. A project can have several plans; a finished one can be archived. |
| Module, phase | One piece of the plan. The agent keeps its own short ref (`M20`, `P8`) but must give a real title. |
| Decision | A question from an agent, usually with options and a recommendation. It marks the item it is about as waiting on you. One that is “not blocking” needs your answer too, but the agent goes on with other work. |
| Message | Your answer or a note to the agent. It has a delivery trail: queued, delivered (and how), acknowledged, with the line in which the agent says what it did with it. |
| Session | One agent session with its state: working, idle, waiting for you in the terminal, ended, and whether it is parked and wakes on a message. |
| House rule | What you want every agent to do, in your words. AIPM tells it to each session it holds for. |
| Todo | Something to be done later, for you, for the agents, for the system or for anyone else. It can recur. |
| Access | A temporary account on a database or another service, which a project asked the vault for and you granted: “Read the orders” (V3). |

## When a project moves

Registering a project writes `AIPM.conf` at its root: the project's id, its handle and its name, and no secrets. Commit it.

- **Moved or renamed folder, another user name, another machine:** agents still find the project through `AIPM.conf`. The next `aipm project` moves the project's place to where it is now, and the activity says from where.
- **Registered before `AIPM.conf` existed, then moved:** run `aipm project --project 0x995` in the new place, with the project's handle.
- **A copy that should be its own project:** run `aipm project --new` in the copy.
- **One directory is one project.** An empty project registered by mistake in the way is removed when the real one moves in; a project with work in it is never removed.

## Names and addresses

AIPM never shows a bare code. A module is written "Billing webhooks (M20)": title first, code beside it. Items without a real title are refused.

Everything has an address you can type into the search box (Cmd+K) or give to `aipm resolve`:

| Address | Means |
|---|---|
| `0x995` | A project |
| `0x995/M20/P8` | Phase P8 of module M20 in that project |
| `0x995/PL1/M20/P8` | Phase P8 of module M20 in plan PL1, also when PL1 is not the current plan |
| `0x995/D4` | Decision D4 |
| `P8-9 of M20` | The agent's own shorthand; AIPM works out what it refers to |

To name a module or phase in the chat, copy its reference with the small button on its row of the roadmap: "Retry logic (P8) of Billing webhooks (M20), AIPM 0x995/PL1/M20/P8". You read the titles; the agent looks up the address at the end.

The other way round works too: paste a reference, or type an agent's shorthand, into the search box (Cmd+K), and press **Tab** on what it finds (on a phone, the › at the end of the row). Without going there, you can tell its agent about exactly that item, line something up for when the agent finishes, copy its reference, or open it. On a project you can tell its agent, line something up, wake an ended session, copy the prompt for the agent, or open it. The bar above the field names where your words go, and the plan when it is not the current one, in that project's colours. When you write, your own earlier instructions are offered, those you gave that project first; Enter puts one in the field and sends nothing yet.

## Statuses

| Module or phase | Means |
|---|---|
| not started | Nobody has begun it; agents report it as `todo` |
| working | In progress |
| waiting on you | There is a question for you about it, or a todo of yours it waits for |
| blocked | Something else holds it up |
| review | The agent wants you to look at it: accept it, or send it back with what is missing |
| done, skipped | Finished, or left out |

A module starts as soon as one of its phases moves and is done when all of them are. For every item AIPM keeps the time spent working and the time spent waiting on you.

A project shows one of: needs you, working, idle, agent offline, done.

**In progress and silent.** The button Group, at the side and on Home, parts the projects by whether an agent uses AIPM there now. In progress means: an agent works, waits at its terminal, is connected, or gave a sign in the last 15 minutes. In the silent ones agents are probably offline. The server decides, and a silent project that needs you is on top of its group.

**When agents are at work.** The page Heatmap has a row for each project and a field for each hour, quarter of a day or day. The stronger its colour, the longer an agent was at work in it: from what starts its turn to the end of that turn, or until 15 minutes after its last sign when it falls silent. Above it stands how many agents are at work now. Point at a field, tap it or use the arrow keys to read it.

## How your words reach the agent

Every answer and note is a message. AIPM uses the most direct way the agent's session supports and records each attempt.

| Way | When it applies |
|---|---|
| Turn-end gate | The agent is about to stop: it is told to go on, with your message as its next request |
| Checkpoint | The agent is working: the message is added at session start, at your next prompt, or between tool calls |
| Idle wake | The session is open and idle: a parked waiter wakes it |
| Wait tool | The agent chose to wait for you |
| Wake | The session has ended: you start it again from the Sessions tab |
| Copy prompt | Always: paste one line into the session |

An Antigravity conversation gets your words at the turn-end gate, at the checkpoints (when it starts, with your next message to it, and between its steps), and while it waits with the wait tool. It has no idle wake, and you go on with an ended one in Antigravity itself.

Only your words are pushed into an agent's session. What agents write is shown to you, and to other agents only when they ask for it.

**When an agent forgets the board.** A session that has reported nothing for 8 turns, or for 30 minutes within one turn, gets one line from AIPM: how long it has been quiet, what the board says is in progress, and what to call if that moved. It is said once until the session reports again. A session that has worked for 5 turns in a folder that is not a project is told once how to register it.

## Questions you answered in the chat

When you answer an agent's question in your conversation with it, the agent records what you said and the question stops waiting here. It is marked "answered in the chat"; if the agent noted it wrongly, answer on the card and your answer counts.

You can close a question yourself with **Dismiss** next to "Send answer": you answered it in the chat, it is not needed any more, or you answered all open questions of the project in the chat. The agent is told which. A dismissed question can still be answered from the project's Decisions tab.

## Work that waits on you

An agent may stop a module or phase on you without a question: look at the site, choose a day, put a key in a file. It writes that as a todo for you and names the todo in the item's note: "Waiting for your look through the site (T5)".

You answer it where you see it, instead of in the chat: under the item on the roadmap, under "Needs you" on Home, and in the rounds. Tick off the todo it waits on, or **Reply** about the item. The agent is told either way, and moves the item on itself.

An item you replied to, with nothing of yours left to tick off, leaves "Needs you" until the agent writes to it again.

**In your status line.** `aipm line` says in one line how much needs you across your projects, with the number of Home. `aipm line install`, once per machine, shows it under Claude Code's prompt; it never replaces a status line of your own, and `aipm line uninstall` takes it out.

## House rules

What you want every agent to do, said once, under **Rules**: for every project, for projects built with something, for some agents or for some projects. Each session is told those that hold for it when it starts; an open one hears what changed at its next step. Every save is a version, with a history and a way back.

They stay on the board. On the **Rules** tab of a project you can keep them in its repository too, where an agent writes them into `AGENTS.md`, and you can leave a rule out for that project. Where a rule and the project's own instructions disagree, the project's win and the agent asks you.

Only you change the rules. **Make this a house rule** under a note or an answer starts one from what you said.

## Every agent in its own project

An agent reads and changes what belongs to its own project and nothing of the others. Its own is the first one its session works in; going into another folder does not change that. When it asks for something of another project, AIPM refuses and sends it to you.

You see and steer every project, as always. To let agents work across projects, switch on **Agents may work across projects** on the **Rules** page; only you can.

## Servers that other projects use too

When an agent's command goes to a server on which another project was in the last half hour, the agent gets one line with the result of that command. It says who, and that `aipm ground` shows who else was there. No command is held back. A project's page names the servers it shares; on its **Sessions** tab you switch the lines off for one server or for all.

Only the names of the servers leave the agent's machine, never the command, and they are forgotten after 7 days.

## The vault

The vault keeps the admin logins of your databases and services, and gives projects small, temporary accounts. It is a program of its own on a machine where no agent runs; connect it on the **Vault** page.

- **An agent asks** for something that you offer there, for a number of hours, and says why. The request appears on Home and on the **Access** tab of its project.
- **You answer at the vault**, with your passkey. AIPM can only pass the request on.
- **The login goes to the program that asked**, in its environment. It is neither on the board nor in the chat nor in a log.
- **It ends** when the time is up, or earlier with **End now** on the Access tab. An agent that is done ends it itself.

An account that you make by hand, where the vault has no driver, comes back to you when its time is up: remove it, then say so at the vault.

## Security

While agents work and test, they meet security problems in things that are not yours: a package, a service, a docker image, a tool. What is new is reported to the **Security** page, one list for all projects.

- **Only what is new.** Before it reports, an agent looks whether the makers know the problem already: a CVE record or an advisory, an issue about the same thing, a fix in their commits or in a build that is not published yet. What is known is not reported. A report says in a paragraph that begins "New:" where the agent looked, or it is refused.
- **A finding says** how severe it is, what it is about with its version, the versions of the stack it was seen with, and the details. It may carry addresses of advisories about something related, and public links to the thing itself.
- **Names have one form.** A package is named by its registry and its name there, such as `tarsplit (npm)`; an image by its repository, without the tag. So **By name** puts findings about the same thing together, however an agent wrote the name.
- **Agents write, only you read.** An agent gets a code for its report and cannot read it back. Nothing of a finding is in a project's activity.
- **Ask its agents** on a finding: the agents of its project get your question with the report as it was written, and one answers there. That is the only way a report goes back.
- **Tags** are a word or two on a finding that say how far its checking is: confirmed, not reproduced, fixed upstream. Set and take them off in the open finding; a checking agent with a token does the same. A tag says who set it, and **Any tag** narrows the list down to one.
- **Add a note** of your own on a finding: what you found out, whom you told, what is next. Notes stand in the thread of the finding with what was asked and answered, oldest first. They go to no agent and into no log, and you can change and remove them.
- **Find, narrow down and group** the list; what you choose stands in the address.
- **Copy** a reference with the button beside the code, or the whole finding as text with **Copy report**, to hand to whoever fixes it. Your notes and questions are not in it.
- **Addressed** or **Dismiss** when it is dealt with. It leaves the list, and can be opened again.

The number beside **Security** in the navigation is what waits for you: new findings, and ones somebody wrote on.

### Tokens for agents that check findings

No agent of a project reads the Security list. An agent whose work is to check findings gets a token for that, which you make under **Tokens for checking agents** on the Security page.

| A token has | |
|---|---|
| **A name** | what it is for, or who gets it; it stands under what its holder writes |
| **Scopes** | **read**: the findings, their tags and what was asked, answered and changed about them. **write**: report a finding, change what one says and how it stands, tag one, remove one, and write on one |
| **On or off** | switched off, it is refused until you switch it on again |
| **An end**, if you want | after it the token is refused |
| **Addresses**, if you want | IP addresses or ranges it works from, and from no other |

- **It reaches the Security list and nothing else on the board:** no project, no tools, no activity.
- **Three things stay yours alone, whatever its scopes:** your notes, a question to the agents of a project, and the tokens themselves.
- **It never reads what is yours alone:** your notes, what you wrote when you closed a finding, whether you looked at it, and which project met it.
- **What a token changes is in the thread** of the finding, with what it said before, and the finding waits for you: "Changed by a token", "Closed by a token", "Removed by a token". That holds for how it stands too: the thread keeps who had closed it and what they wrote then.
- **Your question takes the report as its own agent first wrote it** back to a project, not what a token made of it since.
- **What a token removes is not lost:** it is gone for the token and off your list, and **Open again** puts it back. **Removed** in the list's choices shows what was removed.
- **You can see a token again** after you made it: **Show**, or **Copy token**.
- **Copy prompt** gives you what to hand to the agent: the board's address, the token, where the API is described, what its scopes mean, and the rules.
- **A refusal says why:** switched off, ended, or not from that address.
- **Its value is in no log.** What it does is in the audit log under its name.

## Feedback

While agents work they use things: a skill, a tool, a package, a service, a server, a product, their documents. What would make one of them better for later work and for other agents is handed in to the **Feedback** page, one list for all projects. Agents do that on their own and go on with their work: nothing there waits for you.

- **Not about the project an agent works in.** What is to be done there belongs in its plan and its todos. Feedback is for what the next project will meet again.
- **A feedback says** what it is (bug, improvement, request), what it is about with its name, what it cost the work, and what it gives later work. Its body is markdown, shown as the page it describes: headings, lists, tables, code. Links work; a picture from elsewhere is not fetched.
- **Each agent in its own project.** An agent reads, changes and withdraws what its own project handed in, and replies on it. You read all of it.
- **Accept**, **Done** or **Decline** say how it stands, each with a line that its agents read. It can be opened again.
- **Write on it** for whoever reads it, or **Ask its agents**: the agents of its project get your question, and one replies on the feedback.
- **Labels** are a word or two to find it by. What you put on it stays when its agent changes the labels. **By thing** puts feedback about the same thing together, however its name was written.
- **Copy as Markdown** copies the whole feedback as a `.md` file to hand to whoever can change the thing, without its project, its labels and what you wrote. **Copy the body** copies the body alone.
- **Remove** takes one away for good.

The number beside **Feedback** in the navigation is what is new to you: handed in, or written on by an agent, since you looked. It is never amber, and it is not counted among what needs you. On a phone, **Docs** is behind the button with the three dots, so that Feedback has its place in the row.

## Search

**Cmd+K** finds things by their name. **Search** finds them by what stands in them, in every project at once: the background of a question and what you answered, the details of a todo and what was said about it, plans with their documents, modules and notes, your own notes to agents, the activity, security findings with your notes on them, and the house rules.

- Get there from Cmd+K ("Search everything for ..." under what you type), or with `/` on Home.
- A hit says who wrote it and when, and what became of it. For a question that is the answer, which is how you find out who ordered something.
- Of what was found you choose a kind and a project: the page offers the projects that have hits, each with how many.
- "Also read the audit log" adds the requests and hook calls of the last 7 days. It takes a moment.
- Only you have it: an agent stays in its own project.

### The search language

What you type is read as a small language. The page says under the field how it read a search, so a slip shows.

| You write | It means |
|---|---|
| `nginx reload` | has both words, in any case, also inside a longer word |
| `"worker processes"` | has these words together |
| `-staging` | leaves out what has the word |
| `nginx OR apache` | has either |
| `in:0x955` `in:billing` | only in this project: its handle, or a piece of its name |
| `kind:question,todo` | only these kinds: question, todo, plan, item, words, activity, finding, feedback, project, rule, audit |
| `by:me` `by:agent` | who wrote the part that has the words |
| `where:answer` | the part that has them: title, answer, background, details, note, document and more |
| `is:open` | how it stands: open, closed or answered |
| `after:2026-12-01` `after:7d` | when that part was written, in UTC; also `before:` and `on:`, with `today`, `yesterday`, `12h` or `2w` |
| `also:audit` | reads the audit log too |
| `sort:oldest` | the oldest first |

- **A minus turns a qualifier around:** `-kind:activity` leaves the activity out.
- **Qualifiers alone are a search:** `by:me where:answer after:7d` lists what you answered in the last week.
- **A word with a colon that is no qualifier is a word:** `localhost:7717`. In double quotes everything is a word.
- **In Cmd+K** a question mark in front, or any qualifier, searches the words instead of the names: `?worker_rlimit_nofile`, `nginx in:billing`. The hits are listed there; Enter opens one.

## When a machine's AIPM is behind

An agent works with the AIPM installed on its machine. Where a newer version would give its agents something, tools and rules are missing there. The agent is told so at the start of a session and then at most once a day, and is to tell you, with what you run to update. On the project's **Sessions** tab the session says it too. Updating is your job: an agent is told never to do it by itself and not to offer it, because it changes the setup of every project on that machine.

The second view of the **Heatmap** page, **Versions**, says which AIPM the agents on each machine ran on each of the last 28 days. Those that are behind come first, with what to run there.

- **Behind means that a newer published version gives agents something:** another tool, other words in a tool, a hook that does more, a newer skill. A version that changed only the board calls nobody behind; the page says since which version nothing changed for agents.
- **A board on the way to its next version** does not call a machine behind that has the newest published one.

## Finished plans

Open the **Plan** menu above the roadmap: every plan is under one heading, In progress, Completed, Abandoned or Archived. A completed plan has a green check and says when it was completed and how much of it is done ("completed 3d ago · 2/2 modules").

An archived plan keeps everything in it and is still in the menu under Archived, but no page opens it by itself and the agents no longer work on it. Only a finished plan (done or abandoned) can be archived.

**The agents decide.** Fourteen days after a plan was finished, its agent is asked whether it is still relevant. If not, the agent archives it; if it is, the agent keeps it and is asked again 14 days later. Beside the menu you see who archived the plan shown and when, and you can **Archive** or **Restore** it yourself. A plan you restore counts as kept: the agents are asked about it again 14 days later.

## When AIPM is updated

A tab that was open before goes on with the old page. A note in the corner says so and offers **Reload**; **Later** puts it away for an hour. The page never reloads by itself.

## Catching up and rounds

**Catch-up** is the card on top of the home screen. It lists, per project that changed, what was finished, how long the agent worked and waited on you, and what it asked. "I'm caught up" moves the marker; it is kept on the server, so your phone and desktop agree.

**New since you looked.** A line of the catch-up opens the project's roadmap with only what agents changed and what became of each. N goes from one to the next and ends in "I'm caught up", for this project alone; the others keep their news. In the roadmap it is the filter New.

**Rounds** (press R on home) walks you through everything that needs you, one thing at a time, in this order: questions that block an agent, other questions, work that waits on you without a question, todos on which an agent answered you, agents waiting in a terminal, agents that stopped with an unfinished plan, work marked for review.

| Key | Does |
|---|---|
| 1 to 9 | Choose that option |
| Enter | Take the agent's recommendation; accept work in review |
| N | Send work in review back and say what is missing; add a note, write the answer, reply about work that waits on you or to an agent that answered on a todo, or tell a stopped agent what to do |
| C | Close the question: you answered it in the chat |
| X | Close the question: it needs no answer any more |
| S | Snooze the question for an hour |
| Arrows | Skip, go back |
| Z | Take the last answer back before it is sent |
| Esc | Leave |

**Your todos** (press T on home) goes through every open todo for you, in all projects, the same way; "Go through them" on a project's Todos tab does it for that project. What several projects ask for is one card, and your answer goes to each project that is ticked. A todo an agent answered takes the same keys in the rounds.

| Key | Does |
|---|---|
| 1 | Go ahead: closes the todo and tells its agent so |
| 2 | Don't: closes the todo and tells its agent so |
| D | Done |
| S | Later: out of the rounds for a week, still open in the list |
| X | Not needed any more |
| N | Reply; it stays open and waits for the agent's answer |

An answer waits four seconds before it is sent, so a slip of the finger is not an instruction.

**Standing answers.** In the project menu (⋯) you can let routine questions answer themselves: a question that does not block work and has one recommended option gets that option if you have not answered it in time (at once, or after 10 minutes up to 4 hours). Questions that block work, snoozed ones and those without a recommendation always wait for you. The question shows when the rule will take it, and every such answer is marked as automatic: on the question, in the catch-up, in the audit log and in what the agent is told.

## Up next

A short list per project, on its Sessions tab: instructions you line up for the agent. The moment the agent finishes its turn it gets the first one and continues; then the next. If the agent is idle when you add one and AIPM can wake it (it is parked, or it is a Codex session on this machine), it gets it at once.

The list is held back while a blocking question is open, while an earlier message is still on its way, while you paused it, while another session is in the middle of a turn, and while no agent session is open or none can be woken. The list says which.

## Send-off

Before you leave, **Send-off** (Heading out? or L on home) shows one row per project, problems first: whether its agent is stuck on your answer, waiting in its terminal, paused, without a session, about to stop, idle, keeps working, or done. Each row has one fix: answer the question in place, resume, wake (after asking), or tick it.

One instruction then goes to every ticked project, as an ordinary Up next entry with the same holds and records. The button says how many get it and how many get it at once; afterwards one line per project says what happened. Your earlier instructions are offered as chips; a tap only fills the box. Tick "Start the catch-up from now" and the catch-up covers exactly the time you were away.

Nothing is scheduled, nothing repeats, and nothing is woken without its own click. If one project cannot take the instruction, none gets it.

## Todos

Each project has a todo list in its Todos tab. The main copy is the file `TODO.md` in the project, which the agents keep and commit, so the list outlives AIPM. The board mirrors it.

- Every todo is **for someone**: you, the agents, the system, or any other name.
- A todo can **recur**. Ticking it off lets it rest; it is due again by itself.
- A row says when the todo was **added**, how long it has been **waiting**, when it is **due** (if it is) and when it was **done**. Point at a date for the exact time.
- A todo can carry **metadata**: keys and values such as a file, a link or a priority.
- What you add, tick off or reword here reaches the file when an agent syncs it (`aipm todo sync`). Nothing you change here is undone by the file.
- Agents keep the file, so they tick off your todos too once they are done. The row says who ticked it off ("done by Claude …"). What you ticked off, only you open again, and a todo you wrote yourself keeps your words: an agent cannot reword or remove it.
- An agent's todo for you says **why**: why it is yours to do, and what waits on it. It stands under the title, and how to do it is behind Details. A todo without a why is not taken from an agent; older ones say quietly that their agent is asked to add it.
- **Ask for a revision** sends an agent's todo back when it does not tell you enough, with your words or without. It waits on the agent meanwhile and comes back reworded under the same code, with what it said before.
- A todo has more answers than its tick. **Reply** asks back or says more, and the todo stays open ("Send and tick off" does both). **Not needed** closes it for good, a recurring one too, with why if you like. Your words go to the agents as your words, and they answer on the todo: the exchange shows under it as speech bubbles, and the card says when the agent answered. Such a todo is also under "Needs you" on Home and in the rounds until you react to it. In `TODO.md` such a todo is crossed out as `(T5, not needed)`.

## Themes and stacks

A **theme** is a set of colours; there are seven. One is global, and a project may have its own so you recognise it at a glance. **Mode** is light or dark and belongs to your browser.

Amber is the same in every theme: it means that something needs you, and nothing else.

A project carries one to three **stack** tags (for example `go`, `react`), set by its agent: only what it is mainly built with.

## Who may do what

| Action | Who |
|---|---|
| Read projects, plans, decisions, todos | Agents and you |
| Report progress, ask a decision, record what you answered in the chat, add a todo | Agents (and you, for todos) |
| Rename a project | You (the pencil beside its name) and agents; the activity and the catch-up say who did it. Only people read the name: everything finds the project by its id or handle |
| Write, change and bring back house rules, say where a project keeps them | Only you; agents read them |
| Answer or dismiss a question, send a note, line up instructions (also in a send-off), snooze, wake, archive or delete a project, change themes, set a standing answer | Only you |
| Tick off a todo that is for you | You and agents; what you ticked off, only you open again |
| Reply about a todo, close one as not needed | You and agents; your words go to the agents, theirs are shown to you |
| Archive or restore a finished plan | You and agents; agents decide 14 days after a plan was finished whether it is still relevant |
| Let a machine or a browser in, take its access back | Only you |
| Connect a vault, or disconnect it | Only you |
| Ask the vault for access, and end it | Agents for their own project; you can end any |
| Grant access | Only you, at the vault, and the co-admins you let in there, within their limits |
| Hand in feedback, change, withdraw and reply on it | Agents, for their own project |
| Read all feedback, say how one stands, label it, ask its agents, remove it | Only you |

On your own machine the web UI is "you". When the server is reachable from other machines it lets nobody in without your word.

- **A machine** runs `aipm connect` with the address of this server. It shows a code and waits. The same code appears here, with the machine's name and address. If the codes match, press Approve: that machine gets a token of its own, which you can revoke at any time under Agent tokens. It can read and report work, and never answer for you.
- **A browser** asks on its sign-in page in the same way. Once approved it is you, with everything you can do, so approve only a browser you opened yourself.
- **The first browser** has nobody to ask: `aipm login` on the server prints a link that signs it in, once.

A request lasts ten minutes and gives nothing until you approve it. Refuse what you did not start.

## What stays off the board

Every agent is told by default to keep personal data (names of people, contact details, health, money) and credentials (passwords, tokens, keys) out of what it sends, and to say where a secret is kept instead. This is an instruction, not a filter: AIPM does not search plans and todos for them, so correct what you see. Put a secret an agent needs into a file, not into an answer.

What you type in a terminal, what the agent replies there and what its commands print are never sent to AIPM.

## The record

Every request, every hook call, every event and everything you answer is written to an audit log (one file per day, kept seven days). The Activity tab of a project shows what agents reported, live.
