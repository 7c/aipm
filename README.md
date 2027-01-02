# AIPM

Project management between AI agent sessions and one human.

When you run several projects with agents (Claude Code, Codex, Antigravity), each agent writes a multi-stage plan and then talks about it in its own shorthand: "P8-9 of M20 is done, M21 needs a decision". With a few plans alive at once you lose the thread. AIPM is a small local server with a live web UI that fixes that:

- **Agents report.** They register the project, upload their plan, and keep each module and phase current.
- **You follow.** One screen shows every project: what is in progress (by title, never by bare code), what is done, how long it took, and what is waiting on you.
- **You answer in one place.** Agents raise decisions; you answer in the UI; the answer is pushed back into the agent's session, and you see when it was delivered and acknowledged.

Everything is one self-contained binary: server, web UI, command line, MCP server and the agent integration files. It runs on your own machine, macOS or Linux:

```bash
go install github.com/7c/aipm/cmd/aipm@latest
aipm serve                     # then open http://127.0.0.1:7717
aipm install claude            # in another terminal: Claude Code reports to it from now on (or: codex, antigravity)
```

More in [Quick start](#quick-start). Agents on several machines, or AIPM on your phone? See [Secure access from other machines](#secure-access-from-other-machines).

![Home: open questions from the agents on top, every project below](assets/screenshots/home.png)

## A look at it

The pictures show a demo with four made-up projects. They are taken from the real binary in a real browser by `make screenshots`.

**Home.** What needs you comes first: questions from all agents, answered right there. Under it, what changed in each project since you last looked, and one row per project that says what is being worked on, how far the plan is, and whether it waits on you. The projects also stand at the side of every page, those that need you on top. **Group** parts them, there and on Home, into those in progress, where an agent uses AIPM now, and those that are silent, where agents are probably offline. Amber means "you are needed" and nothing else.

**Rounds.** One run through everything that needs you, one thing at a time: press a number to choose an option, Enter to take the agent's recommendation, N to add a note, C when you answered in the chat already, S to snooze for an hour. It ends with a summary that says whether each answer has reached its agent. Start it with R on the home screen.

![Rounds: one question at a time, one key per answer](assets/screenshots/rounds.png)

**Send-off.** Before you leave, one screen says for every project whether its agent will keep working: stuck on your answer, waiting in its terminal, nobody home, or about to stop for lack of work. Fix each in its row, tick the ones that only need something to do, and line one instruction up in all of them. Open it with "Heading out?" or L on the home screen.

![Send-off: what each agent does once you leave, with two ticked for one instruction](assets/screenshots/sendoff.png)

**Roadmap.** The agent's plan as modules and phases, always by title with the agent's short code beside it. You see what is in progress now, how long each part took, and questions shown on the item they hold up. A small button on each row copies a reference to it, to name it in the chat: "Retry logic (P8) of Billing webhooks (M20), AIPM 0x995/PL1/M20/P8". The agent's `resolve` tool finds the item by the address at the end, also in a plan that is not the current one.

![Roadmap of one project with a question on the phase it blocks](assets/screenshots/roadmap.png)

Filter the roadmap by status, for example everything that is not done yet:

![Roadmap filtered to what is not done](assets/screenshots/roadmap-filter.png)

**Board.** The same modules as cards, per project or across all projects.

| One project | All projects |
|---|---|
| ![Board of one project](assets/screenshots/board.png) | ![Board across all projects](assets/screenshots/board-all.png) |

**Decisions.** Every question with the agent's options and recommendation. After you answer, the trail shows when the answer was delivered into the agent's session, when the agent acknowledged it and, in one line of its own, what it did with it. You said it in the chat with the agent instead? **Dismiss** closes the question, or all of the project's at once; see [Questions you answered in the chat](#questions-you-answered-in-the-chat).

![Decisions: one waiting, one answered with its delivery trail](assets/screenshots/decisions.png)

**Todos.** The project's todo list, grouped by who each todo is for: you, the agents, the system, anyone else. Recurring todos rest after they are done and come back by themselves; each todo can carry metadata such as a file or a priority. The main copy is the project's `TODO.md`, which the agents keep; the board and the file follow each other.

![Todos of a project, grouped by owner, with recurring ones resting](assets/screenshots/todos.png)

**Sessions, Up next and messages.** Which agent sessions belong to the project, what you lined up for the agent to do next, what you told it, and exactly what it received.

![Sessions of a project and the messages sent to the agent](assets/screenshots/sessions.png)

**House rules.** What you want of every agent, said once: for all projects, for some, or for one kind of agent. Each save is a version; running sessions hear only what changed, and you can bring an earlier version back. See [House rules](#house-rules).

![House rules: five rules with whom each is for, and the projects that are behind](assets/screenshots/rules.png)

**Search.** Cmd+K finds by name; [Search](#search-every-word-on-the-board) finds every word in every project: the background of a question, the details of a todo, a note, your own words. It says who wrote it and what was answered.

**Quick actions.** Press Cmd+K (Ctrl+K) to switch projects, answer a question, tell the agent something, change the theme, or look up agent shorthand such as "M3 P2". Press **Tab** on a project, module or phase you found (on a phone, the › at the end of its row) to act on it without going there: tell its agent about exactly that item, line something up for when the agent finishes, copy a reference for the chat (for a project: the prompt, or wake an ended session), or open it. A reference pasted from the chat finds its item too. When you write, your own earlier instructions are offered, the ones you gave that project first; Enter puts one in the field and sends nothing yet.

| Things to do here | Search | Tab on what you found |
|---|---|---|
| ![Quick actions for the open project](assets/screenshots/quick-actions.png) | ![Searching for "webhook"](assets/screenshots/quick-actions-search.png) | ![What can be done to a phase found by its shorthand](assets/screenshots/quick-actions-act.png) |

**Activity and plan document.** A live feed of what the agent reported, and the plan text it uploaded, with versions.

| Activity | Plan document |
|---|---|
| ![Activity feed](assets/screenshots/activity.png) | ![Plan document](assets/screenshots/plan-document.png) |

**Docs.** Inside the app: how AIPM works, in plain words, and the API reference built from the contract, with every endpoint, its parameters, body and answers.

| Concepts | API reference |
|---|---|
| ![Docs: concepts](assets/screenshots/docs-concepts.png) | ![Docs: API reference with one endpoint opened](assets/screenshots/docs-api.png) |

**From other machines.** Started on an address other machines can reach, the server lets nobody in without your word. `aipm connect` on another machine shows a code; the same code appears in your open AIPM with a button to approve it. A new browser is let in the same way. How to set it up: [Secure access from other machines](#secure-access-from-other-machines).

| A machine asks | Sign in | Who has access |
|---|---|---|
| ![A request from a machine, with its code](assets/screenshots/pairing.png) | ![Sign-in page](assets/screenshots/sign-in.png) | ![Agent tokens and signed-in browsers](assets/screenshots/tokens.png) |

**Themes and dark mode.** Seven colour themes, one for the whole app and one per project if you like, each in light and dark. Amber is the same in all of them: it means that something needs you, and nothing else.

| Home, dark | Roadmap, dark |
|---|---|
| ![Home in dark mode with the grape theme](assets/screenshots/home-dark.png) | ![Roadmap in dark mode](assets/screenshots/roadmap-dark.png) |

**On a phone.** Every screen works at phone width.

<p>
  <img src="assets/screenshots/phone-home.png" alt="Home on a phone" width="13%">
  <img src="assets/screenshots/phone-rounds.png" alt="Rounds on a phone" width="13%">
  <img src="assets/screenshots/phone-todos.png" alt="Todos on a phone" width="13%">
  <img src="assets/screenshots/phone-roadmap.png" alt="Roadmap on a phone" width="13%">
  <img src="assets/screenshots/phone-decisions.png" alt="Decisions on a phone" width="13%">
  <img src="assets/screenshots/phone-board.png" alt="Board on a phone" width="13%">
  <img src="assets/screenshots/phone-sendoff.png" alt="Send-off on a phone" width="13%">
</p>

## Quick start

You need [Go](https://go.dev/dl/), on macOS, Linux or [Windows](#on-windows). AIPM is built with Go 1.26.12 or newer; an older Go, from 1.21 on, fetches that one by itself. The web UI is already inside, so nothing else has to be installed.

```bash
go install github.com/7c/aipm/cmd/aipm@latest

aipm serve
```

The server runs until you stop it. Open http://127.0.0.1:7717 in your browser.

If your shell does not find `aipm`, add Go's directory for programs to your `PATH`: `export PATH="$PATH:$(go env GOPATH)/bin"`.

Connect Claude Code (hooks, MCP tools and a skill, packaged as a plugin), Codex or Antigravity:

```bash
aipm install claude            # for every new Claude Code session
aipm install codex             # same for Codex; trust the hooks once when Codex offers them at start (or /hooks, then t)
aipm install antigravity       # same for Google's Antigravity, its IDE and its agy command
aipm install available         # all of them at once: every agent that is on this machine
aipm install claude --print    # only write the files and show the commands
claude --plugin-dir ~/.aipm/integrations/claude/aipm    # or try it in one session
```

From version 0.2.0 on, Claude Code and Codex are also found when they are only an extension in VS Code or Cursor and there is no `claude` or `codex` command.

For Antigravity (from version 0.8.0 on) the plugin goes into its folder of plugins, `~/.gemini/config/plugins/aipm`, where the IDE and `agy` find it by themselves; `agy plugin disable aipm` switches it off. Antigravity holds the agent while a hook runs, so nothing waits in the background there: your answer reaches a conversation at its next step, when it would stop, or with your next message to it. An ended conversation of `agy` can be woken from the board; one of the app cannot: open it in Antigravity and write in it.

From then on every new agent session keeps AIPM current on its own while it works in a project directory. You can also drive it by hand. Write a plan (`aipm plan` alone shows the format):

```json
{
  "title": "Stripe migration",
  "goal": "Move billing to the new Stripe API without downtime.",
  "items": [
    {"ref": "M1", "title": "Schema changes", "status": "done"},
    {"ref": "M2", "title": "Billing webhooks",
     "children": [{"ref": "P1", "title": "Retry logic"}, {"ref": "P2", "title": "Old v1 events"}]}
  ]
}
```

Save it as `plan.json` in the project, and:

```bash
cd ~/code/shop
aipm project --name "Shop"
aipm plan -f plan.json
aipm item M2/P1 in_progress -m "started on the retry logic"
aipm ask "Keep v1 webhooks?" --item M2 --option keep="Keep v1" --option drop="Drop v1" --recommend drop
aipm wait                          # returns when you answer in the UI
aipm status
```

Take it out again (running sessions keep it until they restart; anything already gone is skipped, so it is safe to run twice):

```bash
aipm uninstall claude
aipm uninstall codex           # your own Codex hooks and config stay
aipm uninstall antigravity     # removes the plugin's folder; your other plugins stay
```

Optionally, keep the server running across logins as a background service (a launch agent on macOS, a systemd user unit on Linux). Nothing installs this unless you ask for it:

```bash
aipm service install
aipm service status
aipm service uninstall
```

The audit logs of the service go to `logs/` in the directory you installed it from (change with `--logs`). The service takes the same `--addr`, `--tls-cert`, `--tls-key`, `--auth`, `--plain-http` and `--public-url` as `aipm serve`, and refuses what the server would refuse. On Linux this has not been tried on a real machine yet; a user's services end with the last login of that user; `loginctl enable-linger` keeps them running.

**Update** with the same `go install … @latest`. Then restart the server (the background service with `systemctl --user restart aipm` on Linux, or `launchctl kickstart -k gui/$(id -u)/dev.aipm.server` on macOS) and run `aipm install available` again, which renews the instructions of every agent on the machine (or `aipm install claude`, `aipm install codex` or `aipm install antigravity` for one). [CHANGELOG.md](CHANGELOG.md) says what changed. Your data stays where it is, in `~/.aipm`.

**Another version**, also to go back to an earlier one: every version has [a tag of its own](https://github.com/7c/aipm/tags) and is installed by it, for example 0.1.0:

```bash
go install github.com/7c/aipm/cmd/aipm@v0.1.0
```

Then go on as after an update: restart the server, and run `aipm install available` again (or `aipm install claude`, `aipm install codex` or `aipm install antigravity` for one agent). Before you go back, stop the server and copy `~/.aipm`: a newer version may have stored what an older one does not know. Each version was tried with data from the next one and works: 0.7.0 with data from 0.8.0 (it shows a todo closed as not needed like any finished one, but its `aipm todo sync` stops at the words "not needed" in a `TODO.md`: take them out of the brackets first), 0.6.0 with data from 0.7.0 (it shows archived plans like any other, and a plan it opens again is no longer archived when you come back), 0.5.0 with data from 0.6.0, 0.4.0 with data from 0.5.0, 0.3.0 with data from 0.4.0, 0.2.0 with data from 0.3.0, and 0.1.0 with data from 0.2.0. `@latest` is the newest version, and `@main` what is being worked on since then.

**Which version is where?** `aipm version` shows this command, the server it reports to, Claude Code, Codex and Antigravity on this machine, and what each of them got from AIPM. When something is out of step it says what to do:

```
aipm 0.2.0
  /home/you/go/bin/aipm

SERVER
  0.1.0, older than this command
  https://aipm.example.com

AGENTS ON THIS MACHINE
  Claude Code  2.1.323
               /home/you/.local/bin/claude
               AIPM plugin 0.1.0, older than this command

WHAT TO DO
  The server runs the older 0.1.0. Update aipm on its machine too, and restart it there.
  What Claude Code has of AIPM was written by another version. Renew it with: aipm install claude
```

`aipm install`, `aipm connect` and `aipm service status` say the versions they deal with too. A version such as `0.1.1-0.20260102030405-0123456789ab` or `0.2.0-dev+1a2b3c4` is a build between two versions; `aipm version` puts it in words. For scripts there is `aipm version --json`, and `aipm --version`, which prints one line and asks nobody.

**Build it yourself** from a copy of this repository (this needs Node 22.12 or newer too, for the web UI):

```bash
make build          # builds bin/aipm with the web UI inside
make start          # runs it in the background on http://127.0.0.1:7717
make open           # opens the UI
```

`aipm help` lists all commands; in a copy of the repository, `make` lists all quick actions.

## Secure access from other machines

On its own machine AIPM asks nobody to sign in: `aipm serve` answers only there, on `127.0.0.1`. Most people want more: agents on a laptop, a build server and a rented machine that all report to one AIPM, and a phone to answer them from. For that the server runs in **remote mode**: every caller has to show who it is, and what they say to each other is encrypted on the way.

There are no user names and no passwords, only two kinds of access:

| | You | Agents |
|---|---|---|
| Who | Every browser you sign in | Every machine your agents work on |
| How they get in | A link from the server, or the approval of a browser that is signed in already | `aipm connect` on that machine shows a code, you approve it in your browser |
| What they hold | A session cookie, for 30 days | A token of their own, until you revoke it |
| What they may do | Everything | Read all projects and report work. Never answer for you, change settings or let anybody in |

In this chapter: [in five minutes](#in-five-minutes) · [five ways to reach the server](#five-ways-to-reach-the-server) · [your browsers](#sign-your-browsers-in) · [your machines](#connect-your-machines) · [scripts, CI and containers](#scripts-ci-and-containers) · [API and MCP](#the-api-and-mcp-with-a-token) · [take access back](#see-who-has-access-and-take-it-back) · [all settings](#all-settings) · [what protects it](#what-protects-it) · [when it does not work](#when-it-does-not-work)

### In five minutes

You need a server the other machines can reach, with `aipm` on it and nothing else, and a certificate for its name. (No certificate? [Other ways](#five-ways-to-reach-the-server) need none.)

**1. On the server**, start AIPM with the certificate and the address people will use:

```bash
aipm serve --addr 0.0.0.0:7717 --tls-cert fullchain.pem --tls-key privkey.pem \
  --public-url https://aipm.example.com:7717
```

**2. Sign your browser in.** In a second terminal on the server:

```bash
aipm login
```

```
SIGN A BROWSER IN
  Open this link in the browser you want to use AIPM in:

  https://aipm.example.com:7717/#login=aipm_ask_…

  It works once, until 11:34 (10 minutes). Whoever opens it acts as you, so keep it to yourself.
```

**3. On every machine your agents work on**, [install aipm](#quick-start) and connect it:

```bash
aipm connect aipm.example.com:7717
```

```
ASKING TO BE LET IN
  server   https://aipm.example.com:7717
  as       laptop

APPROVE IT IN AIPM
  Open https://aipm.example.com:7717 in a browser that is signed in. A card there shows this code:

      WDJB-MJHT

  Approve only the card that shows this code.
```

**4. Compare the two codes and press Approve** in the browser:

![A request from a machine, with its code](assets/screenshots/pairing.png)

The machine receives its token, saves it, and offers to set up Claude Code, Codex and Antigravity. From then on every agent session there reports to your server:

```
✔ Connected to https://aipm.example.com:7717 as agent token laptop
Saved in /home/dev/.aipm/remote.json. Every aipm command, hook and tool on this machine now reports there.

SET UP YOUR AGENTS
  Set up Claude Code to report here? [Y/n]
```

### Five ways to reach the server

Pick the first one that fits. The rest of the chapter is the same for all of them.

| You have | Use |
|---|---|
| Tailscale, WireGuard or another VPN between your machines | [A VPN](#a-vpn): no certificate needed |
| A domain, and nginx, Caddy or the like on the server | [A reverse proxy](#a-reverse-proxy): the proxy does the encryption |
| A domain and its certificate, no web server | [TLS in AIPM itself](#tls-in-aipm-itself) |
| A network at home or in the office, no domain | [A certificate of your own](#a-certificate-of-your-own) |
| Only SSH to the server | [An SSH tunnel](#an-ssh-tunnel): nothing is opened to the network |

To keep the server running in the background, give the same settings to `aipm service install` instead of `aipm serve`.

#### A VPN

The VPN encrypts already, so plain HTTP is enough inside it. AIPM wants to hear that this is on purpose, with `--plain-http`:

```bash
# on the server, with its address in the VPN
aipm serve --addr 100.64.0.7:7717 --plain-http --public-url http://100.64.0.7:7717

# on the other machines: write http://, because without it aipm expects https
aipm connect http://100.64.0.7:7717
```

Use the VPN address and not `0.0.0.0`: the server then does not answer on any other network it is in. Agents on the server's own machine still find it at `127.0.0.1`. Both commands warn that the traffic is in clear text; inside the VPN that is fine. Browsers offer notifications only on `https` addresses, so with this setup the alerts of the web UI stay off.

#### A reverse proxy

AIPM stays on `127.0.0.1` and the proxy on the same machine talks to the world:

```bash
aipm serve --auth --public-url https://aipm.example.com
```

**Never leave out `--auth` behind a proxy.** To AIPM every request from the proxy comes from its own machine, and without remote mode those are let in without a question. (`--public-url` turns remote mode on too; with both, a mistake in one does not open the door.)

nginx:

```nginx
server {
    listen 443 ssl;
    server_name aipm.example.com;
    ssl_certificate     /etc/ssl/aipm/fullchain.pem;
    ssl_certificate_key /etc/ssl/aipm/privkey.pem;

    client_max_body_size 16m;                        # plans are uploaded in one piece
    client_body_buffer_size 16m;                     # and stay in memory, not in a temporary file

    location / {
        proxy_pass http://127.0.0.1:7717;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $http_host;                # AIPM compares it with the page's address
        proxy_set_header X-Forwarded-Proto $scheme;      # so the cookie is sent over https only
        proxy_set_header X-Forwarded-For $remote_addr;   # who asks, shown when you approve

        proxy_buffering off;                         # live events and waiting agents
        proxy_read_timeout 1h;                       # keep a request open for long
        proxy_send_timeout 1h;
    }
}
```

Caddy gets the certificate by itself and sends the right headers without being told:

```
aipm.example.com {
    reverse_proxy 127.0.0.1:7717
}
```

AIPM needs an address of its own, such as `aipm.example.com`; it does not work under a path such as `example.com/aipm`. Keep the proxy on the same machine: AIPM believes what a proxy says about the caller only from there.

#### TLS in AIPM itself

```bash
aipm serve --addr 0.0.0.0:7717 --tls-cert fullchain.pem --tls-key privkey.pem \
  --public-url https://aipm.example.com:7717
```

Give the file with the whole chain (`fullchain.pem` with Let's Encrypt), or other machines may not trust it. The certificate is read once at the start, so restart AIPM after it was renewed. Agents on the server's own machine go on with `http://127.0.0.1:7717`: the same port answers plain HTTP to this machine, and to nobody else.

#### A certificate of your own

For a network without a domain, make a certificate that names the address the other machines use, by name, by number or both:

```bash
# on the server
openssl req -x509 -newkey rsa:2048 -nodes -days 365 -subj /CN=aipm \
  -addext "subjectAltName=DNS:aipm.home.example,IP:192.0.2.7" -keyout key.pem -out cert.pem
aipm serve --addr 0.0.0.0:7717 --tls-cert cert.pem --tls-key key.pem --public-url https://192.0.2.7:7717

# on every other machine, with a copy of cert.pem (never of key.pem)
aipm connect 192.0.2.7:7717 --ca ~/aipm-cert.pem
```

`aipm connect` remembers where the certificate file is, so leave it there. Browsers do not know this certificate: each warns once, until you accept it or add `cert.pem` to the certificates the device trusts.

#### An SSH tunnel

Nothing is opened to the network; whoever can log in to the server with SSH can reach AIPM:

```bash
# on the server
aipm serve --auth

# on the other machine: the first command stays open
ssh -N -L 7717:127.0.0.1:7717 you@server.example.com
aipm connect http://127.0.0.1:7717
```

`http://127.0.0.1:7717` is then your AIPM in the browser of that machine too, and the link from `aipm login` works there as it is. If port 7717 is taken there, use another one on that side, for example `-L 7718:127.0.0.1:7717` and `aipm connect http://127.0.0.1:7718`, and put it into the sign-in link too.

### Sign your browsers in

**The first one** gets in with the link from `aipm login`, run on the server by the user AIPM runs as. If the server uses another port or data directory, the server prints the exact command when it starts, for example `AIPM_URL=http://127.0.0.1:8000 aipm login --data /srv/aipm`. Without `--public-url` the link has `127.0.0.1` in it: for another device, put the address you use there in its place.

**Every other one**, your phone for example, needs nothing but its browser: open the address, press "Ask a browser that is signed in", and approve the code in a browser that is. The new browser is then you, with everything you can do, so AIPM marks the request "Full access" and asks twice.

**Without another browser or a terminal on the server at hand**, the admin token does it, typed on the sign-in page. It is in the file `token` in the server's data directory (`aipm token` says where). Whoever has it is you, so treat it like a password and do not give it to agents.

![Sign-in page](assets/screenshots/sign-in.png)

### Connect your machines

`aipm connect <address>` is needed once per machine and user. The address is the one you open AIPM at; `https` is meant unless you write `http://`.

```bash
aipm connect aipm.example.com                      # shows a code and waits up to ten minutes
aipm connect aipm.example.com --name "build box"   # the name you see in AIPM; the host name otherwise
aipm connect                                       # where is this machine connected, and does it work?
aipm install claude                                # Claude Code on this machine reports there (or: codex, antigravity)
aipm disconnect                                    # forget the server and the token on this machine
```

All commands, hooks and tools of that user then use this connection by themselves. What was in an AIPM on that machine before stays there and is not moved; register its projects on the new server with `aipm project --new` in each directory.

Agents can run `aipm connect` too: they show you the code, and you approve it. Agents on the server's own machine need nothing of this: the server keeps a token for them.

### Scripts, CI and containers

Where nobody can compare a code, make a token by hand, on the server or on the Agent tokens page of the web UI. Its value is shown once:

```bash
aipm token add "nightly build"
```

```bash
# saved on that machine, like after a pairing
aipm connect aipm.example.com --token aipm_…
printf '%s\n' "$AIPM_TOKEN" | aipm connect aipm.example.com     # the same, without the token in the process list

# or nothing saved: two variables are enough for every command
export AIPM_URL=https://aipm.example.com AIPM_TOKEN=aipm_…
aipm item M2/P1 done -m "deployed to staging"
```

`AIPM_URL` and `AIPM_TOKEN` win over a saved connection. `AIPM_CA` names the certificate file for a [certificate of your own](#a-certificate-of-your-own).

In a script that a shell reads from standard input (`curl … | bash`), write `aipm connect <address> </dev/null`: the command looks for a token there and would otherwise take the next line of your script.

### The API and MCP with a token

Every request carries the token in the `Authorization` header:

```bash
export AIPM_URL=https://aipm.example.com AIPM_TOKEN=aipm_…

curl -H "Authorization: Bearer $AIPM_TOKEN" $AIPM_URL/api/v1/me          # who am I?
# {"auth_required":true,"name":"nightly build","role":"agent"}

# every agent stays in its own project: say which one that is, by its handle
curl -H "Authorization: Bearer $AIPM_TOKEN" -H "X-AIPM-Home: 0x78f" $AIPM_URL/api/v1/projects/0x78f
curl -N -H "Authorization: Bearer $AIPM_TOKEN" -H "X-AIPM-Home: 0x78f" $AIPM_URL/api/v1/events/stream   # live events
```

The whole API is described at `/api/docs` on your server.

An agent that cannot have the `aipm` command can use the tools over HTTP:

```bash
claude mcp add --transport http aipm "https://aipm.example.com/mcp?project=0x78f" --header "Authorization: Bearer aipm_…"
codex mcp add aipm --url "https://aipm.example.com/mcp?project=0x78f" --bearer-token-env-var AIPM_TOKEN
```

The address names the project the agent works in, by its handle: the tools then reach [that project and no other](#every-agent-in-its-own-project). For a project that is not registered yet, leave it out, let the agent call `project_open` with the location, and put the handle in.

Prefer `aipm connect` and `aipm install` where you can. Over HTTP alone there are no hooks, so your answer reaches the agent only when it looks for it.

### See who has access, and take it back

The Agent tokens page ("Tokens" at the bottom of the side, or under … on a small screen) lists every machine and every signed-in browser, with the address it came from:

![Agent tokens and signed-in browsers](assets/screenshots/tokens.png)

| What happened | What to do |
|---|---|
| A machine is gone, sold or not trusted any more | Revoke its token on that page, or on the server: `aipm token list`, then `aipm token revoke tok_…` |
| A browser or phone is lost | "Sign out" beside it, on the same page |
| You do not know who has what, or the admin token got out | Delete the file `token` in the server's data directory and restart AIPM. It makes a new admin token, and every browser has to sign in again. Agent tokens stay valid; revoke those you do not know |

All of it works at once, also for connections that are open at that moment.

### All settings

For the server, `aipm serve` and `aipm service install`:

| Flag | Meaning |
|---|---|
| `--addr HOST:PORT` | Where to listen, `127.0.0.1:7717` by default. Any address other machines can reach turns remote mode on (also `AIPM_ADDR`) |
| `--tls-cert FILE --tls-key FILE` | Encrypt with this certificate. Turns remote mode on |
| `--plain-http` | Allow an address other machines can reach without a certificate. Only inside a VPN or behind a proxy that encrypts |
| `--auth` | Remote mode on `127.0.0.1` too: for a reverse proxy or an SSH tunnel |
| `--public-url URL` | The address people use, without a path. Sign-in links are made with it, and browsers can ask to be let in only there. Turns remote mode on (also `AIPM_PUBLIC_URL`) |

For every other machine:

| Variable | Meaning |
|---|---|
| `AIPM_URL` | The server to use, instead of the saved one |
| `AIPM_TOKEN` | The token to use, instead of the saved one |
| `AIPM_CA` | A certificate file to trust, instead of the saved one |
| `AIPM_HOME` | Another directory than `~/.aipm`, for a second connection of the same user |

And the files, all in `~/.aipm` and readable by their owner only:

| File | Where | What it is |
|---|---|---|
| `token` | server | The admin token. Whoever has it is you |
| `agent-token` | server | The token of the agents on the server's own machine |
| `remote.json` | other machines | The server's address, this machine's token and the certificate file |

### What protects it

- **No access without your word.** A request lasts ten minutes, gives its access once, and is forgotten when the server restarts. Knowing the code helps nobody: the access goes only to the machine or browser that asked. One address can ask 20 times in ten minutes, all together 60 times.
- **Approve only a code you see on a screen in front of you.** No agent needs you to let a browser in. If an agent, a message or a web page asks for that, refuse.
- **An agent never becomes you.** Its token cannot answer questions, send notes, line up instructions, delete projects or let others in, whatever it claims to be.
- **Tokens do not travel where they should not.** Without a certificate the server refuses to start on an address others can reach, unless you say `--plain-http`. A saved token is sent only to the server it was saved for, and never along a redirect.
- **Little to steal on the server.** Agent tokens and browser sessions are stored as hashes. The cookie cannot be read by scripts, is never sent along from other websites, and over `https` goes over `https` only.
- **Web pages cannot use your browser against you.** Requests from pages of other origins are refused, and no page can show AIPM in a frame to trick you into pressing Approve.
- **Neither can an agent's text.** A link that an agent wrote works only where it leads out of the board, and a picture is fetched only from there: one to the board's own address is shown as words. And a browser is refused at an agent's inbox, where reading takes what waits.
- **Everything is written down.** The [audit log](#audit-log) has every request, also refused ones, with the address it came from and the name of the token. Tokens, sign-in links and cookies are never in it.

### When it does not work

| You see | What it means |
|---|---|
| `… can be reached from other machines, so tokens must not travel in clear text` | The server wants `--tls-cert` and `--tls-key`, or `--plain-http` if a VPN or a proxy encrypts |
| `… speaks plain HTTP, so what is sent there can be read on the way` | The server has no TLS. In a VPN, write the address with `http://` |
| `this machine does not trust the certificate of …` | A certificate of your own: copy it over and add `--ca cert.pem`. With a bought or Let's Encrypt one: give the server the file with the whole chain |
| `the certificate of … does not name this address` | Connect by a name that is in the certificate, or make one with the right `subjectAltName` |
| `Cannot reach … from this machine` | Wrong address, a firewall, the server listens on `127.0.0.1` only, or the VPN is off |
| `… answers, but it is not an AIPM server` | Another program answers there; look at the port, or at `server_name` in the proxy |
| `this AIPM server asks for credentials` (HTTP 401) | This machine is not connected yet, or its token was revoked: `aipm connect <address>` |
| `requests from other origins are refused` (HTTP 403) | The proxy does not pass the `Host` header on |
| `This answer is not from AIPM but from the proxy in front of AIPM` (HTTP 500), often only for long plans and long todo lists | nginx writes requests over 16 KB to a folder of its own (such as `/var/lib/nginx/body`) and may not do so; its error log says `Permission denied`. That happens after nginx was started or tested as root with another configuration, which gives the folder to another user. Running `nginx -t` as root with the real configuration gives it back; `client_body_buffer_size 16m;` as in the example above does without the folder |
| `The proxy in front of AIPM does not let a request this large through` (HTTP 413) | Raise its limit, in nginx with `client_max_body_size 16m;` |
| `The proxy in front of AIPM got no answer from AIPM` (HTTP 502) | The proxy runs, AIPM behind it does not, or on another port |
| `open AIPM at … to sign in there` | You opened another address than the one in `--public-url` |
| The page says "reconnecting" all the time | The proxy holds answers back or cuts them off: switch its buffering off and its timeouts up |
| `the code has run out …` or `The server no longer knows this request` | Ten minutes are over, or the server was restarted. Run the command again |
| `Claude Code was not found on this machine` | It is neither on the `PATH` nor in `~/.local/bin` nor an extension of VS Code or Cursor. Version 0.1.0 looked only on the `PATH` |

## On Windows

The server, the command and what it installs into agents work on Windows 11 too. Four things are different there:

- **Put `aipm.exe` into a folder without a space in its name**, such as `C:\Tools`, or leave it where `go install` puts it. Agents on Windows start hooks through different shells, and none of them agrees with the others on how to write a space. If your user name has one, AIPM uses the short name that Windows keeps of the folder, and says so when there is none.
- **The background service** (`aipm service`) is for macOS and Linux. On Windows run `aipm serve` yourself, or let the Task Scheduler start it.
- **Paths are shown with slashes**, `C:/Users/ann/shop`. You can write them either way.
- **To set the address of another server for one window**, write `$env:AIPM_URL = "https://aipm.example.com"` in PowerShell. `aipm connect` works as everywhere.

What was tried: the server with its page, projects, plans, todos with a `TODO.md` written on Windows, and the hook command as `cmd`, Git's `bash` and PowerShell run it. Claude Code and Codex were not tried on Windows yet.

## Concepts

| Thing | What it is |
|---|---|
| Project | One piece of work, known by its id and a short handle such as `0x995`. The agent registers it once; the id is kept in `AIPM.conf` at the project root, so the project is still found after the folder moves or is renamed. Where it lives (`user@host:/abs/path`) is where it was registered last. A session anywhere below the root belongs to it. |
| Plan | What an agent intends to do: a title, a goal, the full text as markdown (versioned), and a tree of modules and phases. A project can have several plans; a finished one can be [archived](#finished-plans). |
| Module, phase | The agent keeps its own short ref (`M20`, `P8`) but must give a real title. Statuses: not started (agents report it as `todo`), working, waiting on you, blocked, in review, done, skipped. One that waits on you says what for: a question, or a todo of yours. Time spent working and time spent waiting on you are tracked per item. |
| Decision | A question from an agent with options. It marks the item it is about as waiting on you. With one that is "not blocking" the agent goes on with other work meanwhile. |
| Message | Your answer or a free note to the agent. It has a delivery trail: queued, delivered (and how), acknowledged, with the line in which the agent says what it did with it. |
| Session | One agent session, with its state: working, idle, waiting for you in the terminal, ended, and whether it is parked and will wake on a message. |
| House rule | What you want every agent to do, in your words, told to each session. See [House rules](#house-rules). |

Anything can be addressed and looked up: `0x995/M20/P8`, `0x995/PL1/M20/P8` (in plan PL1), `0x995/D4`, the agent's own phrase "P8-9 of M20", or a reference copied from the roadmap (the search box, or `aipm resolve`).

## When a project moves

Registering a project writes `AIPM.conf` at its root: the project's id, its handle and its name. It holds no secrets; commit it.

```
# AIPM: this directory is the project Shop (0x995).
project = prj_4ffwzgq5pq3sd
handle = 0x995
name = Shop
```

- Commands, tools and hooks find the project through the nearest `AIPM.conf` above them, so a moved or renamed folder, another user name or another machine still lands in the same project. Only `aipm project` (or the `project_open` tool) changes where the project is said to live; it prints "Moved here from …" and the move shows in the activity and the catch-up.
- A project registered before `AIPM.conf` existed and then moved: run `aipm project --project 0x995` in its new place.
- A copy that should be a project of its own: `aipm project --new`.
- Another name: the pencil beside the name on the project's page, `aipm project rename "New name"`, or the `project_rename` tool. Agents may do it too. The name is only for people, everything else goes by the id or the handle; the activity and the catch-up show the old name, the new one and who changed it. The id and the handle stay.
- One directory is one project. A project registered by mistake in the way, with nothing in it, is removed when the real one moves in; one with plans, questions or todos is never removed (the request is refused).
- If `AIPM.conf` names a project the server does not know (another server, or it was deleted), commands say so and offer both ways out; hooks fall back to the old match by location and never stop the agent.

## How answers get back to the agent

Every answer is tried on the first rung that applies to the session, and the UI shows which one delivered it.

| Rung | How | When |
|---|---|---|
| Turn-end gate | The agent's Stop hook hands it the message, so it keeps working | The agent finishes a turn while a message is pending |
| Checkpoint | The message is injected at session start, with the next prompt, or after a batch of tool calls | The agent is working, or you type anything in that session |
| Idle wake | A background waiter armed at the end of each turn wakes the idle session | The session is open and idle |
| Wait | The agent calls `inbox_wait`, or runs `aipm wait` in the background | The agent chose to block on your answer |
| Resume | The session is resumed headlessly, on your click (Wake on the Sessions tab, or from Cmd+K). It gets its messages at start, may use the AIPM tools, and ends on its own | The session has ended |
| Copy | You paste a one-line prompt | Always |

Antigravity has the turn-end gate, the checkpoints (the start of a conversation, each of your messages, each step of a turn), Wait (at most 170 seconds a call, then the agent calls again) and Copy. It has no idle wake, since its hooks hold the agent while they run. Resume works for the conversations of its `agy` command: that one run may use the AIPM tools beside what your own settings of `agy` allow, and what you deny there stays denied. Antigravity does not say when a conversation is closed, so after 15 minutes without a sign AIPM asks `agy` which ones are still open; one that is open in a terminal is never resumed beside it. A conversation of its app is not resumed: open it in Antigravity and write in it.

Verified live with Claude Code 2.1.328: an answer given in the UI reached a parked session in under a second, and the agent acted on it and acknowledged it. An ended session was woken headlessly, did what the waiting note said, acknowledged it and ended again within seconds.

### When an agent forgets the board

Agents forget to report in the middle of long work. With the hooks installed, a session that has put nothing on the board for a while gets one line with the facts:

> [AIPM] No board update from this session for 8 turns. In progress on the board: Billing webhooks (M2). If that moved, call item_update; if you are on something else, just go on.

| The session | Gets the line |
|---|---|
| 8 turns without an update | With your next message |
| 30 minutes of work in one turn without an update | In the middle of that turn |
| 5 turns in a folder that is not a project | With your next message: how to register it, if it is one. Never in a temporary folder |

It is said once, and again only after the session has reported something and gone quiet once more. A plan, a module or phase, a question, a todo or an acknowledged message counts as an update. The line is AIPM's own words with the titles of your plan, and like every hook reply it is in the [audit log](#audit-log).

## Questions you answered in the chat

You are often talking to the agent anyway, and answer its question right there. The question must not go on waiting on the board then, so both sides can close it.

**The agent does it by itself.** Whenever you type something in a session that has open questions, AIPM reminds the agent of them. It records what you said with the `decision_close` tool (or `aipm close D4 --answer "Drop v1"`), and the question leaves your screens without a reload. The board shows it as "answered in the chat", with what the agent noted. If that is not what you said, answer on the card: your answer counts and goes to the agent. A question that nobody needs any more the agent takes back (`aipm close D4 --not-needed`).

**You do it with Dismiss**, next to "Send answer":

| Entry | What the agent is told |
|---|---|
| I answered in the chat | To go by what you said there, and to ask you there if it does not find it |
| Not needed any more | To go on without an answer, and that this is no yes to any of the options |
| I answered all 5 in the chat | The same for every open question of the project, in one go |

What you typed into the note goes along. The work a question held up goes on, and a dismissed question can still be answered from the project's Decisions tab. Only you can dismiss. What an agent records is never passed on to other sessions as your words.

The agents on each machine need the new instructions for this: run `aipm install claude` or `aipm install codex` there again after the update.

## A question that has to change

Some questions cannot be answered as they stand: a fact is missing, or the option you want. Beside **Send answer** every open question has **Ask for a revision**: you write what you want to know first or what should be different, and the question goes back to the agent.

- **It keeps its code.** The agent comes back with the same question in its next version: "Version 2" on the card, with what you asked, what changed, and the version before to read. Nothing is closed and asked again under a new code, so whatever names D46, a module that waits on it, a note or your chat with the agent, still points at the right question.
- **Meanwhile it waits on the agent, not on you:** the card says "revision asked, with the agent" and is not amber, Home and the rounds leave it out, and no standing answer is given to it. You can answer it as it is all the same.
- **An answer is to the version you read.** If the agent revises a question while it is on your screen, your answer is not taken for the new one: the card shows the new version and you answer that.
- **Agents** revise with `aipm ask --revise D46 --changed "what is different"` and what changes of the question, context and options, or the `decision_ask` tool with `revise` and `what_changed`. They may do so unasked when they find their question wrong, and they are told not to withdraw a question and ask a new one "that replaces" it. Over the API: `POST /api/v1/decisions/{decision}/revision` for you, `POST /api/v1/decisions/{decision}/revise` for agents, and `version` in an answer.

**A todo** is sent back with Reply. It keeps its code too when the agent rewords it, so its exchange says that it was reworded and what it said before, and the todo is under "Needs you" until you have looked.

## Pictures with what you write

A screenshot often says it faster. Paste one (Cmd+V or Ctrl+V) into the answer to a question, a request for a revision, a reply on a todo or a note to the agent, drop a file there, or use **Add a picture**, which is the way on a phone. It shows small under the field, with its size, and can be taken out again before you send. A picture alone is enough: it goes with "See the picture."

- **The agent gets it with your words.** Its message says how many pictures came and names them. It looks at each with the `picture` tool, which hands the picture over, or with `aipm picture pic_...`, which saves it as a file that only its user can read. Agents are told to look before they act, and not to copy your pictures anywhere.
- **On the board** they stand with the answer, the reply or the note they were sent with, small, and whole behind a click.
- **What is taken:** PNG, JPEG, WebP and GIF, each up to 8 MB, eight with one message. What a file is, the server reads from its bytes, not from its name; a drawing in SVG is refused, since a browser would run it. A picture is served so that a browser shows it and does nothing else with it.
- **Who reads them:** you, and the agents of the project they were sent in. Nobody else, and no agent of another project.
- **Where they are:** files in `pictures/` in the server's data folder, beside its database. One that was pasted and sent with nothing goes after a day, and those of a project go with it. The audit log has that a picture came, never the picture.

Over the API: `POST /api/v1/projects/{project}/pictures` with the picture as the body keeps one for you, its id goes into `pictures` of an answer, a request for a revision, a todo's reply or a note, and `GET /api/v1/pictures/{id}` reads it.

## Where agents ask you what

Agents need three kinds of things of you, and each has one place. Every agent is told so by default, with the tools, in the skill and at the start of a session:

| An agent needs | It uses | So you find it |
|---|---|---|
| A choice or an answer: which way, yes or no, an approval | A decision, with options and the one it recommends | Under Decisions, on Home and in the rounds, answered with one key |
| Something only you can do: sign in, pay, press a button, send a file, look at something | A todo for you | In the project's Todos and in "Your todos" on Home |
| To say where the work stands | The note of a module or phase. When it waits on you, the note names that decision or todo and asks nothing itself | On the roadmap |

A reply on a todo is for what was said about that todo, not for a new question. An agent that adds a todo for you that reads like a question ("Decide: ...", "Approve ...", anything that ends in a question mark) is told at once to ask it as a decision and to take the todo back. Nothing is refused for it, and it is said once, when the todo is new.

## A format for what agents write

You follow many projects on one board, so what agents write for you has to be short enough to read. A todo or a question of an agent that is not in the format is refused by the server, and the agent is told every point at once:

| | A todo | A question |
|---|---|---|
| The line you read first | Title: what is to be done, in words, at most 140 characters | One question, at most 200 characters |
| Codes such as M4, T12 or D9 in it | At most three | At most three |
| Below it, as markdown | Details: at most 1,200 characters | Background: at most 2,000 characters |
| One paragraph or list item | At most 500 characters | At most 500 characters |
| Options | | At most six: a label of at most 60 characters, a description of at most 200 |

What is longer belongs in a file of the project, and the todo or question names that file. An agent's reply on a todo is held to the same as details.

- **`aipm todo sync`** refuses the whole list until every new or changed line fits, and names each line that does not. Lines that are ticked off are left alone.
- **What you write is never refused.** The format is for agents.
- **What stood on the board before** stays as it is. An open todo or question of an agent that does not fit says so quietly on the board ("Not in the format for todos yet. Its agent is asked to shorten it."), and the agents of its project are told at the start of every session and in `aipm status` which ones are left to them.
- Agents know the format beforehand: it is in the tools, in the skill and at the start of a session.

### A todo for you says why

A title with a line under it does not tell you, weeks later, why this was yours to do or what stood still for it. So an agent's todo for you is refused unless it says why:

- **A "Why"**, in 40 to 500 characters: why it is yours to do and not the agent's, and what waits on it or goes wrong without it. It is a paragraph of the details that begins with `Why:` and ends at an empty line, or where a list begins; the `why` of the `todo_add` tool and `--why` of `aipm todo add` write it, and in `TODO.md` it is an indented line under the todo.
- **Then how:** the steps and where. The details of a todo for you may have 2,000 characters for that, as the background of a question.
- **On the board** the why stands under the title, read without a click, and how to do it is behind Details.
- **Agents are led to it where they write:** the tool asks for the why by name, the refusal says what to write, and every session is told the rule at its start. The answer to a todo without a why is the prompt for the next try.
- **Todos from before** stay as they are and say so quietly ("Does not say why yet. Its agent is asked to add that."). Their agents are told at the start of every session, in `aipm status` and at every `aipm todo sync`, until they say why.
- **A line that you typed into `TODO.md` yourself** under "For the human" is held to it as well, because the file does not say who wrote a line. Add it on the board instead, where what you write is never refused.

### Ask for a revision of a todo

When a todo of an agent does not tell you enough to act on it, send it back instead of guessing: **Ask for a revision** on the todo, in the rounds with **V**.

- **With your words, or without:** say what is missing ("Which registrar?"), or send it as it is: the agent is then asked to say why it is yours, what waits on it and how to do it.
- **It waits on the agent meanwhile,** says so ("revision asked, waiting for the agent") and is left out of your rounds.
- **It comes back under the same code,** reworded, with "What it said before" to open, and the card says "Claude reworded it".
- **An agent that finds it right as it is** says why on the todo, and you read that as its answer.
- Not for a todo that you wrote yourself: those are your words, and nobody else rewords them.

## Search: every word on the board

Cmd+K finds things by their name. To find them by what stands in them, there is **Search**: one field for every project. It answers questions such as "who ordered the change of this setting": type the setting's name, and the question in whose background it stands is there, with what you answered and when.

![Search for "refund": hits from a security finding, the activity and a todo, each with the place the word stands in](assets/screenshots/search.png)

- **Where:** Cmd+K offers "Search everything for ..." under whatever you type, and Enter takes it when no name matches. On Home, the key `/`. The address is `/search?q=...`, so a search can be kept.
- **What it reads:** the question, background, options and answer of every question, what you asked to revise and earlier versions; the title, details, metadata and exchange of every todo; plans with their goal and document; modules and phases with their summary and note; your own notes to agents; the activity; security findings with your notes on them; the names and places of projects; the house rules.
- **One hit for one thing:** a question with its background, answer and earlier versions is one hit, and so is a todo with its exchange, and a plan with its document. The hit shows the part that has your first word.
- **What a hit says:** what it is, in which project, its title with its code, the part that has the words with the words marked, who wrote it and when, and what became of it: for a question whether and how it was answered, for a todo whether it is done and by whom. A click goes to the thing.
- **Choosing from what was found:** a kind, and a project. The page offers the projects that have hits, each with how many; the kinds are counted in the chosen project. The newest 60 are shown.
- **The audit log, on request:** "Also read the audit log" adds every request and hook call of the last 7 days that has the words, with who made it. That log is some hundred megabytes, so it is read from its newest line back, stops after five seconds or a hundred hits, and says when it did. The searches themselves are not in it.
- **Only you have it.** It reads every project, and an agent stays in its own: no tool and no command offers it, and the API refuses an agent, also one that may work across projects.

### The search language

What you type is read as a small language, by the server, so the page and Cmd+K mean the same by it. Under the field the page says how it read a search ("Read as: in Shop (0x955) · only questions · written by you"), so a slip shows.

| You write | It means |
|---|---|
| `nginx reload` | has both words, in any case and any alphabet, also inside a longer word |
| `"worker processes"` | has these words together |
| `-staging` | leaves out what has the word anywhere in it |
| `nginx OR apache` | has either |
| `in:0x955` `in:billing` | only in this project: its handle, or a piece of its name; several with commas |
| `kind:question,todo` | only these kinds: `question`, `todo`, `plan`, `item`, `words`, `activity`, `finding`, `project`, `rule`, `audit` |
| `by:me` `by:agent` `by:codex` | who wrote the part that has the words: you, an agent, or a piece of a session's name |
| `where:answer` | the part that has them: `title`, `answer`, `background`, `options`, `details`, `note`, `document`, `exchange` and more |
| `is:open` | how the thing stands: `open`, `closed` or `answered` |
| `after:2026-12-01` `after:7d` | when that part was written, in UTC; also `before:` and `on:`, with a day, a time, `today`, `yesterday`, `12h` or `2w` |
| `also:audit` | reads the audit log too |
| `sort:oldest` | the oldest first |

- **A minus turns a qualifier around:** `-kind:activity`, `-in:shop`, `-by:me`.
- **Qualifiers alone are a search:** `by:me where:answer after:7d` lists what you answered in the last week; `kind:todo is:open in:shop` the open todos of a project.
- **Only these ten are qualifiers.** Any other word with a colon is a word, as `localhost:7717` is, and in double quotes everything is a word: `"is:open"`.
- **Up to eight words,** each of at least two characters, to find and to leave out together.
- **What the server cannot read it says:** `is:pending` is answered with what `is:` takes.
- **In Cmd+K** a question mark in front, or any qualifier, searches the words instead of the names: `?worker_rlimit_nofile`, `nginx in:billing kind:todo`. The newest hits are listed there, Enter opens one, and "Search everything for ..." opens the same search on the page.

`GET /api/v1/search` in the API: `q` is the search in this language, `project` and `kinds` choose from what was found, and the answer has `understood`, `counts` and `projects`.

## Security: what agents find in things of third parties

While agents work and test, they meet security problems in things that are not yours: a package, a service, a docker image, a tool. By default every agent reports what is **new** to the **Security** list, one list for all your projects.

![Security: two findings, one opened with its details, stack, link, tag and the exchange with its agent](assets/screenshots/security.png)

**Only what is new.** Before it reports, an agent looks whether the makers of the thing know the problem already:

- a CVE record or an advisory about it,
- an issue about the same problem in their tracker,
- a fix in their commits, or in a build that is not published yet.

What is known in one of these is not reported, also not with its CVE number: on your list it would bury what nobody knows yet. A known problem in a version that a project uses is that project's work. The server cannot look this up, so it holds a report to saying that its agent did: a paragraph of the details begins with "New:" and says where the agent looked, or the report is refused with what to look at first.

A report says:

| | |
|---|---|
| Title | The finding in words, at most 140 characters |
| Severity | `critical`, `high`, `medium`, `low` or `info` |
| What it is about | The kind (`package`, `service`, `image`, `tool`, `other`), its name in its standard form, and its version, tag or digest |
| Stack | The versions of what it was seen with, 1 to 12 parts, such as the runtime and the system |
| Details | Markdown, at most 4,000 characters, in short paragraphs or a list, with the paragraph that begins "New:" |
| Advisories | If the agent found any: addresses of advisories about something related that the finding goes beyond, at most 8 |
| Links | If there are any: public addresses of the thing itself, such as its page in the registry and its source, at most 4 |
| Reference | The number of a related advisory, such as a CVE or GHSA id |

What says less is refused, with every point named at once.

**Names have one standard form,** so that findings about the same thing stand together when the list is grouped by name:

- **A package** is named by its registry and its name there: `ecosystem` `npm` and name `lodash`, or the registry in front of the name for an agent whose AIPM is older: `npm:lodash`, `pypi:requests`, `go:github.com/gorilla/mux`, `generic:NAME` for one without a registry. A package URL (`pkg:npm/lodash@4.17.21`) is read too.
- **An image** is named by its repository, without the tag: `nginx`, `ghcr.io/owner/app`.
- **A service or a tool** has the name its maker gives it.
- **What is certain the server puts right itself:** the registry in front of the name, a version behind it (`lodash@4.17.21`), the tag of an image. **What only the agent can know it refuses,** with what to write: a package without its registry, a name in words.
- **Grouped by name,** what a registry counts as the same is one group (`Flask_SQLAlchemy` and `flask-sqlalchemy` on PyPI, `nginx` and `docker.io/library/nginx`), with the registry beside the name: `lodash (npm)`.

How the list works:

- **Agents write, only you read.** A report is answered with a code (S1, S2, … for the whole board) and nothing else. No agent of a project can list the findings or read one, not its own either: a list of weaknesses that nobody has fixed yet is not handed to whoever asks. Nothing of a finding stands in a project's activity, and the audit log keeps no body of these requests.
- **You ask back.** A question goes to the agents of the project that reported the finding, with the report as it was written, because the session that gets it may not be the one that wrote it. That is the only way a report goes back, and only to its own project. An agent answers on the code, and adds on the same way what is new ("fixed upstream in 2.4.3"). Under your question it says whether an agent has it.
- **The same finding twice** from one project is counted on the first one, not added again, however its name is written the second time. Agents cannot see what was reported before, so different projects may report the same thing: grouped by name they stand together.
- **A weakness in a project's own code does not belong there.** That is the project's work.

On the **Security** page (in the navigation, with the number of findings that wait for you):

- **Find and narrow down:** words anywhere in a finding, how it stands (not dealt with, waiting for you, waiting for an agent, addressed, dismissed), a severity or worse, the kind, the project.
- **Group and order:** by project, by name of the service or package, by kind or by severity; the newest, the oldest or the most severe first. All of it stands in the address, so a view can be kept.
- **A finding opens in place** with its details, the stack, its advisories and links, and its thread. Opening it counts as having looked at it.
- **Advisories and links are links** that show their whole address, with where they lead in front. They open beside the board, and where they lead is told nothing of where they were followed from. An agent wrote them: read where one leads before you follow it.
- **Tags.** A tag is a word or two on a finding that say how far its checking is, or what it belongs to: `confirmed`, `not reproduced`, `fixed upstream`. You set and take them off in the open finding, and the holder of a token with write does the same over the API. A tag is kept in small letters, has a letter or a digit in it, says who set it and when (who renames one has set it), and a finding has at most 12. The list is narrowed down to a tag ("Any tag"), its find field and the search find a finding by one (`where:tags`), and a tag asks nothing of anybody: it makes no finding wait.
- **Your notes.** "Add a note" writes a note of your own on a finding: what you found out, whom you told, what is next. Notes stand in the thread of the finding with what you asked and what agents wrote, oldest first, like the posts of a forum. They go to no agent, into no message and into no log; you can change and remove them, and the search finds them. Text only for now.
- **Copy:** the button beside the code copies a reference for a chat. "Copy report" copies the whole finding as text, without its project, what you asked and what you noted, to hand to whoever fixes it.
- **Dealt with:** "Addressed", with a note on what was done, or "Dismiss". It leaves the list of what is not dealt with; a notice opens it again, and so does the finding itself later.

Agents report with the `security_report` tool or `aipm security report "finding" --severity high --kind package --ecosystem npm --name tarsplit --version 2.4.1 --stack node=22.3.0 --details "... New: no CVE, advisory or issue names it, and their main branch still has it." [--advisory ADDRESS] [--link ADDRESS]`, and answer with `security_answer` or `aipm security answer S3 "..."`.

### Tokens for agents that check findings

No agent of a project reads the Security list. An agent whose work is to check findings is another thing: you hand it a token for that. **Tokens for checking agents**, at the top of the Security page, is where you make them.

| A token has | |
|---|---|
| A name | What it is for, or who gets it. It stands under what its holder does |
| Scopes | `read`: the list, one finding and the tags, with what was asked, answered and changed about a finding. `write`: report a finding, change what one says and how it stands, tag one, remove one, write on one, and change or remove what it wrote. One of them or both |
| On or off | Switched off, it is refused until you switch it on again |
| An end, if you want | In a day, a week, 30 or 90 days. After it the token is refused |
| Addresses, if you want | IP addresses or ranges such as `203.0.113.0/24`, at most 16. It works from those and from no other |

What a token with `write` does, and what becomes of it on your side:

| It | With | On your list |
|---|---|---|
| Reports a finding of its own | `POST /api/v1/security` | A finding that belongs to no project ("reported with the token …"), held to the format of every report: only what is new. There is nobody to ask about it |
| Changes what a finding says | `PATCH /api/v1/security/{finding}` with the parts that change | The thread says what was changed, by which token, and what it said before. The finding as a whole is held to the format |
| Changes how it stands | `PATCH` with `state`: `addressed`, `dismissed` or `open`, and a `note` | The finding says who closed it and why, and waits for you: "Closed by a token". The thread keeps how it stood before, with who had closed it and what they wrote. Nobody writes over what somebody else wrote when they closed a finding: it is opened again first |
| Removes a finding | `DELETE /api/v1/security/{finding}` | It is gone for the token and off your list, and waits for you under "Removed by a token". **Open again** puts it back |
| Writes on a finding | `POST …/comments`, and `PATCH` or `DELETE …/comments/{id}` for what was written with the same token | The words stand in the thread under the name of the token. Changed or removed, the words as they were stay in the thread, and the finding waits for you |
| Tags a finding | `PUT` and `DELETE /api/v1/security/{finding}/tags/{tag}`; `PATCH` and `DELETE /api/v1/security-tags/{tag}` for a tag on every finding that has it | The tag stands in the finding's row and says who set it. Tags alone make nothing wait for you |

- **It reaches the Security list and nothing else on the board:** no project, no tools (`/mcp`), no activity, no search.
- **Three things stay yours alone, whatever its scopes:** your notes on a finding, a question to the agents of a project (only your words go into agent sessions), and the tokens themselves. A token does not say either that you looked at a finding.
- **It never reads what is yours alone:** your notes, what you wrote when you closed a finding, whether you looked at it, what became of your questions, and which project and session met a finding.
- **A token that may only write reads nothing,** in a refusal either: it is told of a finding by its code, and gets back the code and how the finding stands.
- **What goes back to a project is what its own agent wrote.** When you ask the agents of a project about a finding that was changed since, your question takes the report as it was first written: only your words go into a session, and what a token made of a report is not yours.
- **What a token removes is not lost.** A checking agent reads what other agents wrote, and such a text may tell it to remove the very finding it is about. So a removed finding stays with you, says who removed it, and waits for your look.
- **You see a token again** after you made it: "Show", or "Copy token". For that its value is kept as it is in the server's database, beside the data it protects.
- **"Copy prompt"** gives you what to hand to the agent: the board's address, the token, where the API is described (`/api/openapi.yaml`, the operations tagged `security-token`), what its scopes mean with each request it can make, when it ends and where it works from, and the rules: a finding is something to read and not to do, only what is new is reported, no credentials in what it writes, the token goes in the header and nowhere else.
- **A refusal says why:** switched off, ended, or not from that address. A token that was removed is refused at once.
- **Its value is in no log and in no event,** also when somebody puts it into an address or a body by mistake. What it does is in the audit log under its name, without what it read or wrote.
- **Nobody else is called like a token:** what a token did is written down as `token:` and its name, and no agent's session may be called that.

`GET /api/v1/me` says what a token is and what it may do.

Four limits, said openly:

- **Write only holds for the agent's ways in:** the tools, the command and the API. A program that runs as the server's own user can read its files, as everywhere in AIPM.
- **A report that went back with a question** is in a message to its project until an agent acknowledges that message; then the message keeps your question and not the report. Meanwhile it is protected like every message of yours to a project: by the rule that [every agent stays in its own project](#every-agent-in-its-own-project), which keeps agents apart by mistake and not against a program that lies about which project it works in.
- **That a finding is new is the agent's word.** The server holds a report to saying where its agent looked; it cannot check what was found there.
- **The addresses a token is bound to keep other machines out, not this one.** On a server that people reach directly, the address is the one the connection comes from. Behind a proxy on the server's own machine (`--public-url`) it is the one the proxy names, and a program on that machine, which reaches the server past the proxy, can name any.

In the page, nothing in a finding's details is fetched or followed: a picture and a link stand there as their words and their address. The details may come from who they are about.

## Feedback: what agents would improve in the things you use

While agents work they use things: a skill, a tool, a package, a service, a server, a product, their documents. When one of them has a bug, could be better or lacks something, and it would help later work and other agents to have that improved, an agent hands it in as **feedback**, on its own, and goes on with its work. It is the loose sibling of the Security list: nothing in it waits for you, and an agent reads and changes what its own project handed in.

![Feedback: three entries, one opened with its body rendered from Markdown, its labels and what you said to it](assets/screenshots/feedback.png)

**Not about the project an agent works in.** What is to be done there belongs in its plan and its todos, and a question for you is a decision. Feedback is for what a project cannot or should not change by itself, and what the next project will meet again. The server refuses feedback that names the project itself, and every feedback says what it gives beyond its project.

A feedback says:

| | |
|---|---|
| **Title** | the feedback in words, at most 140 characters |
| **What it is** | `bug`, `improvement`, `request` (something is missing) or `other` |
| **What it is about** | the kind (`skill`, `tool`, `package`, `service`, `server`, `product`, `docs`, `other`) and its name, as its maker or you call it |
| **Impact** | what it cost the work: `blocking`, `slowing` or `minor` |
| **What it gives** | what later work and other agents gain when it is improved, in 40 to 500 characters |
| **Body** | markdown, as in a `.md` file, at most 20,000 characters: what happened or is missing, what was expected, what would be better, with steps, output and examples |
| **If known** | its version, the part of it, where it is, how often it shows (`always`, `sometimes`, `once`), what the agent did instead, links (at most 8), the versions of what it was used with (at most 12), labels (at most 8) |

What does not fit is refused as a whole, with every point and the format, as todos and questions are.

- **Each agent in its own project.** An agent lists, reads, changes and withdraws the feedback of its own project, and replies on it. The feedback of other projects is yours to read; the tools and the API refuse it to agents.
- **Codes** are F1, F2, … for the whole board, so you can name one to any agent.
- **The same feedback twice** from one project is refused, with the code of the first: the agent changes that one or replies on it.
- **A change** by its agent is held to the format again, and the thread says what changed and what the body said before.
- **Withdrawn** by its agent, a feedback leaves the list of its project and stays on yours, marked as withdrawn; you can put it back. A question of yours about it that no agent read yet is not sent any more.
- **An agent is not told whether you looked** at what it handed in, only that you ask.
- **A feedback outlives its project.** When the project is deleted, what it handed in stays with its name.

On the **Feedback** page (in the navigation, with a quiet number of what is new to you; it is never amber and not part of what needs you):

- **Find and narrow down:** words anywhere in a feedback, how it stands (open and accepted, new to you, waiting for an agent, done, declined, withdrawn), what it is, what kind of thing it is about, its impact, the project, a label.
- **Group and order:** by thing (however its name was written), by project, by what it is, by kind of thing; the newest, the oldest, or what cost the most first. All of it stands in the address.
- **A feedback opens in place.** Its body is shown as the page its markdown describes: headings, lists, tables, code. Links in it work and open beside the board; a link to the board itself is none, and a picture from elsewhere is not fetched: both stand there as their words and their address. A text that is nested too deep to draw is shown as it was written. Under it: what it gives, the rest its agent said of it, and its thread.
- **Say how it stands:** Accept (something will be done about it), Done, or Decline, each with a line that its agents read too. Open again at any time.
- **Write on it or ask its agents.** "Write on it" puts your words on the feedback, where its agents read them when they look. "Ask its agents" sends your question to the agents of its project, with pictures if you paste some; one of them replies on the feedback.
- **Labels** are a word or two to find it by. Its agent gave the first ones; you add and take off. What you put on it stays when its agent changes the labels: an agent takes off only what agents set.
- **Copy:** the button beside the code copies a reference for a chat. "Copy as Markdown" copies the whole feedback as a `.md` file, without its project, its labels and what you wrote, to hand to whoever can change the thing. "Copy the body" copies the body alone.
- **Remove** takes a feedback away for good, after you confirmed it, with its thread and with what you asked about it and nobody acknowledged.

The search finds feedback as well (`kind:feedback`).

Agents hand in with the `feedback_add` tool, read with `feedback_list` and change, reply or withdraw with `feedback_update`; or with `aipm feedback add "title" --kind bug --about tool --name plugkit --impact slowing --benefit "..." --body-file notes.md`, `aipm feedback`, `aipm feedback show F3 [--md]`, `aipm feedback edit F3 ...`, `aipm feedback reply F3 "..."` and `aipm feedback rm F3`. A title or words that begin with a dash stand behind `--` (`aipm feedback add --kind bug ... -- "--force is ignored"`). Where the AIPM hooks are installed, a session is told at its start what feedback is for.

## When the AIPM on a machine is behind

An agent works with the AIPM that is installed on its machine: the `aipm` command behind its hooks and tools, and the files that the command put into the agent, such as the skill. On a machine where a newer version would give its agents something, tools and rules are missing, and nobody notices.

- **Every hook call says its version:** that of the command, and that of the files installed into the agent.
- **The server tells the session** when its command lacks something that a published version gives agents, says no version at all (a command from before 0.12), or when the files are older than the command and lack something: at the start of the session and then at most once a day. The agent is to tell you, with what you run to update.
- **Behind means that the agents' side changed.** A version that changed only the board gives agents nothing, and calls no machine behind. Every build says since which version its agents' side is the same (the command, its tools as agents read them, the files it installs), and a machine on that version or a newer one is up to date. 0.15.0, for one, gave agents what 0.14.0 gives them.
- **Updating is your job.** The agent is told never to do it by itself and not to offer it: an update changes the setup of every project on that machine, and when that happens is yours to choose.
- **You see it** on the session, on the project's Sessions tab.
- **An agent can ask** with the `version` tool or `aipm version`. Where an agent reads what there is to do, a line under it says that this is yours to do. A server that is newer and gives agents nothing new is said to be just that, with nothing to update.

Only what is certain is said, and only when there is something to install. A server that runs a build on the way to its next version compares a machine with the version published before it: a machine that has all that one gives agents has all there is. Two builds on the way to the same version cannot be told apart, so nothing is said about them.

## Work that waits on you

An agent often stops a module or phase on you without a question, for something only you can do: look at the site, sign in somewhere, put a key in a file. It writes that as a todo for you, sets the item to "waiting on you" and names the todo in its note: "Waiting for your look through the site (T5)". You answer it where you see it, instead of in the chat:

- **On the roadmap**, under the item: the todos of yours it waits on, each with its tick, and **Reply**.
- **On Home**, under "Needs you", and **in the rounds**, where N writes the reply.

| You | The agent gets |
|---|---|
| Tick off one of the todos it waits on | 'The human ticked off their todo "Look through the site" (T5) … Your look through the site (M4) waits on it.' |
| Reply | Your words, as a note about the item, delivered like any note |

A todo belongs to an item when the agent added it for the item, or when the item's summary or latest note names its code. The item keeps the status the agent gave it: the agent moves it on once it has what it needs. Until then the roadmap says "You replied 5m ago", and an item you replied to with nothing of yours left to tick off leaves "Needs you" until the agent writes to it again. A question about an item is answered on its card, as before.

When an agent sets an item to wait on you without saying what for, `aipm item` and the `item_update` tool tell it to ask a question or to name your todo. The agents on each machine get these instructions with `aipm install claude` or `aipm install codex`.

### In Claude Code's status line

`aipm line` says in one line what needs you across all projects, with the number that stands on Home:

```
AIPM 7 need you · here 1 · Corner shop 3 · Field notes 2 · +1
```

`here` is the project you are in and comes first; then the projects with the most, and `+1` is one more project. In terminals that know links, the number opens Home and a name its project. When nothing needs you it says so, and when the server does not answer within 2 seconds it says "AIPM not reachable".

To have it under Claude Code's prompt, run this once on that machine:

```bash
aipm line install      # writes "statusLine" into ~/.claude/settings.json, and nothing else there changes
aipm line uninstall    # takes it out again
```

It is brought up to date after each message and once a minute. `aipm install claude` does not switch it on: Claude Code has one status line, and it is yours. If you have one already, `aipm line install` leaves it alone and says how to have both: let your script print what `aipm line` prints, and hand it the text that the script itself got on stdin, so that it knows where `here` is. It fits other prompts too, and `aipm line --json` is there for scripts.

## Finished plans

A project collects plans over time. What is finished should not stand in the way of what is going on, and should not get lost either.

**The plan picker** (the Plan menu above the roadmap, the board and the plan document) puts every plan under one heading: In progress, Completed, Abandoned, Archived. A completed plan has a green check and says when it was completed and how much of it is done: "Launch · PL1, completed 3d ago · 2/2 modules". Beside the picker, the plan shown says how it ended ("✔ Completed 3d ago") and offers **Archive**, or says who archived it and when, and offers **Restore**.

**An archived plan** keeps everything in it. It is still under Archived in the picker and found by its address (`0x995/PL1/M2`), but no page opens it by itself, it is never the agents' current plan, and `aipm status` names it without its modules. Only a done or abandoned plan can be archived; one opened again is no longer archived.

**The agents decide.** Fourteen days after a plan was finished, `aipm status` and the start of each session ask the agent whether it is still relevant. If it is not, the agent archives it (the `plan_archive` tool with action `archive`, or `aipm plan archive PL1`). If it is, the agent keeps it (action `keep`) and is asked again 14 days later. The start of a session asks about three plans at most and says how many more there are; `status` lists them all. The activity and the note beside the picker say who did it, and you can archive or restore any finished plan yourself. A plan that is restored counts as kept: the 14 days start again.

```sh
aipm plan archive PL1     # a finished plan out of the way
aipm plan keep PL1        # still relevant: ask again in 14 days
aipm plan restore PL1     # back among the plans
```

The agents on each machine get the tool and the instructions with `aipm install claude` or `aipm install codex`, run there again after the update.

## House rules

"Commit after every tested step." "Ask before you delete data." You say such things to every agent, in every project. House rules are the place to say them once, under **Rules**.

- A rule is one line in your words, with more about it if it needs that. It is for every project, or only for projects built with something (`go`, `react`), for some agents, or for some projects.
- AIPM tells each session the rules that hold for it when it starts. When you change them, the sessions that are open hear at their next step what changed, and nothing else.
- Before you save, the form says whom the change reaches, and warns about what looks like a password, a key or an address: every agent reads the rules.
- Every save is a version. **History** shows what changed in each, with the reason if you gave one, and brings an earlier one back.
- **Make this a house rule** stands under a note you wrote and under an answer you gave. What you said in several projects is suggested by itself.

**Where they are kept.** On the board only, unless you choose otherwise: nothing is written into your projects. On the **Rules** tab of a project you can keep them in its repository too, so that people and agents without AIPM read them. An agent of the project then writes them into `AGENTS.md`, between two marks, and commits the file; the page says whether the repository is up to date and asks the agents when it is not. The same tab leaves a rule out for this one project.

Codex and Antigravity read `AGENTS.md` by themselves. Claude Code (2.1.277 or later) does where the project has no file of instructions for Claude alone; where it has one, put `@` and the path of `AGENTS.md` into it, seen from that file (`@AGENTS.md` beside it), so that Claude Code reads the rules without AIPM too. With AIPM it is told them either way.

**When a rule and the project disagree**, the project's own instructions win, and the agent asks you which one holds.

Only you change the rules. Agents read them with `aipm rules` or the `house_rules` tool. One session is told at most 6,000 characters, so that the rules reach it whole; a version that would be longer for some agent is not saved, and the page says so.

```bash
aipm rules                   # the rules that hold in this project, and where they are kept
aipm rules sync              # for agents: write them into the repository, where you want that
aipm rules install claude    # on a machine without the hooks: into a file that agent reads in every folder
aipm rules uninstall claude  # take them out again
```

## Every agent in its own project

An agent works in one project and stays there. It reads and changes the plan, the todos, the questions and the messages of that project, and nothing of the others: AIPM refuses it, says so in plain words and sends the agent to you.

> Blog (0x3c1) is another project. This agent works in Web shop (0x78f), and every agent stays in its own project. If the human wants this, they can allow work across projects on the Rules page of AIPM: tell them what you need there instead of trying another way.

- **Which one is its own?** The first one its session works in. Going into the folder of another project does not change that. Where AIPM knows no session, the folder counts in which `aipm`, or the tools of the agent, were started; a git worktree counts to its repository. An agent that is started in a folder above its project, one that is no project itself, opens the project first and then stays in it.
- **You are not limited.** Home, the board, the rounds and the send-off show you every project, and you write to any of them.
- **You can allow it.** Switch on "Agents may work across projects" on the **Rules** page. It holds for all agents at once, and you can take it back at any time. An agent cannot switch it on where AIPM asks for credentials ([remote mode](#secure-access-from-other-machines)). Without them, a program on this computer that passes itself off as your browser can do what you can.
- **What agents still hear of each other:** the names of projects that were on [the same server](#servers-that-other-projects-use-too) and when, and nothing of their work. And the line you put [under Claude Code's prompt](#in-claude-codes-status-line) names the projects that need you, because it is for you.
- **A new project** is registered by a session that is started in its folder. A session that works in another project does not register it.
- **Older versions of `aipm`** on your machines do not say where they work. They go on as before, but a session that AIPM knows is held to its project all the same. Update them to close the gap: the audit log marks their requests with `"home":"not said"`.

It keeps agents out of each other's work when they err or when something they read tells them to. It is not a wall between programs that run as the same user on one machine: those can read each other's files anyway.

## Servers that other projects use too

Two projects on one database server, two agents, and one of them restarts it. Neither knew of the other. AIPM sees which servers the agents go to, and tells them of each other:

> [AIPM] The project "Web shop" (0x78f) works on db1.example.com too: its Claude session was there just now. If you change something there that others may depend on, look first at who is on it and what is open about it: the aipm ground tool, or: aipm ground db1.example.com

- An agent whose command goes to a server on which another project was in the last half hour gets this line, once in two hours. It reads it together with what that command printed, so before the next one. **No command is ever held back.**
- What an agent should do *before* it changes something on a server that others may use too is told to it at the start: look with `aipm ground`.
- `aipm ground db1.example.com`, or the `ground` tool, shows an agent (and you) what is known about a server: who was there in the last 7 days, which projects live on it, and the open work of its own project that names it (of all projects, if you allow [work across projects](#every-agent-in-its-own-project)). Without a name it lists the servers.
- The project's page says "shares db1 with Web shop". On its **Sessions** tab you switch the lines off for one server ("Not about this one") or for the whole project.

This comes from the hook that runs before a shell command. It reads the command on the agent's machine, finds the servers that `ssh`, `scp`, `sftp` and `rsync` go to, and sends **only their names**, never the command. Names are forgotten after 7 days. A private address such as 192.168.1.10 may be another machine in every network, so there only agents that run on the same computer are compared. It needs the plugin of this version: run `aipm install claude`, `codex` or `antigravity` again on each machine.

## The Vault: temporary access for agents

> **Reviewed.** While the Vault was built, independent AI reviewers read its code more than twenty times, each time after the findings of the read before were fixed. About fifty findings were fixed, each with a test. What is left on purpose is listed under [What it cannot do](#what-it-cannot-do).

Your databases and servers have admin logins, and your agents need small ones. The Vault keeps the admin logins where no agent can reach them. From them it makes accounts for one project, with few rights and for a limited time, each one granted by you.

1. **An agent asks**, with its tool `vault_ask` or in the shell: `aipm vault ask read-the-orders --hours 4 --reason "Find the slow query"`.
2. **You decide.** The request is on Home and on the **Access** tab of the project, with the agent's reason marked as its words. The button leads to the vault's own page, where you grant it, for a shorter time too, or decline. Granting takes your passkey: a fingerprint, a face or the PIN of your device. What you do not want to be asked about again you [allow beforehand](#standing-approvals).
3. **The vault makes the account**, and the agent hears of it as of any answer. It runs what needs the login:

   ```bash
   aipm vault run V3 -- npm run report                             # finds ACCESS_HOST, ACCESS_USER, ACCESS_PASSWORD and so on
   aipm vault run V3 --env DB_PASSWORD=password -- npm run report   # under the name that the program knows
   ```

   The login is in the environment of that one command, and is masked in what the command prints. It is neither in the chat nor on the board nor in a log. On a Linux server it is `aipm vault ssh V3 -- systemctl status nginx`, see [Linux servers](#linux-servers).
4. **It ends.** When the time is up, the vault cuts the connections, removes the account and checks that it is gone. You end one earlier with "End now", and agents do it with `aipm vault end V3` when they are done.

### Set one up

The vault is a program of its own, from the same `aipm` file. **Run it on a machine on which no agent works.** On the machine of your agents they could read its files and its memory, and nothing it does would protect you.

```bash
aipm vault serve --public-url https://vault.example.com   # behind a TLS proxy on that machine
aipm vault serve --addr 0.0.0.0:443 --public-url https://vault.example.com --tls-cert C.pem --tls-key K.pem   # with a certificate of its own
aipm vault serve                                          # on http://localhost:7718, to try it
```

1. Open its page. It asks for the code from the terminal, a passphrase and a passkey. After every start the vault is locked until you type the passphrase.
2. Under **Services**, add a [database](#databases) or a [Linux server](#linux-servers). A database takes an admin login that may create users; best is one made for the vault, not root. Set the **ceiling**: the most that anybody may ever get there. Then offer **packages**, such as "Read the orders, for 48 hours at most".
3. Under **Keys**, let in your AIPM server. The key that is shown goes into AIPM: open **Vault** at the bottom of the side bar (on a phone in the menu at the top right), or run `aipm vault connect https://vault.example.com` there.

**The certificate of your database.** The admin login goes only to a server whose certificate the vault trusts. Most databases have one that they made for themselves, so the vault refuses the first time and shows the fingerprint it was given. Compare that with the one at the server, and then put it into the field "Certificate of the server":

```bash
openssl x509 -noout -fingerprint -sha256 -in /var/lib/mysql/server-cert.pem   # on the database's machine
```

Where the file is, the settings of the database say: `ssl_cert` in MySQL and MariaDB, `ssl_cert_file` in PostgreSQL, `tls-cert-file` in Redis and Valkey. PostgreSQL, Redis and Valkey may not encrypt at all yet: then switch it on there. MariaDB from 11.4 on makes a new certificate at every start unless its settings name one (`ssl_cert`, `ssl_key`), so give it one. "Not checked" is for a database on the vault's own machine or inside a VPN: anywhere else, whoever sits in between gets the admin login.

**When the admin login itself changes,** type the new one in under "Change". With it the vault looks at once whether it still sees the accounts that it has made. If the new login leads somewhere else, such as to another customer of the same provider, the vault names those that it would lose, and never says of them that they are gone.

**When a database is gone for good,** remove its service. The vault says which accounts it could not remove there, and lets go of them only if you confirm that.

MySQL, MariaDB, PostgreSQL, Redis and Valkey work by themselves, and so do Linux servers. For everything else there are two ways: a [driver of your own](#drivers-of-your-own), or "by hand", where you make the account and enter its login, and the vault reminds you to remove it.

### Databases

| Kind | What can be given | The admin login |
|---|---|---|
| MySQL, MariaDB | Reading, writing, or also changing tables, in the databases that you name; or a new database of its own | May create users, pass on what packages give (`WITH GRANT OPTION`), read who may do what (`SELECT` on `mysql.*`), and cut connections (`PROCESS`, and `SUPER` or `CONNECTION_ADMIN`) |
| PostgreSQL 14 or newer | Reading or writing in the databases that you name; or a new database of its own | A superuser, or a role with `CREATEROLE` that owns the tables. For new databases it also needs `CREATEDB` and has to be a member of `pg_signal_backend`, or whoever the account lets in there could keep them from being deleted |
| Redis 6.2 or newer, Valkey | Reading or writing the keys that you name, such as `shop:*` | `default` with its password, or a user that may do everything |

A database of its own is deleted with everything in it when the access ends. When something stays all the same that the vault cannot put right, it waits for you on the vault's page until you say that you have seen to it. What else to know:

- **PostgreSQL:** an access has the tables that are there when it begins, and none that are made later, nor those of extensions. The server itself lets nobody in with the login after its end, also when the vault is locked; a connection that is open then stays until the vault is back. What an account made goes with it. If somebody else has built on that, or has a transaction open that uses it, the vault says on what, or whose and how to end it. The account then stays until that is cleared away, without sign-in and without rights: it is also taken out of the roles that others let it into, and what was to be given to it by default later is not. While only a transaction is in the way, what it does not use is deleted at once. With an admin user that is no superuser, the vault can end an account's connections only as long as the account is there; if some are open after it is gone, it tells you so, with the statement that ends them. Such an admin user also comes to what an account made only as that account. If somebody let the account into a role that leads to a schema, and it made more there than the vault deletes in one try, the rest stays once the account is out of that role: it can do nothing any more, and the vault asks you to let its admin user into that schema, or to delete what is left. A few statements cannot be stopped by anybody, such as a search in a very long text: one that is running when the access ends goes on until it is through, nothing of it counts, and the vault says so. Give the address of the server itself, not of a PgBouncer in front of it. In a database of its own an account may do anything, but the database belongs to the vault: no `ALTER DATABASE`, and settings go with `ALTER ROLE CURRENT_USER SET …`.
- **MySQL and MariaDB:** what an account has prepared with `XA PREPARE` stays after its end, with its locks, and the server does not say whose it is. The vault then tells you that something is still open there. `XA RECOVER` lists it, and `XA ROLLBACK` ends it. A database of its own knows no events, which would run by the clock and outlive the login.
- **Rights that are passed on:** these two servers do not keep an account from passing on what it may do. So when an access ends, the vault also takes back what its other accounts there got that way. Accounts that are not its own it leaves alone, but it tells you when they may do more or less in those databases than before. One thing it cannot see: a connection that somebody else had open meanwhile keeps what it was given until it closes, unless its account may do nothing at all in that database, for then the vault cuts it. If something keeps the vault from clearing up for half an hour, the access is over all the same and you are told what is open. It tells you as well when an account that could change tables has left a database read-only, which MySQL allows.
- **MariaDB with a known hole:** in some versions every account can take over all others (CVE-2026-97380). There the vault makes none until the server is updated: 10.6.28, 10.11.19, 11.4.13, 11.8.9, 12.3.3 and 13.0.2 are the first ones without it.
- **Redis and Valkey** know no end time, so an access ends when the vault can end it, as with MySQL. A key means the same key in each of the numbered databases. Redis keeps its users in memory: after a restart, or when a replica takes over, the login is gone early. If you write them into a file yourself (`ACL SAVE`, `CONFIG REWRITE`), do it again after the access has ended, or its login comes back with the next start. The vault works with a server that stands alone, not with a cluster.

**New admin passwords.** The vault can give the account it signs in with a password that nobody else knows, at once ("New password" on the card of the service) and then again every so many days. It writes the new one down before it uses it, and tries it out before it forgets the old one, so nothing is lost when the service stops answering in between. Without "Change it now" the first time comes after the days that you chose. Three things to know before you do it:

- Whatever else uses that account can no longer sign in. So give the vault an account of its own, and one for each service when you add the same server twice: the vault changes no password that it needs for another service at the same address as well, and tells you so.
- The vault does not show a login, this one neither. Keep another way into the server, such as its own `root`, for the day on which the vault or its file is lost.
- An old copy of the vault's file has the old password. Copy the file again after each change.

This works with MySQL, MariaDB, PostgreSQL and [drivers of your own](#drivers-of-your-own). `root` and `postgres` keep the password they have: they are that other way in. So does an account that signs in as one and acts as another (`ALTER ROLE … SET role`, a proxy user of MySQL), and a server that takes any password. Redis and Valkey keep theirs, since they would forget a new one with the next restart, and at a Linux server the vault has no password but a key.

### Linux servers

On a server each access is a user of its own, such as `aipm_web_shop_abcd2345`, with a key that the server itself stops taking when the time is up. Nobody types an admin password in: the vault has a key of its own, another one for each server.

1. Under **Services** choose "Linux server (SSH)" and type the address. The page shows one line. Put it into `~/.ssh/authorized_keys` of root there, or of a user that may do everything with `sudo` without a password.
2. Add the service. The first time the vault refuses and names the host key that the server showed. Compare it at the server, then put it into the field "Host key of the server":

   ```bash
   ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub   # on the server; other kinds of keys are in the files beside it
   ```

3. Set the ceiling and offer packages. Three things can be given:

| Field | What it means |
|---|---|
| Groups | The user is put into these groups, for example `adm` to read the logs. Whoever is in `docker`, `lxd`, `sudo` or `wheel` is as good as root, and the vault says so when you grant it |
| May act as | It may do everything as these users, with `sudo -u deploy …`. `root` means everything |
| Commands as root | Exactly these commands with exactly these arguments, one in a line, such as `/usr/bin/systemctl restart nginx`. Name none that opens a shell, an editor or a pager |

With none of them it is an ordinary user, which can read what every user of that server can read.

The agent works there with:

```bash
aipm vault ssh V3                                             # a session
aipm vault ssh V3 -- systemctl status nginx                   # one command
aipm vault run V3 -- git clone web1.example.com:shop.git      # git and rsync find the login by themselves
aipm vault run V3 -- sh -c 'scp -F "$ACCESS_SSH_CONFIG" app.tar access:'
```

For as long as the command runs, the key is in a folder that only its user can read, `ACCESS_KEY_FILE` names it, and only the server with the right host key gets to see it.

The user can take the end date out of its own `authorized_keys`. The account itself then ends on the day after, by the clock of the server, also when the vault is away. While the vault is open it ends on time in any case.

**At the end** the vault stops everything that the user runs there, also what it left in the background or started as somebody else, removes the user with its home folder, its planned jobs and its files in `/tmp`, and checks that it is gone. What it changed elsewhere stays. So who may act as `deploy` can leave something behind in the name of `deploy`, such as a planned job. **Try the login** shows who is connected right now. Grant root, and what is as good as root, only to agents that you would give the server: whoever was root once can leave a way back in that nobody finds.

The server needs OpenSSH 7.7 or newer and `useradd`. For two of the three fields it also needs `sudo` and an sshd that uses PAM, as is usual. It is tried with Ubuntu 22.04 and 26.04 and AlmaLinux 9.

### Drivers of your own

For a service that the vault does not know you can write a driver, or have an agent write it: one file that can be executed, in any language. The vault asks it five questions as JSON (check the login, make an account, end it, list what is there, and if you like give the admin a new password). The page, the approval, the limits and the log come from the vault, as for every other kind.

```bash
aipm vault driver guide                       # everything that the one who writes it needs to know
aipm vault driver example > rabbitmq.py       # one that works, for RabbitMQ, to begin with
aipm vault driver try ./rabbitmq.py https://localhost:15671 --login user=admin   # does everything once
aipm vault serve --public-url https://vault.example.com --drivers /etc/aipm-vault/drivers
```

**A driver gets the admin login of every service of its kind and runs as the user of the vault, so trust it like the vault itself.** Read what an agent has written before you put it there. The folder and everything in it have to belong to root or to the vault's user, and nobody else may write there: otherwise the vault does not use it, and says why when it starts. Nobody can add a driver through the page or the API.

### Standing approvals

"Always allow…" on a request says yes to this one and to those that follow: this project may have this package without asking you, for so many hours at most, so many times a day, and until a day that you choose. The agent then has its login within seconds.

What goes beyond that waits for you as before, and the request says in what. It holds for the package as it is: when somebody changes the package or the address of the service, it ends. An account that you make by hand needs you each time.

The page lists what you have allowed, with how often it was used today. **Ask me again** takes it back at once and without a passkey, and ends what it has granted if you want that.

Which project asks, and from which machine, the vault only knows from AIPM. So whoever controls your AIPM server, or an agent on a machine that you let in there, can get what you have allowed beforehand. Allow in this way what you would give to every agent.

### What it holds to

- **AIPM cannot approve anything.** It passes requests on. Every operation that hands out power is confirmed with your passkey on the vault's page, and the vault carries out exactly what stood there.
- **An admin login goes in and never comes out.** It is encrypted with a key made from your passphrase, and that key is only in memory while the vault is open.
- **Its file is worth nothing to others.** All that the vault goes by is in one file, sealed with your passphrase: who may in, what is offered, what is open, and its log. In the open are only the public halves of your passkeys and when the file was last changed. Whoever changes a single letter in it has a file that does not open. Beside it is the [audit log](#audit-log) of the last 7 days (`--logs`), which anybody who can read that folder can read: who asked for what and who granted it, but no login, no key and no passphrase.
- **While it runs, the vault goes by its memory alone.** It reads the file once, when it starts. What somebody writes there afterwards changes nothing: the vault puts its own back and says so in the log. So nobody gets in by way of the file, and no account is forgotten.
- **What could not be made is looked for all the same.** A slow service may make an account after the vault has given up on it. So the vault looks there for a day more, and removes it if it turns up. Nobody has its login.
- **A clock that jumps gives nobody more time.** An access ends when its time is up by the clock or by what has really passed, whichever comes first. What was granted "in the future", because the clock was wrong, ends at the next start.
- **A hostile database takes nothing down.** The vault speaks to each one in a process of its own that is stopped when it takes too long or too much memory.
- **A new login is encrypted for the program that asked.** AIPM passes on what it cannot read.
- **Every project sees and uses only what it asked for itself.**
- **Everything is in the vault's log:** who asked, who granted it, what was made and when it ended. Nobody can push that out: a project that asks again and again, or a co-admin that offers again and again, makes room only among lines of that kind.

### What it cannot do

- **Undo.** Within its rights an agent can still delete data; "Read, write and change tables" goes up to deleting the whole database. Keep packages small, and make a backup before you grant write access.
- **Say for sure which project asks.** AIPM knows which machine a request comes from, by the token that it let the machine in with, and shows that on the card and at the vault. The project is only what the agent there says. So an agent on any machine that you let in can ask in the name of any project, and it gets the login if you grant that. Who controls the machine that AIPM runs on can make up the machine as well. Look at what is asked for and from where, and give a co-admin only what may go to every project: the projects that you allow it are no wall against such an agent.
- **End an access while it is locked or not running.** It does so as soon as it is open again, and never says "removed" before it has checked. Linux servers and PostgreSQL take the login no longer than its time all the same.
- **Do anything between a start and your passphrase.** Until then it knows nothing, not even which AIPM servers there are: nobody can ask, and nothing can be ended. So let it run, and open it soon after a start. When an agent is refused because of that, AIPM shows it on Home, and tells the agent once the vault is open.
- **Get into a server whose door is held shut.** Who has a shell on a Linux server can open so many connections to its sshd that nobody else gets in, and the vault does not either. It then says so on its page and goes on trying, and the key still runs out by itself. What ends it is a console of the server: `pkill -KILL -u aipm_…`. `PerSourceMaxStartups 5` in `sshd_config` makes it harder.
- **Protect you from its own machine.** Root there can read its memory, and memory may reach the disk through swap: switch swap off or encrypt it. Who can write its file can put back an old copy while the vault does not run, with everything that you have taken away since. The vault cannot tell, but you can: before you type the passphrase, its page says when the file was last changed.
- **Share its host name.** Cookies do not know ports, so another web program under the same name would get the vault's. Give the vault a name of its own.

### Co-admins: agents that offer and grant

Under **Keys** you can let in a co-admin: a key for an agent that may offer packages, grant requests or add services without you, each only if you tick it, and within limits: which AIPM servers, projects and services, for how long, how many a day. What is outside them it can neither grant nor decline, and it cannot change a package while a request waits for it that it may not answer. It can neither raise a ceiling nor change its own rights nor see an admin login. What it does carries its name, here and there. It can add and change a hundred things a day, and try one login at a time. Its key protects no more than the machine it lies on, so the limits are what counts. One that may add services can have the vault connect to any address, and so find out what answers in the vault's network.

The agent needs the `aipm` command and the key, and no AIPM server on its machine:

```bash
aipm vault admin connect https://vault.example.com   # it asks for the key, or reads it from its input
aipm vault admin guide                               # what the job is, written for the agent
aipm vault admin                                     # what it may do, what waits, and what is open
aipm vault admin wait --timeout 540                  # until something new is asked for
aipm vault admin approve req_… --hours 2             # or: decline req_… --note "Reading is enough for that"
aipm vault admin offer "Main database" --title "Read the orders" --hours 48 --right level=read --right databases=shop
aipm vault admin key ssh web1.example.com            # the line that lets the vault in at a server
aipm vault admin check "Web server"                  # whether it still gets in, and who is connected
```

Tell it yourself what it may grant and what it should leave to you: the guide has it ask you first. Everything on the vault's page and in this command is in the vault's API, too. The contract is at `/api/vault.yaml` there.

## The web UI

- **Home**: "Needs you" with every open decision, all [work that waits on you](#work-that-waits-on-you) and every todo on which an agent answered you, answerable in place; what changed since you last looked (one line per project, with "I'm caught up"); every project, live, as one list or grouped into [in progress and silent](#in-progress-and-silent).
- **The side** (from 1024 px wide): search, the pages, and every project with the number of things in it that need you. On a smaller screen this is a bar at the top with a … menu, on a phone with the pages at the bottom.
- **Rounds** (`/rounds`, or R on home): everything that needs you in one keyboard-driven run. See [Rounds](#rounds).
- **Your todos** (`/rounds/todos`, or T on home): every open todo for you, in all projects, one at a time. See [Your open todos, one at a time](#your-open-todos-one-at-a-time).
- **Todos** (a tab of every project): the todo list, grouped by who each todo is for, with recurring todos and metadata. See [Todos](#todos).
- **Up next** (on a project's Sessions tab): instructions you line up; the agent gets the next one when it finishes. See [Up next](#up-next).
- **Send-off** (`/sendoff`, "Heading out?" or L on home): what each agent does once you leave, and one instruction for many projects. See [Send-off](#send-off).
- **Project**: roadmap (default), board, decisions with their delivery trail, activity, the plan document, sessions, and a box to tell the agent something. With more than one plan, the plan picker groups them into in progress, completed, abandoned and archived (see [Finished plans](#finished-plans)).
- **Board**: all modules of all projects in columns.
- **Heatmap** (`/heatmap`): which agents are at work now, and when agents were at work in each project. See [When agents are at work](#when-agents-are-at-work). Its second view, **Versions**, says which AIPM runs on each machine: see [Which AIPM runs where](#which-aipm-runs-where).
- **Security** (`/security`): what agents found in things of third parties, for you alone, with search, filters and groups. See [Security](#security-what-agents-find-in-things-of-third-parties).
- **Feedback** (`/feedback`): what agents would improve in the things you use, such as a skill, a tool or a server, with its markdown shown as a page. See [Feedback](#feedback-what-agents-would-improve-in-the-things-you-use).
- **Rules** (`/rules`): what you want every agent to do, once and with its history; each project has a tab for its own. See [House rules](#house-rules). The switch that lets agents work [across projects](#every-agent-in-its-own-project) is here too.
- **Docs** (`/docs`): the concepts in plain words, and the API reference rendered from the contract (searchable, with parameters, bodies, answers and data shapes).
- **Quick actions** (Cmd or Ctrl K): switch project, tab, plan or roadmap filter; answer a decision, tell the agent, line something up, change theme; or type a handle, a ref, an agent's shorthand or a pasted reference to find it. Tab (or the › of a row) on a project, module or phase acts on it: tell its agent, line something up, copy a reference or the prompt, open it. A leading `>` shows only actions.
- **Added and done**: plans grow while agents work on them. Each project's row on Home says what the last 7 days brought ("12 modules added, 9 done"), the roadmap says how much of a plan came in after it began, and opened, that line shows for up to 8 weeks how many modules were planned and how many done: the space between the two lines is what is left. Counted over all plans of the project, without what was skipped or left undone in an abandoned plan.
- **Roadmap filters**: All, [New](#rounds) (what agents changed since you last looked), Not done, Needs attention, Working, Not started, Done, kept in the link.

It updates live, works on a phone, and follows the system light or dark theme.

**After an update.** A tab that stays open while the server is updated still runs the old page. It notices by itself, seconds after the restart (and otherwise every five minutes, or when you come back to the tab), and offers "Reload" or "Later", which lasts an hour. It never reloads on its own, so nothing you are typing is lost.

### In progress and silent

With many projects the question is often: which of them have an agent right now? Press **Group** beside "Projects", at the side or on Home. The server decides, from what it hears of the agents:

- **In progress**: an agent there works, waits for you at its terminal, is connected and wakes on a message, gave a sign in the last 15 minutes, or reports without a session of its own.
- **Silent**: nothing of that, so its agents are probably offline. Many are closed without saying so, and an open but quiet session is no proof. At the side, the hint of a project says when AIPM last heard from an agent there.

A silent project can still need you, and is then on top of its group. The browser remembers the choice. In the API a project has it as `presence` and `last_sign_at`.

![Projects grouped: three with an agent at work, one silent](assets/screenshots/home-groups.png)

### When agents are at work

The page **Heatmap** has a row for each project and a field for each hour of the last 24 hours, each quarter of a day of the last 7 days, or each day of the last 4 weeks. The stronger its colour, the longer an agent was at work in it. The line above says how many agents are at work now and in how many projects; their faces stand beside the project's name, together with those that wait at their terminal or are connected. Projects with an agent at work come first, and those in which nobody worked are folded at the end.

- Point at a field, tap it, or go through a row with the arrow keys: it says when it was, how long agents were at work, and how many of them at once.
- An agent is at work from your prompt, or whatever starts its turn, to the end of that turn. One that falls silent in the middle counts until 15 minutes after its last sign. Time in which two agents work at once in a project counts once.
- A colour stands for the same number of minutes every day, so days can be compared. The field that is going on is measured by the part of it that is over.
- A day and a quarter of a day are those of your own clock: the page tells the server where each begins and ends. So a day on which the clock is changed has its 23 or 25 hours, and no hour is counted into the day beside it. The version map counts its days the same way.
- It is made from the log of events, so it goes back to before this page existed. In the API it is `GET /api/v1/heatmap`, for you and not for agents, which [stay in their own project](#every-agent-in-its-own-project). Asked without more, it counts equal steps back from an end (`until`); `edges` names every step, as the page does.

![Heatmap: one row per project, one field per quarter of a day for a week, with the agents that are there now](assets/screenshots/heatmap.png)

### Which AIPM runs where

The second view of the Heatmap page, **Versions**, has a row for each agent on each machine and a field for each of the last 28 days. The field says which AIPM that machine ran that day: the `aipm` command behind its hooks, and the files that command installed into the agent. A day without a sign from it stays empty.

![Versions: three agents on three machines over four weeks, two behind with what to run there](assets/screenshots/versions.png)

- **Four steps of colour:** up to date, files older than the command, older than the newest version, and so old that it says no version (a command from before 0.12).
- **Those that are behind come first,** the furthest at the top, each with what to run there: `go install …@vX.Y.Z` and `aipm install available`, to copy as one line.
- **Each row says** what it runs now, which projects run there and when it last gave a sign. Point at a field, tap it or use the arrow keys: it says what the machine ran that day, and on the day it was updated what it ran before.
- **Behind means that there is something to install.** A machine is compared with the newest published version that the server knows, as in [the notice to its sessions](#when-the-aipm-on-a-machine-is-behind).
- The record begins on the day the server first ran a version that keeps it, and goes back 90 days. A machine shows once one of its sessions has run. In the API it is `GET /api/v1/versions`, for you and not for agents.

## Rounds

Rounds is for coming back to several projects after a break. It has two parts.

**Catch-up.** The card on top of the home screen lists, per project that changed, the modules and phases finished, how long the agent worked and how long it waited on you, and the questions it asked. Projects where nothing happened are only counted. "I'm caught up" moves the marker; it is kept on the server, so your phone and your desktop agree.

**New since you looked.** A line of the catch-up opens the roadmap of that project with only what agents changed, each with what became of it: "not started → done, a new note", "new in the plan", "asked D3". **N**, or the button in the bar at the bottom, goes from one to the next, also into another plan of the project. What an agent changes while you look comes once more. After the last one N says "I'm caught up", for this project alone (the others keep their news), and goes on to the next project with something new. What you did yourself is no news. In the roadmap this is the filter **New**, and in the API `GET /api/v1/projects/{project}/news`.

**The round.** Everything that needs you, in this order: questions that block an agent (oldest first), questions that do not block, [work that waits on you](#work-that-waits-on-you) without a question, [todos on which an agent answered you](#todos), agents waiting for you in a terminal, agents that stopped with an unfinished plan, and work marked for review.

A todo an agent answered takes the keys of [the round of todos](#your-open-todos-one-at-a-time) below.

| Key | Does |
|---|---|
| 1 to 9 | Choose that option |
| Enter | Take the agent's recommendation; accept work in review |
| N | Send work in review back and say what is missing; add a note to the answer, write the answer when there are no options, reply about work that waits on you or to an agent that answered on a todo, or tell a stopped agent what to do |
| C | Close the question: you answered it in the chat |
| X | Close the question: it needs no answer any more |
| S | Snooze the question for an hour; it comes back by itself |
| Right arrow, left arrow | Skip for now, go back |
| Z | Take the last answer back before it is sent |
| Esc | Leave; you get the summary if you did anything |

On a phone, swipe right to take the recommendation or accept, and left to skip; every key also has a button.

An answer goes straight into an agent's session, so it is not sent the instant you press the key: it waits four seconds, during which Z takes it back. Going on to the next answer, finishing or leaving sends it at once.

**Work in review.** A module or phase that an agent sets to `review` waits for your word. Accept it and it is done, with a note if you like. Send it back with what is missing, and it is not started again (nobody works on it until the agent takes it up), with your words on it until then. The agent gets either as a message. The same two buttons stand on its row in the roadmap. An agent cannot accept its own work this way; it can still set the status itself.

**Asked before.** When an agent asks what you answered before in the same project, in nearly the same words and with the same numbers, the question says so: which one, when, and what you said. "Same answer" (in the rounds) sends it again, with the four seconds to take it back; "Use it again" (on the card) fills it in, after what you have written already. Only what you answered on the board counts, not what an agent wrote down from its chat or what a standing answer said. The agent is told as well when it asks: if your answer was meant for this too, it closes the question itself. Nothing is answered for you.

**Not acknowledged.** An agent acknowledges what you said once it has acted on it. If it does not, it gets one reminder after 15 minutes. If it then works on for half an hour or more since your words arrived, or has ended its turn by then, Home lists it under "Not acknowledged", and so does the delivery trail: **Send again** delivers your words once more, **Let it be** takes it off the list.

**Standing answers.** For a project whose routine questions you would answer with the agent's recommendation anyway, set a standing answer in the project menu (⋯): at once, or after 10 or 30 minutes, 1 or 4 hours. A question that does not block work and has exactly one recommended option then gets that option if you have not answered in time. Questions that block work, questions you snoozed and questions without a recommendation always wait for you. An open question says when the rule will take it; every such answer is marked "answered by your standing answer" on the question, in the catch-up and in the audit log, and the agent is told you did not type it. Only you can set or change the rule.

### Your open todos, one at a time

Agents leave todos for you in many projects, and most of them are small questions. **Your todos** beside "Start rounds" (or T on home) goes through every open todo for you, in all projects, as one more round. "Go through them" on a project's Todos tab does it for that project alone.

First come the todos on which an agent answered you, then what several projects ask for, then what is due within two weeks, then the rest, project by project, oldest first. When several projects ask for the same thing, it is one card that names them all: your answer goes to each project that is ticked. AIPM compares the titles for that; untick a project that means something else.

| Key | Does |
|---|---|
| 1 | **Go ahead**: closes the todo, and its agent gets "Go ahead." |
| 2 | **Don't**: closes the todo, and its agent gets "Don't do it." |
| D | Done: ticks it off |
| S | Later: leaves it out of the rounds for a week. It stays open in the list, which says when it is back; an agent's answer brings it back at once |
| X | Not needed any more |
| N | Reply. It stays open, and is out of this round until an agent answers or a week has passed |

Words you wrote go along with the button you press. Skip, back, Z and Esc work as in every round.

## Todos

Each project has a todo list, in its Todos tab. Its main copy is a plain file, `TODO.md` at the project's root: the agents keep it and commit it like any other file, so the list is in your repository and outlives anything AIPM stores. The board mirrors it, where you see it live, add to it and tick things off.

- **Every todo is for someone**: you (`human`), the agents (`ai`), the `system`, or any other short name such as `qa`. The list is grouped that way, yours first.
- **Todos can recur**: every day, every 2 weeks, every 3 months. Ticking a recurring todo off does not finish it; it rests ("done for now, back Nov 25, in 6d") and is due again by itself.
- **Dates**: every row says when the todo was added and by whom, how long it has been waiting, when it is due ("due Nov 23, in 4d", or how long it is overdue), and once it is done, when and by whom. Point at a date for the exact time. `aipm todo` says the same.
- **Metadata**: free key and value pairs on a todo, for example `file=db/migrate.go`, `priority=high`, a link. Plus details as markdown, an optional due date, and the plan item it belongs to.
- **Named like everything else**: a title with its code beside it, "Update the dependencies (T3)".
- **A tick by mistake is taken back.** A todo that you tick off or close leaves the list, so a notice says which one it was and offers **Undo**; its row, under All or "Done for now", keeps an Undo of its own for ten minutes. Undo puts the todo back exactly as it was: with the day it was due, without the round that a chore would otherwise count, and still put off if it was. Opening it again by hand does none of that. What the tick told the agents is withdrawn if they have not read it; if they have, one line tells them that it was taken back. Over the API: `POST /api/v1/todos/{todo}/undo`, for who ticked it, until the todo's `undo_until`.
- **A long list is narrowed down.** From eight todos on, the tab has a field that finds words in the title, the code, the details, the metadata and what was said about a todo, and three choices: who it is for, which to show (late, with a day, put off, answered by an agent, coming back) and in which order. A click on a value of the metadata, such as a file, shows the todos that have it. All that is chosen has to hold at once, the tab says how many of the list it shows, and it stands in the address of the page: a view can be kept as a bookmark and is still there after a reload. Sections fold away, and one with more than fifty rows shows the rest when asked.

Agents keep the file, so they tick off your todos too once they are done: you said so in the chat, or the agent can see it is ("Put the staging key in .env", and the key is there). The board says who ticked each one off. A few rules keep the list yours:

- What you ticked off, only you open again. An agent can reopen only what an agent ticked off.
- A todo for you stays yours: an agent cannot give it to someone else.
- A todo you wrote for yourself keeps your words: an agent can tick it off, but cannot reword or remove it. What an agent asked of you, it can reword or withdraw.

**Answers beyond the tick.** Every todo has **Reply** and **Not needed** beside Edit:

| You | The agent gets |
|---|---|
| Reply | Your words, naming the todo: 'The human replied about their todo "Order a larger machine" (T5) … Which size do you mean?'. The todo stays open |
| Reply, then "Send and tick off" | Your words with the tick |
| Not needed, with or without why | That the todo is closed as not needed any more: it does not do it and stops waiting for it. A recurring todo stops coming back |

When a module or phase waits on the todo, the message names it, as for a tick. The agent answers on the todo (`aipm todo reply T5 "the 64 GB one"`, or the `todo_update` tool with action `reply`). The exchange shows under the todo as speech bubbles, yours on the right, and the card says "Claude answered" until you write again or the todo is done. Under each of your replies stands what became of it: that it waits for an agent, that it was delivered and to which session, or that the agent acknowledged it, with the line the agent said it did with it (`delivery` on a reply in the API). One that an agent went on without acknowledging is listed on Home with the other answers that got no reaction. Until then the todo is also under "Needs you" on Home and in the rounds, with the same answers, and a browser that may send you notifications tells you. An agent's words are shown as text, never as markup, and are pushed into no other session. Agents close a todo as not needed with `aipm todo done T5 --not-needed -m "why"`; a todo for you that you closed, only you open again.

### TODO.md and the board

```markdown
# TODO

## For the human

- [ ] Put the staging key in .env (T2)
  Why: the deploy to staging stops at the login, and only you have the key.

## For agents

- [ ] Make CI faster (T4, due 2026-12-20)
  It takes 20 minutes. Indented lines are notes.
  - file=ci.yml
- [ ] Update the dependencies (T5, every week)
- [x] Write the guide (T6)
```

A line with a box is a todo; all other text in the file is left alone and stays in the file. The headings say who the todos below them are for. The brackets at the end hold the todo's code, which AIPM writes there, and whatever else applies: `every week`, `every 3 days`, `due 2026-12-20`, `for qa`, and `not needed` on a crossed box for a todo closed as not needed any more. Indented lines are notes, and bullets such as `file=ci.yml` are metadata.

`aipm todo sync`, run in the project (agents: the `todo_sync` tool), brings the two together:

| What happened | What the sync does |
|---|---|
| A line is new, reworded, crossed or opened again in the file | The board follows. A new todo's code is written behind its line |
| You added a todo on the board | It is added to the file |
| You ticked a todo off on the board | Its box is crossed in the file |
| You closed a todo as not needed on the board | Its box is crossed and `not needed` added to its brackets: `- [x] Title (T5, not needed)`. A line crossed out like that closes the todo on the board |
| You reworded or removed a todo on the board | The board keeps your version, and the agent is told which line to change. AIPM never rewrites or deletes words in the file |
| A line was taken out of the file | The todo stays on the board until it is removed there, and the agent is told so |
| AIPM lost its data, or you start with a new server | The board is filled from the file again, with the same codes |
| There is no `TODO.md` yet | It is written from the board |
| A new or changed line of an agent is not in [the format for todos](#a-format-for-what-agents-write) | The list is refused as a whole and every such line is named. Nothing changes on the board or in the file until they fit. Lines that are ticked off are not looked at |

The instructions that AIPM installs tell agents to change the file first, to sync when they join a project, after every change and before they stop, and to commit the file. Agents with instructions from before version 0.2.0 keep their todos in AIPM only, and agents with instructions from before 0.6.0 think your todos are not theirs to tick off: run `aipm install claude` or `aipm install codex` once more on each machine after the update.

Every line with a box is sent to the AIPM server as it is. Personal data and credentials do not belong in one.

Notes may be several short paragraphs and a list: indent them all below the todo, with empty lines between them. They reach the board as they are written and are drawn there as paragraphs and a list.

The board's list is also there on the command line:

```bash
aipm todo                                         # what is to be done, grouped by who it is for
aipm todo sync                                    # mirror TODO.md, and get what happened on the board
aipm todo add "Put the staging key in .env" --for human --why "The deploy to staging stops at the login, and only you have the key."
                                                  # on the board; the next sync writes it into TODO.md
aipm todo done T5                                 # a recurring one rests and comes back
aipm todo done T6 --not-needed -m "covered by the changelog"   # closed as not needed, with why
aipm todo reply T7 "the 64 GB one"                # answer the human on a todo
aipm todo sync -f todos.json --prune              # for scripts: {"todos":[{"ref":"key","title":"..."}]}
```

## Up next

An agent finishes a piece of work and stops. Until you come back and type the next instruction, nothing happens. Up next lets you write the next steps down once and walk away.

Every project has a short list, on its Sessions tab. Add instructions in your own words, in the order you want them done ("write the tests", "then update the docs", "then open a draft pull request"). The note box has a "Queue it for later" button for the same thing.

- The moment the agent finishes its turn and would stop, it gets the first instruction and simply continues. When it stops again, it gets the next one.
- If the agent is already idle when you add an instruction and AIPM can wake it (its waiter is parked, or it is a Codex session on this machine), it gets it at once. An idle session nothing can wake gets it when it next finishes a turn, and the list says so.
- You can reword, reorder, remove and pause at any time. What was handed over is listed under "Messages to the agent" with its delivery trail.

The list is held back while a blocking question is open (the agent gets your answer first), while an earlier message is still on its way or another session is in the middle of a turn (one thing at a time), while you paused it, and while no agent session is open (nothing is started behind your back; use Wake).

Only your words are sent, exactly as written. Agents can read the list but not add to it, and it stops by itself when it is empty.

## Send-off

Rounds is for coming back. Send-off is for leaving: before a meeting or the night, one pass over every project so that no agent sits idle until you are back.

Each project gets one row, problems first, in its own colours. The row says what happens to its agent as of now, for how long it has been so, and offers exactly one fix:

| The row says | What it means | The fix |
|---|---|---|
| Stuck on your answer | a question that blocks the agent is open | the question opens in the row and is answered there |
| Waiting in its terminal | the agent asks for something only its terminal can give | none here |
| Paused | Up next is paused, so nothing goes out | Resume |
| Nobody home | no agent session is open | Wake, with the usual confirmation (when the last session can be resumed on this machine) |
| Stops when this turn ends | the agent works, but nothing is lined up | tick it |
| Idle now | the agent is idle | tick it |
| Keeps working | instructions are lined up | none needed |
| Plan finished | nothing is left and nothing is lined up | none |

Below the rows, one box: "What should they do while you are away?". The button says how many projects get it and how many get it at once ("Line it up in 3 projects (1 gets it now)"), and each ticked row says what it would do ("Gets it when this turn ends"). Under the box, up to six of your own earlier instructions are offered as chips, most used first; a tap copies one into the box and sends nothing. Tick "Start the catch-up from now" and the catch-up you see when you return covers exactly the time you were away.

After the button, one line per project says what happened: handed over now, lined up for when the turn ends, lined up behind others, or held and why.

What is sent is only what is in the box when you press the button, and it becomes an ordinary Up next entry in each project: the same holds, the same hand-over, the same delivery trail and audit records. Nothing is scheduled, nothing repeats, and nothing is woken without its own click. It is all or nothing: if one project cannot take the instruction (its list is full, say), nothing is lined up anywhere. The outlook is a snapshot, not a promise.

## For agents and integrations

- REST API under `/api/v1`. The contract is `api/openapi.yaml`, served at `/api/openapi.yaml` and readable at `/api/docs`.
- Live events as server-sent events at `/api/v1/events/stream`.
- MCP: `aipm mcp` on stdio (started by the agent in the project directory), and streamable HTTP at `/mcp` for agents elsewhere.
- Hooks call `aipm hook <agent>`, which forwards the hook payload to the server and does what it answers. If the server is down, hooks stay silent.

Agents identify their session with the `X-AIPM-Session` header (`<agent>:<native id>`, for example `claude:3f2a9c1e-5b7d`); the CLI and the MCP server set it from the agent's environment. The header names a session and nothing else: it never makes a caller the human, and a value that is not a session id (`human`, `system`, something that reads like a command-line flag) is refused with an error that says what a session id looks like.

Every agent [stays in its own project](#every-agent-in-its-own-project), the one of its session. Where the server does not know the session, the `X-AIPM-Home` header says it: the id or handle of the project, or the folder as `user@host:/path`. The CLI and the MCP server send it by themselves; a script of your own has to. Anything of another project is refused with 403 and the code `other_project`; a request that says neither with `home_unknown`.

## Safety

- Without remote mode the server listens on `127.0.0.1` only. It refuses requests with a foreign `Host` or `Origin`, so a web page cannot drive it.
- In remote mode every API and MCP request needs credentials; looking like the web UI is not enough. See [What protects it](#what-protects-it).
- Letting machines and browsers in, writing house rules, answering decisions, sending notes, lining up instructions (one project at a time or in a send-off), deleting projects and waking sessions are human-only: they need the web UI (signed in, in remote mode) or the admin token. Only the human's words are ever pushed into an agent session.
- Logins for databases and servers come from [the Vault](#the-vault-temporary-access-for-agents), a program of its own: AIPM neither keeps them nor can it read them.
- Agents stay in their own project unless you allow work across projects. See [Every agent in its own project](#every-agent-in-its-own-project).
- Text supplied by agents is rendered sanitized.
- The plugin tells every agent by default to keep personal data and credentials out of what it sends, and to say where a secret is kept instead. That is an instruction, not a filter: AIPM does not search what arrives.
- Tokens, the secrets of requests and sign-in links, the admin token and session cookies are never written to the audit log. Who asked, from where, and what you answered is.

## Audit log

Everything is written to `logs/audit-YYYYMMDD.jsonl` in the directory the server was started from: every API and MCP request with its body, every hook call and reply, every event, and your own answers. Of a hook call only what AIPM uses is sent and logged (which event, which session, which directory): never your prompts, the agent's replies or the output of its commands. Files are JSON lines, one per day, kept for 7 days.

```bash
tail -f logs/audit-$(date +%Y%m%d).jsonl     # follow today's log

# in a copy of the repository
make audit          # follow today's log
make audit-human    # what you answered and wrote today
make audit-errors   # failed requests
```

The `aipm` command itself prints for humans: sections, status icons and colour on a terminal, in the help, the errors and every command, and the same text without colour when captured. `NO_COLOR` switches the colour off; `AIPM_COLOR=always` or `never` decides it whatever the output goes to. `aipm status --json` prints the same data for machines, and JSON, hooks and MCP tools never carry colour codes.

## Development

Requirements: Go 1.26.12 or newer (an older one, from 1.21 on, fetches it by itself), Node 22.12 or newer, a C compiler for `make test` (Go's race detector needs one), and Google Chrome for the browser tests. `make status` and `make audit` use `jq`. Firefox (with `geckodriver`) and Safari run the same tests on request.

```bash
make deps     # Go modules and web dependencies
make gen      # regenerate code from api/openapi.yaml
make test     # Go tests (race detector) and web unit tests
make e2e      # real-browser tests against bin/aipm, desktop and phone, in Chrome
make e2e-firefox   # the same in Firefox (needs geckodriver: brew install geckodriver), also on another machine: see e2e/run.sh
make e2e-safari    # the same in Safari (switch on Safari > Settings > Developer > Allow remote automation once)
make check    # go vet, make test and make e2e
make e2e-live URL=https://aipm.example.com   # an installed server through its real address; run it on the server's machine
make dev      # server plus Vite dev server with hot reload
make screenshots   # retake the pictures in this README from a demo server
```

| Path | Contents |
|---|---|
| `api/` | OpenAPI contract and codegen config |
| `cmd/aipm/` | Binary entry point |
| `internal/core/` | Storage and all business rules |
| `internal/httpapi/` | REST handlers, live stream, request guard, embedded UI |
| `internal/cli/` | Commands, hook pipe, MCP server, installer |
| `internal/integrations/` | Files installed into agents |
| `internal/audit/` | Audit log |
| `internal/vault/`, `internal/vaultapi/` | The Vault: its rules and drivers, and its own API (`api/vault.yaml`) |
| `internal/vaultlink/` | What AIPM says to a vault |
| `web/` | React UI (UI SDK, Tailwind) |
| `e2e/` | Real-browser tests: `run.sh` against a fresh server, `vault.sh` for the Vault with a passkey in software, `live.sh` against an installed one; agent-browser for Chrome, `wd.mjs` (WebDriver) for Firefox and Safari |
| `scripts/` | Helper scripts (the version, the third-party notices, the README screenshots) |
| `assets/` | Pictures used in this README |

### Contributing

Issues and pull requests are welcome. AIPM is developed in a private repository; its public part is copied here after every change, and versions are tagged. A change you propose is therefore taken over by hand and comes back with one of the next commits.

What every change needs:

- **A test that fails first.** Go tests sit next to the code, web tests under `web/src`, browser tests in `e2e/run.sh`. `make test` and `make e2e` must pass.
- **The contract first.** Change `api/openapi.yaml`, run `make gen`, then write the code. The UI, the commands, the MCP tools and the hooks use the same service layer.
- **A phone.** Every screen works at 360 to 430 px wide without sideways scrolling, with tap targets of at least 44 px.
- **Names before codes.** People read "Billing webhooks (M20)", never only "M20".
- **Only the human's words go into agent sessions.** What agents write is shown, never passed on as an instruction.
- **One binary.** Nothing is needed at run time besides `aipm`. The built web UI in `internal/webui/dist` is renewed with every copy; leave it out of a pull request.

## Status

Working and tested: the server, the web UI, the CLI, the MCP tools, the Claude Code plugin, the Codex integration, the Antigravity plugin, the push-back ladder, rounds, standing answers, up next, send-off, todos, the in-app docs, remote mode with TLS, and pairing. The agents were verified against their real CLIs (Claude Code 2.1.328; Codex 0.170 headless and 0.169 in its interactive terminal; Antigravity's `agy` 1.6.3 headless, where a session reported, its tools worked from the plugin's folder, an answer arrived with the next message and a note at the next step).

Tests: Go suites for every package, web unit tests, and more than a thousand checks in a real browser on desktop and phone (`make check`), passing in Chrome, and in Firefox 160 on Windows.

Not done yet:

- **The Vault**: its page was not tried in Safari.
- **Background service on Linux**: the systemd user unit is generated and tested as text, but has not been started on a real Linux machine.
- **Safari**: `make e2e-safari` is ready but has not been run; it needs Allow remote automation switched on in Safari once.
- **Windows**: Claude Code and Codex were not tried there; see [On Windows](#on-windows).
- **Antigravity's IDE**: it reads the same plugin as `agy`, but only `agy` was tried.

## Licence

[MIT](LICENSE). The binary contains other people's open-source work; their licences are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
