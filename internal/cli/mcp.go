package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/client"
	"github.com/7c/aipm/internal/core"
)

// Instructions is what an agent is told when the AIPM tools are connected. The opening
// stands on its own because some agents only keep the beginning.
const Instructions = `AIPM is the human's live board for agent work: they follow every project and answer your questions there. ` +
	core.KeepPrivate + ` Keep the board current. When you make or follow a multi-step plan, upload it with plan_submit (modules and phases, each with a short ref and a real human title), ` +
	`call item_update whenever you start or finish a module or phase, and ask the human with decision_ask instead of stopping silently.

Rules:
- Personal data means names of people, contact details, ID and account numbers, and anything about someone's health, money or private life. Credentials means passwords, tokens, keys, cookies, and addresses with a password in them. Say what kind of thing it is and where it is kept instead ("the staging key in .env"). When you need a secret from the human, ask them to put it in a file or a secret store, never to type it into an answer. If something slipped in, correct it and tell the human.
- Call status first when you join or resume a project: it has the plan and what waits on whom.
- Give project_open the project's stacks: the one to three dominant things it is built with (go, react).
- Registering writes AIPM.conf at the project root, without secrets: commit it, so it is found after its folder moves. If status says a project that moved is not registered, call project_open with project set to its handle; for a copy that is its own project, with new set to true. project_rename changes its name.
- Every module and phase needs a title a human understands, for example ref "M20" with title "Billing webhooks": bare codes are rejected. To the human, name things by title with the ref beside it ("Billing webhooks (M20)"), never by ref alone.
- The human's answers and notes reach your session on their own when the AIPM hooks are installed; otherwise call inbox_wait after asking. Acknowledge with inbox_ack once you acted on a message.
- When the human answers an open question in the chat instead, call decision_close at once with what they said (only what they really said); with not_needed when nobody needs the answer. To change an open question, revise it (decision_ask with revise and what_changed): never close it and ask anew.
- Report honestly: mark an item blocked or waiting_decision when that is true, done only when it is finished.
- One place for each thing you need of the human: decision_ask for what they choose or answer, also a yes or no; a todo for the human only for what only they can do (sign in, pay, send a file); the note of a module or phase says where the work stands and names that decision or todo, and asks nothing itself.
- Todos and questions have a format; what does not fit is refused: a todo's title at most 140 characters, its notes 1,200; a question 200, its background 2,000; short paragraphs or a list. More goes into a file of the project, which you name. A todo for the human says why: its notes begin with "Why:", why it is theirs and what waits on it.
- A security problem new to the makers of a third party's package, service or image goes to security_report; only the human reads it.
- What would improve a skill, tool, service or server for later work, not about this project, goes to feedback_add.
- The main copy of the project's todo list is TODO.md at its root, not AIPM: the board mirrors it. Write what is to be done later there, one line each ("- [ ] Make CI faster") under "## For the human", "## For agents" or "## For the system", with notes indented below and, in brackets, its rhythm or due date ("(every week)", "(due 2026-12-20)"). Cross the box ("- [x]") when it is done, a todo for the human too. Then call todo_sync without a list: it mirrors the file, writes each new todo's code behind it ("(T5)": leave it there), adds what changed on the board, and says what is left to you.
- Call todo_sync when you join a project, after every change of TODO.md, and before you stop; commit it with your work. What the human ticked off, only they reopen.`

// todoShape and questionShape say the format on every tool that writes a todo or a question:
// what does not fit is refused, so an agent is to know it before it writes.
var (
	todoShape     = " The format for todos, and what does not fit is refused: " + core.TodoFormat() + "."
	questionShape = " The format for questions, and what does not fit is refused: " + core.QuestionFormat() + "."
)

// noPrivate closes the description of every tool that takes words of the agent's own: a
// subagent may see the tools and not the instructions.
const noPrivate = " No personal data or credentials in it."

// mcpWording rewrites CLI hints into tool terms.
var mcpWording = strings.NewReplacer(
	"work in its folder, or open it first with `aipm project --location` and its place", "open it first with project_open and its location",
	"run `aipm project` to register it", "call the project_open tool to register it",
	"`aipm project --project <handle>`", "project_open with project set to that handle",
	"`aipm project --new`", "project_open with new set to true",
	"use `aipm project rename \"New name\"`", "call project_rename",
	"--project (claim this directory for an existing project) or --new (a new project)",
	"project (an existing project) or new (a new project)",
	"(run `aipm project`)", "(call project_open)",
	"(run `aipm project`, or", "(call project_open, or",
	"Run `aipm wait` (in the background if you can) to be told when the answer arrives.",
	"The answer reaches your session on its own when the AIPM hooks are installed; otherwise call inbox_wait.",
	"Report progress with: aipm item <path> in_progress|done -m \"note\"", "Report progress with the item_update tool.",
	"(or run: aipm ack ", "(ids: ",
	"To remove todos on purpose: aipm todo rm <code>...", "To remove todos on purpose, call todo_update with action remove.",
	"; aipm status lists the open ones", "; the status tool lists the open ones",
	"with `aipm close <code> --not-needed`", "with decision_close and not_needed",
	"or close the question with --not-needed", "or close the question with not_needed",
	"with `aipm todo rm <code>`", "with todo_update (action remove)",
	"with `aipm todo done <code>`", "with todo_update (action done)",
	"ask it with `aipm ask \"...\" --option key=\"...\" --recommend key`", "ask it with decision_ask",
	"then take the todo back with `aipm todo done ", "then take the todo back: todo_update with action not_needed, todo ",
	" --not-needed -m \"asked as a decision\"`.", ".",
	"revise it under its code: aipm ask --revise ", "revise it under its code: decision_ask with what_changed and revise set to ",
	"shorten a todo in TODO.md, then aipm todo sync", "shorten a todo in TODO.md, then call todo_sync",
	"reword it under its code: aipm todo edit ", "reword it under its code: todo_update with action edit, todo ",
	" --why \"...\" --note \"...\" (or change its line in TODO.md, then aipm todo sync)", ", with title, why or note (or change its line in TODO.md, then call todo_sync)",
	" --title \"...\" --note \"...\" (or change its line in TODO.md, then aipm todo sync)", ", with title or note (or change its line in TODO.md, then call todo_sync)",
	"revise a question under its code: aipm ask --revise ", "revise a question under its code: decision_ask with what_changed, the new context and revise set to ",
	" --changed \"shorter\" with the new --context", "",
	" --changed \"what is different\" with the new question, --context or --option", ", with the new question, context or options",
	"In full: `aipm rules`", "In full: the house_rules tool",
	"`aipm rules sync` in a project", "house_rules (action sync) in a project",
	"Write them: `aipm rules sync`", "Write them with house_rules (action sync)",
	"Write them again: `aipm rules sync`", "Write them again with house_rules (action sync)",
	"Take them out: `aipm rules sync`", "Take them out with house_rules (action sync)",
)

type mcpTools struct {
	env     Env
	started time.Time

	mu      sync.Mutex
	session string
	cwds    map[string]string // where each Antigravity conversation works
	opened  map[string]string // the project each session opened with these tools
}

// agConversation names the calling conversation in the _meta of Antigravity's tool calls.
const agConversation = "antigravity.google/conversation_id"

// antigravity works out, for one tool call, which conversation makes it and where that
// conversation works. Antigravity starts one MCP process for all its conversations, in the
// plugin's folder, and names the conversation in each call. Where it works is what its hooks
// told the server; failing that the client's first root; never the plugin's folder.
func (m *mcpTools) antigravity(ctx context.Context, req *mcp.CallToolRequest) (sid, cwd string) {
	if req != nil && req.Params != nil {
		if id, _ := req.Params.Meta[agConversation].(string); strings.TrimSpace(id) != "" {
			sid = "antigravity:" + strings.TrimSpace(id)
		}
	}
	m.mu.Lock()
	cwd = m.cwds[sid]
	m.mu.Unlock()
	if cwd != "" {
		return sid, cwd
	}
	if sid != "" {
		// Asked as the conversation itself: the folder of the plugin is no place it works in.
		env, getenv := m.env, m.env.Getenv
		env.NoCwd = true
		env.Getenv = func(k string) string {
			if k == "AIPM_SESSION" {
				return sid
			}
			return getenv(k)
		}
		var sessions []gen.Session
		if newApp(env).c.Do(ctx, "GET", "/api/v1/sessions", nil, &sessions) == nil {
			for _, s := range sessions {
				if s.Id == sid {
					cwd = s.Cwd
				}
			}
		}
	}
	if cwd == "" && req != nil && req.Session != nil {
		rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if res, err := req.Session.ListRoots(rctx, nil); err == nil {
			for _, r := range res.Roots {
				if dir := newApp(m.env).folderSaid(r.URI); strings.HasPrefix(r.URI, "file:") && filepath.IsAbs(dir) {
					cwd = dir
					break
				}
			}
		}
	}
	if sid != "" && cwd != "" {
		m.mu.Lock()
		if m.cwds == nil {
			m.cwds = map[string]string{}
		}
		m.cwds[sid] = cwd
		m.mu.Unlock()
	}
	return sid, cwd
}

// waitSeconds is how long inbox_wait waits when asked for the given seconds (0: the default).
// Antigravity cuts a tool call off after 3 minutes, so there a wait ends before that.
func waitSeconds(agent string, asked int) int {
	def, most := 240, 540
	if agent == "antigravity" {
		def, most = 150, 170
	}
	switch {
	case asked <= 0:
		return def
	case asked > most:
		return most
	}
	return asked
}

// findSession works out which agent session these tools belong to when the agent gave no
// session id (Codex does not). The hooks have registered the session; it is the one of the
// same agent, in this directory, that started closest to when these tools were started.
func (m *mcpTools) findSession() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.session != "" || m.env.Agent == "" || m.env.NoCwd {
		return m.session
	}
	a := newApp(m.env)
	var sessions []gen.Session
	if a.c.Do(context.Background(), "GET", "/api/v1/sessions", nil, &sessions) != nil {
		return ""
	}
	root := filepath.ToSlash(ProjectRoot(a.Cwd)) // as the server keeps it, on Windows too
	var best *gen.Session
	gap := func(s *gen.Session) time.Duration { return s.StartedAt.Sub(m.started).Abs() }
	for i := range sessions {
		s := &sessions[i]
		inside := s.Cwd == root || strings.HasPrefix(s.Cwd, root+"/")
		if string(s.Agent) != m.env.Agent || !inside {
			continue
		}
		if best == nil || gap(s) < gap(best) {
			best = s
		}
	}
	if best != nil {
		m.session = best.Id
	}
	return m.session
}

// run executes one CLI operation in-process and turns its output into a tool result.
func (m *mcpTools) run(ctx context.Context, req *mcp.CallToolRequest, fn func(a *app) error) (*mcp.CallToolResult, any, error) {
	var out, errb bytes.Buffer
	env := m.env
	getenv, sid := env.Getenv, ""
	switch {
	case getenv == nil:
		getenv = os.Getenv
	case env.Agent == "antigravity":
		sid, env.Cwd = m.antigravity(ctx, req)
		env.NoCwd = env.Cwd == ""
	case SessionFromEnv(getenv) == "":
		sid = m.findSession()
	}
	env.Getenv = func(k string) string {
		switch {
		case k == "AIPM_COLOR":
			return "never" // an agent reads this, even if the shell it runs in asks for colour
		case k == "AIPM_SESSION" && sid != "":
			return sid
		}
		return getenv(k)
	}
	env.Stdout, env.Stderr, env.Stdin = &out, &errb, strings.NewReader("")
	if env.Via == "" {
		env.Via = "mcp"
	}
	m.mu.Lock()
	env.Opened = m.opened[sid]
	m.mu.Unlock()
	a := newApp(env)
	err := fn(a)
	if a.Opened != env.Opened {
		m.mu.Lock()
		if m.opened == nil {
			m.opened = map[string]string{}
		}
		m.opened[sid] = a.Opened
		m.mu.Unlock()
	}
	text, isErr := strings.TrimSpace(out.String()), false
	var ue usageError
	var ee exitError
	switch {
	case err == nil, errors.As(err, &ee):
	case errors.As(err, &ue):
		text, isErr = "missing or invalid arguments", true
	default:
		text, isErr = err.Error(), true
	}
	if text == "" {
		text = "OK"
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: toolWording(text)}}, IsError: isErr}, nil, nil
}

// The marks around words that are given as they were stored. Nothing that is stored holds
// them: signs like these are taken out of every text before it is kept.
const keptOpen, keptClose = '\x02', '\x03'

// kept marks words that somebody wrote and that were stored, in what a command prints for the
// tools: the human's, or the text of an agent. They may name a command too, or hold a sentence
// that the program also says. What is put into the terms of the tools is what the program says
// itself; these words are not its own, and an agent that changes its text sends it back whole.
func (a *app) kept(words string) string {
	if !a.tools() || words == "" {
		return words
	}
	return string(keptOpen) + words + string(keptClose)
}

// inboxWords is what the inbox holds, as it is printed: for the tools with the human's own
// words kept as they wrote them.
func (a *app) inboxWords(inbox gen.Inbox) string {
	if !a.tools() || len(inbox.Messages) == 0 {
		return a.look().messages(inbox.Messages, inbox.Text)
	}
	parts := make([]string, 0, len(inbox.Messages))
	for _, m := range inbox.Messages {
		parts = append(parts, keptWhereItStands(m.Text, m.Body))
	}
	return strings.Join(parts, "\n\n")
}

// keptWhereItStands marks the human's words in the text that the server made around them, at
// the one place where it put them: they begin a line, or stand behind "Answer: " or
// "Comment: ", and they end one. Anywhere else the same letters are the program's own: a note
// that says "ack" is also in the hint that names the command for it.
func keptWhereItStands(text, words string) string {
	words = strings.TrimSpace(words)
	if words == "" {
		return text
	}
	for from := 0; from < len(text); {
		i := strings.Index(text[from:], words)
		if i < 0 {
			break
		}
		i += from
		end := i + len(words)
		begins := i == 0 || text[i-1] == '\n' || strings.HasSuffix(text[:i], "\nAnswer: ") || strings.HasSuffix(text[:i], "\nComment: ")
		if begins && (end == len(text) || text[end] == '\n') {
			return text[:i] + string(keptOpen) + words + string(keptClose) + text[end:]
		}
		from = i + 1
	}
	return text
}

// toolWording puts what a command printed into the terms of the tools, and leaves what is
// marked as kept. A mark that was cut off keeps everything behind it.
func toolWording(text string) string {
	reword := func(own string) string { return mcpWording.Replace(feedbackRun.ReplaceAllString(own, "")) }
	var out strings.Builder
	depth, from := 0, 0
	for i, r := range text {
		switch r {
		case keptOpen:
			if depth == 0 {
				out.WriteString(reword(text[from:i]))
			} else {
				out.WriteString(text[from:i])
			}
			depth, from = depth+1, i+1
		case keptClose:
			if depth > 0 {
				out.WriteString(text[from:i])
				depth--
			} else {
				out.WriteString(reword(text[from:i]))
			}
			from = i + 1
		}
	}
	if depth == 0 {
		out.WriteString(reword(text[from:]))
	} else {
		out.WriteString(text[from:])
	}
	return out.String()
}

// feedbackRun is the command that a text about feedback names beside the tool: whoever reads
// it through the tools has no use for it.
var feedbackRun = regexp.MustCompile(` \(or run: aipm feedback[^)]*\)`)

func projectFlags(project string) map[string][]string {
	flags := map[string][]string{}
	if strings.TrimSpace(project) != "" {
		flags["project"] = []string{strings.TrimSpace(project)}
	}
	return flags
}

const projectHelp = "Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."

type openIn struct {
	Name        string   `json:"name,omitempty" jsonschema:"Human name of the project; defaults to the directory name"`
	Stacks      []string `json:"stacks,omitempty" jsonschema:"The one to three dominant stacks the project is built with, such as go, typescript or react. Only what it is mainly made of: a few shell scripts in a Go project do not make it a shell project"`
	Description string   `json:"description,omitempty" jsonschema:"One line on what the project is"`
	Location    string   `json:"location,omitempty" jsonschema:"Where the project lives, as user@host:/abs/path. Leave out to use the current directory"`
	Project     string   `json:"project,omitempty" jsonschema:"Claim this directory for an existing project, by its handle such as 0x995: for a project that moved here. Leave out normally: the directory's AIPM.conf says which project it is"`
	New         bool     `json:"new,omitempty" jsonschema:"Register this directory as a new project even though its AIPM.conf names another one: for a copy that should be a project of its own"`
}

type renameIn struct {
	Name    string `json:"name" jsonschema:"The new name: what the human would call the project, on one line and at most 80 characters"`
	Project string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type statusIn struct {
	Project string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type phaseIn struct {
	Ref     string `json:"ref" jsonschema:"Short ref unique within the module, for example P1"`
	Title   string `json:"title" jsonschema:"Human title, for example Retry logic. Must not be a bare code"`
	Summary string `json:"summary,omitempty" jsonschema:"One plain line on what this phase delivers"`
	Status  string `json:"status,omitempty" jsonschema:"todo (default), in_progress, waiting_decision, blocked, review, done or skipped"`
}

type moduleIn struct {
	Ref     string    `json:"ref" jsonschema:"Short ref unique within the plan, for example M1"`
	Title   string    `json:"title" jsonschema:"Human title, for example Billing webhooks. Must not be a bare code"`
	Summary string    `json:"summary,omitempty" jsonschema:"One plain line on what this module delivers"`
	Status  string    `json:"status,omitempty" jsonschema:"todo (default), in_progress, waiting_decision, blocked, review, done or skipped"`
	Phases  []phaseIn `json:"phases,omitempty" jsonschema:"Ordered phases of the module"`
}

type planIn struct {
	Title    string     `json:"title" jsonschema:"Human title of the plan"`
	Goal     string     `json:"goal,omitempty" jsonschema:"One or two plain sentences on what the plan achieves"`
	Document string     `json:"document,omitempty" jsonschema:"The full plan as markdown, shown to the human"`
	Modules  []moduleIn `json:"modules,omitempty" jsonschema:"Ordered modules of the plan"`
	Revise   string     `json:"revise,omitempty" jsonschema:"Code of an existing plan to update in place, for example PL1. Leave out to create a new plan"`
	Project  string     `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type itemIn struct {
	Item    string `json:"item" jsonschema:"Path of the module or phase, for example M2 or M2/P1"`
	Status  string `json:"status,omitempty" jsonschema:"todo, in_progress, waiting_decision, blocked, review, done or skipped"`
	Note    string `json:"note,omitempty" jsonschema:"One line the human reads: what was done, what is blocking, what is next"`
	Plan    string `json:"plan,omitempty" jsonschema:"Plan code when the project has several plans; defaults to the active plan"`
	Project string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type planArchiveIn struct {
	Plan    string `json:"plan" jsonschema:"Code of the plan, for example PL1"`
	Action  string `json:"action" jsonschema:"archive: it is finished and no longer relevant; keep: it is still relevant, ask again in 14 days; restore: bring an archived plan back"`
	Project string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type optionIn struct {
	Key         string `json:"key" jsonschema:"Short key for the option, for example drop"`
	Label       string `json:"label" jsonschema:"What the human sees on the button"`
	Description string `json:"description,omitempty" jsonschema:"What choosing it means"`
}

type askIn struct {
	Question  string     `json:"question,omitempty" jsonschema:"The question, complete on its own. With revise it may be left out to keep the question as it reads"`
	Revise    string     `json:"revise,omitempty" jsonschema:"Code of an open question of yours, such as D4, to replace by its next version instead of asking a new one. Give only what changes: question, context or options"`
	Changed   string     `json:"what_changed,omitempty" jsonschema:"With revise: one or two sentences for the human on what is different, and how it answers what they asked"`
	Context   string     `json:"context,omitempty" jsonschema:"Background the human needs to decide, as markdown"`
	Options   []optionIn `json:"options,omitempty" jsonschema:"Choices to offer; leave out for a free-text answer"`
	Recommend string     `json:"recommend,omitempty" jsonschema:"Key of the option you recommend"`
	Item      string     `json:"item,omitempty" jsonschema:"Path of the module or phase this blocks, for example M2; it is shown as waiting on the human"`
	Plan      string     `json:"plan,omitempty" jsonschema:"Plan code when the item is in another plan than the active one"`
	NoText    bool       `json:"no_text,omitempty" jsonschema:"Set true to accept only the listed options"`
	// NonBlocking marks a question the agent can keep working without.
	NonBlocking bool   `json:"non_blocking,omitempty" jsonschema:"Set true when you can keep working without the answer. With a recommendation, the human's standing answer for the project (if they set one) may answer it for them."`
	Project     string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type pictureIn struct {
	Picture string `json:"picture" jsonschema:"The id of the picture, as the message names it, for example pic_4k2m9x7q1w3e"`
}

type closeIn struct {
	Decision  string `json:"decision" jsonschema:"The code of the question, for example D4"`
	Answer    string `json:"answer,omitempty" jsonschema:"What the human said in the chat, in their words: the label of an option, or their own answer in a sentence"`
	Option    string `json:"option,omitempty" jsonschema:"Key of the option they chose, when answer carries something they added"`
	NotNeeded bool   `json:"not_needed,omitempty" jsonschema:"Set true instead of an answer when the question needs none any more"`
	Project   string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type vaultAskIn struct {
	Package string `json:"package" jsonschema:"What to ask for, as the vault tool names it, for example read-the-orders"`
	Hours   int    `json:"hours" jsonschema:"For how long, in hours: no longer than you need"`
	Reason  string `json:"reason" jsonschema:"What it is for, in one sentence. The human reads it when they decide"`
	Project string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type vaultEndIn struct {
	Access  string `json:"access" jsonschema:"The code of the access, for example V3"`
	Project string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type waitIn struct {
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"How long to wait, 1 to 540 seconds; default 240. In Antigravity, which stops a tool after 3 minutes, at most 170; default 150"`
	Project        string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type ackIn struct {
	IDs     []string `json:"ids" jsonschema:"Message ids to acknowledge, as given in the message text"`
	Reply   string   `json:"reply,omitempty" jsonschema:"One line for the human: what you did with the message, or why not. Shown beside their message on the board."`
	Project string   `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type activityIn struct {
	Text    string `json:"text" jsonschema:"One line on what you are doing right now"`
	Project string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type todoListIn struct {
	Owner   string `json:"owner,omitempty" jsonschema:"Only todos for this owner: human, ai, system or another name"`
	All     bool   `json:"all,omitempty" jsonschema:"Also list finished todos"`
	Project string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type stackPartIn struct {
	Name    string `json:"name" jsonschema:"What it is, such as node, Debian, or the library it came in through"`
	Version string `json:"version" jsonschema:"Its version, as exact as you know it"`
}

type securityReportIn struct {
	Title      string        `json:"title" jsonschema:"The finding in words, at most 140 characters"`
	Severity   string        `json:"severity" jsonschema:"critical (it can be used now and does great harm), high, medium, low, or info (worth knowing, no harm seen)"`
	Kind       string        `json:"kind" jsonschema:"What kind of thing it is about: package, service, image, tool or other"`
	Name       string        `json:"name" jsonschema:"Its name in its standard form, and nothing else: no version, no tag, no words around it. A package as its registry names it (lodash, @angular/core, github.com/gorilla/mux), an image as its repository without the tag (nginx, ghcr.io/owner/app), a service or a tool by the name its maker gives it"`
	Ecosystem  string        `json:"ecosystem,omitempty" jsonschema:"For a package, the registry it comes from: npm, pypi, go, cargo, maven, gem, nuget, composer, deb, rpm, apk, brew, github and the like, or generic for one that has no registry"`
	Version    string        `json:"version" jsonschema:"Its version, tag or digest, as exact as you know it; for a service without one, the day you saw it"`
	Stack      []stackPartIn `json:"stack" jsonschema:"The versions of what you saw it with, 1 to 12 parts, such as the runtime, the system and the library it came in through"`
	Details    string        `json:"details" jsonschema:"Markdown: what it is, how it shows, what it means. Short paragraphs or a list. One paragraph begins with New: and says where you looked and that its makers do not know it yet (their advisories and CVE records, their issues, their commits and builds that are not published yet), in 40 to 500 characters"`
	Advisories []string      `json:"advisories,omitempty" jsonschema:"If you found any: public addresses of advisories about something related that this finding goes beyond, such as a fix that does not hold. At most 8. A finding that an advisory already covers is not reported at all"`
	Links      []string      `json:"links,omitempty" jsonschema:"If there are any: public addresses of the thing itself, such as its page in the registry, its source repository or its site. At most 4"`
	Reference  string        `json:"reference,omitempty" jsonschema:"The number of a related advisory, such as a CVE or GHSA id. Addresses go into advisories"`
	Project    string        `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type securityAnswerIn struct {
	Finding string `json:"finding" jsonschema:"The code of the finding, for example S3"`
	Text    string `json:"text" jsonschema:"Your answer to what the human asked, or what is new about the finding"`
	Project string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type feedbackAddIn struct {
	Title      string        `json:"title" jsonschema:"The feedback in words, at most 140 characters: what is wrong, missing or would be better"`
	Kind       string        `json:"kind" jsonschema:"bug (it does not do what it says), improvement (it works and could be better), request (something is missing) or other"`
	About      string        `json:"about" jsonschema:"What kind of thing it is about: skill, tool, package, service, server, product, docs or other"`
	Name       string        `json:"name" jsonschema:"Its name as its maker or the human calls it, and nothing else: no version, no words around it. Feedback about the same thing is grouped by it"`
	Impact     string        `json:"impact" jsonschema:"What it cost the work: blocking (the work could not go on), slowing (it went on with a detour or lost time) or minor"`
	Benefit    string        `json:"benefit" jsonschema:"What it gives later work and other agents when it is improved, beyond the project you work in, in 40 to 500 characters"`
	Body       string        `json:"body" jsonschema:"Markdown, as in a .md file: what happened or what is missing, what you expected, and what would be better, with steps, output or an example in code blocks where that helps. Headings, lists and tables are shown as such"`
	Version    string        `json:"version,omitempty" jsonschema:"Its version, as exact as you know it"`
	Component  string        `json:"component,omitempty" jsonschema:"The part of it: a command, a page, a function, a section of its documents"`
	Where      string        `json:"where,omitempty" jsonschema:"Where it is: its address, repository, file or machine, without a login in it"`
	Frequency  string        `json:"frequency,omitempty" jsonschema:"How often it shows: always, sometimes or once"`
	Workaround string        `json:"workaround,omitempty" jsonschema:"What you did instead"`
	Links      []string      `json:"links,omitempty" jsonschema:"Addresses that belong to it, such as its documents or an issue about it. At most 8"`
	Stack      []stackPartIn `json:"stack,omitempty" jsonschema:"The versions of what you used it with, at most 12 parts"`
	Labels     []string      `json:"labels,omitempty" jsonschema:"Words to find it by, at most 8, a word or two each"`
	Project    string        `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type feedbackListIn struct {
	Feedback string `json:"feedback,omitempty" jsonschema:"The code of one feedback, for example F3, to read it whole: its body and its thread. Leave out for the list"`
	Project  string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type feedbackUpdateIn struct {
	Feedback   string        `json:"feedback" jsonschema:"The code of the feedback, for example F3"`
	Action     string        `json:"action" jsonschema:"change, reply or withdraw"`
	Text       string        `json:"text,omitempty" jsonschema:"With reply: your answer to the human, or what is new, as plain text"`
	Title      string        `json:"title,omitempty" jsonschema:"With change: the new title"`
	Kind       string        `json:"kind,omitempty" jsonschema:"With change: bug, improvement, request or other"`
	About      string        `json:"about,omitempty" jsonschema:"With change: skill, tool, package, service, server, product, docs or other"`
	Name       string        `json:"name,omitempty" jsonschema:"With change: the name of what it is about"`
	Impact     string        `json:"impact,omitempty" jsonschema:"With change: blocking, slowing or minor"`
	Benefit    string        `json:"benefit,omitempty" jsonschema:"With change: what it gives later work and other agents"`
	Body       string        `json:"body,omitempty" jsonschema:"With change: the new body as a whole, in markdown"`
	Version    *string       `json:"version,omitempty" jsonschema:"With change: its version; an empty text takes it away"`
	Component  *string       `json:"component,omitempty" jsonschema:"With change: the part of it; an empty text takes it away"`
	Where      *string       `json:"where,omitempty" jsonschema:"With change: where it is; an empty text takes it away"`
	Frequency  *string       `json:"frequency,omitempty" jsonschema:"With change: always, sometimes or once; an empty text takes it away"`
	Workaround *string       `json:"workaround,omitempty" jsonschema:"With change: what you did instead; an empty text takes it away"`
	Links      []string      `json:"links,omitempty" jsonschema:"With change: replaces all links; an empty list takes them away"`
	Stack      []stackPartIn `json:"stack,omitempty" jsonschema:"With change: replaces the versions of what you used it with"`
	Labels     []string      `json:"labels,omitempty" jsonschema:"With change: replaces the labels that agents set; an empty list takes them away. What the human put on it stays"`
	Project    string        `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type todoAddIn struct {
	Title    string            `json:"title" jsonschema:"What is to be done, in a few words a human understands"`
	Owner    string            `json:"owner,omitempty" jsonschema:"Who it is for: human, ai (default), system, or another short name"`
	Every    string            `json:"every,omitempty" jsonschema:"For a recurring todo: daily, weekly, monthly, or a number with d, w or m such as 3d, 2w, 6m"`
	Due      string            `json:"due,omitempty" jsonschema:"Due date as YYYY-MM-DD"`
	Why      string            `json:"why,omitempty" jsonschema:"Needed for a todo for the human, in 40 to 500 characters: why this is theirs to do and not yours, and what waits on it or goes wrong without it. They follow dozens of projects and will not remember this session"`
	Note     string            `json:"note,omitempty" jsonschema:"Details, as markdown. For the human: how to do it, step by step, and where (the page, the file, the command)"`
	Metadata map[string]string `json:"metadata,omitempty" jsonschema:"Free key and value pairs, for example file, link, priority"`
	Item     string            `json:"item,omitempty" jsonschema:"Path of the module or phase it belongs to, for example M2/P1"`
	Ref      string            `json:"ref,omitempty" jsonschema:"Your own stable key for it, if you mirror a list"`
	Project  string            `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type todoUpdateIn struct {
	Todo     string            `json:"todo" jsonschema:"The code of the todo, for example T4"`
	Action   string            `json:"action" jsonschema:"done, not_needed, reply, reopen, edit or remove"`
	Text     string            `json:"text,omitempty" jsonschema:"With reply: your answer to the human, shown to them on the todo. With done or not_needed: what was done, or why it is not needed"`
	Title    string            `json:"title,omitempty" jsonschema:"With edit: the new title"`
	Owner    string            `json:"owner,omitempty" jsonschema:"With edit: who it is for now"`
	Every    string            `json:"every,omitempty" jsonschema:"With edit: the new rhythm, such as weekly or 3d"`
	Once     bool              `json:"once,omitempty" jsonschema:"With edit: make it a one-time todo"`
	Due      string            `json:"due,omitempty" jsonschema:"With edit: due date as YYYY-MM-DD"`
	Why      string            `json:"why,omitempty" jsonschema:"With edit: why it is to be done by whom it is for, and what waits on it. Replaces the paragraph of the details that begins with Why:"`
	Note     string            `json:"note,omitempty" jsonschema:"With edit: the new details"`
	Metadata map[string]string `json:"metadata,omitempty" jsonschema:"With edit: replaces all metadata"`
	Project  string            `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type todoSyncIn struct {
	Todos   []gen.TodoSyncEntry `json:"todos,omitempty" jsonschema:"Leave out to mirror the project's TODO.md. Only where AIPM cannot read that file: the whole list, where each entry needs ref (its code such as T5, or your stable key) and title; owner, recurrence, metadata, notes and done are optional"`
	Prune   bool                `json:"prune,omitempty" jsonschema:"With todos: remove todos you mirrored earlier that are no longer in the list"`
	Project string              `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

func metaArgs(meta map[string]string) []string {
	keys := make([]string, 0, len(meta))
	for k := range meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var args []string
	for _, k := range keys {
		args = append(args, "--meta", k+"="+meta[k])
	}
	return args
}

func optArgs(pairs ...string) []string {
	var args []string
	for i := 0; i+1 < len(pairs); i += 2 {
		if strings.TrimSpace(pairs[i+1]) != "" {
			args = append(args, pairs[i], pairs[i+1])
		}
	}
	return args
}

type houseRulesIn struct {
	Action  string `json:"action,omitempty" jsonschema:"show (the default) or sync"`
	Project string `json:"project,omitempty" jsonschema:"Handle of the project you work in, such as 0x995. Leave out when working inside the project directory. Other projects are refused unless the human allowed it."`
}

type groundIn struct {
	Server string `json:"server,omitempty" jsonschema:"The server, as you reach it: db1.example.com, an address, or its name in your ssh configuration. Leave out for all of them"`
}

type resolveIn struct {
	Query   string `json:"query" jsonschema:"Shorthand or text to look up, for example P8-9 of M20, 0x995/M20/P8, D4, or a reference the human pasted, as it is"`
	Project string `json:"project,omitempty" jsonschema:"Limit the search to one project handle; a pasted reference keeps the project it names"`
}

// stackOf is the versions an agent used a thing with, as the server takes them.
func stackOf(given []stackPartIn) *[]gen.StackPart {
	parts := make([]gen.StackPart, 0, len(given))
	for _, part := range given {
		parts = append(parts, gen.StackPart{Name: part.Name, Version: part.Version})
	}
	return &parts
}

func strOrNil(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

// NewMCPServer builds the MCP server exposing the AIPM tools for one environment.
func NewMCPServer(env Env) *mcp.Server {
	if env.Getenv == nil {
		env.Getenv = os.Getenv
	}
	m := &mcpTools{env: env, started: time.Now()}
	s := mcp.NewServer(&mcp.Implementation{Name: "aipm", Title: "AIPM", Version: env.Version}, &mcp.ServerOptions{Instructions: Instructions})

	mcp.AddTool(s, &mcp.Tool{Name: "project_open",
		Description: "Register the current directory (or a given location) as an AIPM project and get its handle, and tag it with its dominant stacks. It writes AIPM.conf at the project root, which keeps the project found after a move or a rename. Safe to call again: it returns the existing project, and stacks given again replace the old ones." + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in openIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				args := []string{}
				for flag, v := range map[string]string{"--name": in.Name, "--description": in.Description, "--location": in.Location,
					"--project": in.Project} {
					if strings.TrimSpace(v) != "" {
						args = append(args, flag, v)
					}
				}
				if in.New {
					args = append(args, "--new")
				}
				for _, tag := range in.Stacks {
					args = append(args, "--stack", tag)
				}
				return a.cmdProject(args)
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "project_rename",
		Description: "Give a project another name, when the human asks for it or the name says the wrong thing. The human sees the change and who made it. Handle, plans and todos stay; AIPM.conf in the project's directory gets the new name: commit it." + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in renameIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				flags, _ := parse(flagArgs(in.Project), "project")
				return a.renameProject(in.Name, flags)
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "status",
		Description: "Where the project stands: its plans, every module and phase with status and latest note, and the decisions waiting on the human. Call this first when you join or resume a project."},
		func(ctx context.Context, req *mcp.CallToolRequest, in statusIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error { return a.cmdStatus(flagArgs(in.Project)) })
		})

	mcp.AddTool(s, &mcp.Tool{Name: "plan_submit",
		Description: "Upload a plan so the human can follow it: a title, a goal, the full plan as markdown, and its modules with phases. Registers the project if needed. Pass revise with a plan code to update an existing plan instead of creating another." + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in planIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				items := make([]gen.ItemInput, 0, len(in.Modules))
				for _, mod := range in.Modules {
					item := gen.ItemInput{Ref: mod.Ref, Title: mod.Title, Summary: strOrNil(mod.Summary), Status: itemStatus(mod.Status)}
					if len(mod.Phases) > 0 {
						children := make([]gen.ItemInput, 0, len(mod.Phases))
						for _, ph := range mod.Phases {
							children = append(children, gen.ItemInput{Ref: ph.Ref, Title: ph.Title, Summary: strOrNil(ph.Summary), Status: itemStatus(ph.Status)})
						}
						item.Children = &children
					}
					items = append(items, item)
				}
				plan := gen.PlanCreate{Title: in.Title, Goal: strOrNil(in.Goal), Document: strOrNil(in.Document)}
				if len(items) > 0 {
					plan.Items = &items
				}
				flags := projectFlags(in.Project)
				if strings.TrimSpace(in.Revise) != "" {
					flags["revise"] = []string{strings.TrimSpace(in.Revise)}
				}
				if _, err := a.lookup(ctx, flags); errors.Is(err, errNotRegistered) {
					if err := a.cmdProject(nil); err != nil {
						return err
					}
				}
				return a.submitPlan(flags, plan)
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "item_update",
		Description: "Report on one module or phase: set its status and leave a one-line note for the human. Call it when you start (in_progress) and when you finish (done) each module or phase, and when something is blocked. " +
			"With review the human looks before it counts as done: they accept it or send it back with what is missing, and you are told. " +
			"An item that waits on the human (waiting_decision) must say what they are to do, so they can do it on the board: name the code of their todo in the note " +
			"(\"Waiting for your look at the site (T5)\"), or ask with decision_ask and item instead. They can reply about the item or tick the todo off there; you are told." + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in itemIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				args := []string{in.Item}
				if strings.TrimSpace(in.Status) != "" {
					args = append(args, in.Status)
				}
				if strings.TrimSpace(in.Note) != "" {
					args = append(args, "-m", in.Note)
				}
				if strings.TrimSpace(in.Plan) != "" {
					args = append(args, "--plan", in.Plan)
				}
				return a.cmdItem(append(args, flagArgs(in.Project)...))
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "plan_archive",
		Description: "Decide about a finished plan. 14 days after a plan was done or abandoned, status asks you whether it is still relevant: " +
			"you decide, not the human. Archive it (action archive) when nothing refers to it any more and nobody needs it on the board; " +
			"it leaves the board's current view and stays readable. Keep it (keep) when it still matters, and you are asked again in 14 days. " +
			"restore brings an archived plan back."},
		func(ctx context.Context, req *mcp.CallToolRequest, in planArchiveIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				action := strings.ToLower(strings.TrimSpace(in.Action))
				if action != "archive" && action != "keep" && action != "restore" {
					return fmt.Errorf("action must be archive, keep or restore, not %q", in.Action)
				}
				return a.cmdPlan(append([]string{action, strings.TrimSpace(in.Plan)}, flagArgs(in.Project)...))
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "decision_ask",
		Description: "Ask the human to decide something. It appears in their AIPM inbox with your options; the item you name is shown as waiting on them. Use this instead of stopping with an open question. " +
			"To change a question that is still open, or when the human asks for a revision of it, pass revise with its code and what_changed: it keeps its code and becomes the next version. Never close it and ask a new one for that. " +
			"Set non_blocking when you can keep working without the answer: if the human set a standing answer for the project, such a question with a recommended option gets that option when they do not answer in time, and the answer says so." + questionShape + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in askIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				d := gen.DecisionCreate{Question: in.Question, Context: strOrNil(in.Context), Item: strOrNil(in.Item), Plan: strOrNil(in.Plan)}
				if len(in.Options) > 0 {
					opts := make([]gen.DecisionOption, 0, len(in.Options))
					for _, o := range in.Options {
						opt := gen.DecisionOption{Key: o.Key, Label: o.Label, Description: strOrNil(o.Description)}
						if in.Recommend != "" && strings.EqualFold(in.Recommend, o.Key) {
							opt.Recommended = ptr(true)
						}
						opts = append(opts, opt)
					}
					d.Options = &opts
				}
				if in.NoText {
					d.AllowText = ptr(false)
				}
				if in.NonBlocking {
					d.Blocking = ptr(false)
				}
				if strings.TrimSpace(in.Revise) != "" {
					return a.reviseDecision(projectFlags(in.Project), strings.TrimSpace(in.Revise), in.Changed, d)
				}
				if strings.TrimSpace(in.Question) == "" {
					return errors.New("a question is required (or revise, with the code of an open question to change)")
				}
				return a.askDecision(projectFlags(in.Project), d)
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "picture",
		Description: "Look at a picture that the human sent with a message, such as a screenshot: the message names its id. The picture comes back with the answer. It is the human's own, like their words."},
		func(ctx context.Context, req *mcp.CallToolRequest, in pictureIn) (*mcp.CallToolResult, any, error) {
			var got client.Raw
			res, out, err := m.run(ctx, req, func(a *app) error {
				p, err := a.picture(in.Picture, &got)
				if err != nil {
					return err
				}
				if len(got.Data) > tooLargeToHand {
					got.Data = nil
					return fmt.Errorf("picture %s is too large to hand over here. Run `aipm picture %s` in the shell: it saves it as a file", pictureWords(p), p.Id)
				}
				fmt.Fprintf(a.Stdout, "Picture %s, sent by the human. It follows.\n", pictureWords(p))
				return nil
			})
			if err == nil && res != nil && !res.IsError && len(got.Data) > 0 {
				res.Content = append(res.Content, &mcp.ImageContent{Data: got.Data, MIMEType: strings.TrimSpace(strings.Split(got.Type, ";")[0])})
			}
			return res, out, err
		})

	mcp.AddTool(s, &mcp.Tool{Name: "decision_close",
		Description: "Close a question that still waits on the board. Use it as soon as the human answers one of your open questions in the chat instead of in AIPM: give their answer, and only what they really said. " +
			"It is shown as recorded by you. With not_needed the question is taken back without an answer." + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in closeIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				if given := strings.TrimSpace(in.Answer+in.Option) != ""; given == in.NotNeeded {
					return errors.New("give either answer, what the human said in the chat, or not_needed")
				}
				args := append([]string{in.Decision}, optArgs("--answer", in.Answer, "--option", in.Option)...)
				if in.NotNeeded {
					args = append(args, "--not-needed")
				}
				return a.cmdClose(append(args, flagArgs(in.Project)...))
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "inbox_check",
		Description: "Read answers and notes from the human that you have not acknowledged yet. Returns immediately."},
		func(ctx context.Context, req *mcp.CallToolRequest, in statusIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error { return a.cmdInbox(flagArgs(in.Project)) })
		})

	mcp.AddTool(s, &mcp.Tool{Name: "inbox_wait",
		Description: "Wait until the human answers a decision or sends a note, then return it. Use after decision_ask when you cannot continue without the answer. Returns \"No message\" if the time runs out; call it again to keep waiting."},
		func(ctx context.Context, req *mcp.CallToolRequest, in waitIn) (*mcp.CallToolResult, any, error) {
			timeout := waitSeconds(m.env.Agent, in.TimeoutSeconds)
			return m.run(ctx, req, func(a *app) error {
				return a.cmdWait(append([]string{"--timeout", strconv.Itoa(timeout)}, flagArgs(in.Project)...))
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "inbox_ack",
		Description: "Acknowledge messages from the human once you have acted on them, so the human sees they were received and handled. Say in reply, in one line, what you did with it: it is shown beside their message." + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in ackIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				return a.cmdAck(append(append(append([]string{}, in.IDs...), optArgs("-m", in.Reply)...), flagArgs(in.Project)...))
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "activity",
		Description: "Tell the human in one line what you are doing right now. Shown next to your session in the UI." + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in activityIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error { return a.cmdSay(append([]string{in.Text}, flagArgs(in.Project)...)) })
		})

	mcp.AddTool(s, &mcp.Tool{Name: "todo_list",
		Description: "The project's todo list as the board has it, grouped by who each todo is for (human, ai, system, others). The main copy is the project's TODO.md: todo_sync brings the two together."},
		func(ctx context.Context, req *mcp.CallToolRequest, in todoListIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				args := optArgs("--for", in.Owner)
				if in.All {
					args = append(args, "--all")
				}
				return a.cmdTodo(append(args, flagArgs(in.Project)...))
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "vault",
		Description: "What access to databases and servers the project can ask for, and what it has now. Look here before you ask the human for a login or use one you found."},
		func(ctx context.Context, req *mcp.CallToolRequest, in statusIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error { return a.vaultList(flagArgs(in.Project)) })
		})

	mcp.AddTool(s, &mcp.Tool{Name: "vault_ask",
		Description: "Ask for access to a database or server for a limited time. The human answers at the vault, unless they allowed it beforehand, and you are told as with an answer to a question. Then run what needs it in the shell with: aipm vault run V3 -- <command>, or on a server with: aipm vault ssh V3 -- <command>. " +
			"The login is in the environment of that command alone; do not print it or write it down. End the access with vault_end as soon as you are done." + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in vaultAskIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				return a.vaultAsk(append([]string{"--hours=" + strconv.Itoa(in.Hours), "--reason=" + in.Reason, in.Package}, flagArgs(in.Project)...))
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "vault_end",
		Description: "End an access that vault_ask got, or take a request back that still waits. Its account is removed at once."},
		func(ctx context.Context, req *mcp.CallToolRequest, in vaultEndIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error { return a.vaultEnd(append([]string{in.Access}, flagArgs(in.Project)...)) })
		})

	mcp.AddTool(s, &mcp.Tool{Name: "security_report",
		Description: "Report a security problem that you met in something of a third party while you worked or tested: a package, a service, a docker image, a tool, " +
			"anything this project cannot fix itself, and not for a weakness in the project's own code (that is the project's work). It goes to the human's Security list and gets a code such as S3. " +
			"Only the human reads that list: you cannot look a report up again. When they ask about it, the question reaches you with the report. The same finding from this project is counted, not added twice. " +
			core.LookFirst + ". " +
			"The format, and what does not fit is refused: " + core.SecurityFormat() + "." + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in securityReportIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				report := gen.SecurityReport{Title: in.Title, Severity: gen.SecuritySeverity(in.Severity), Kind: gen.SecurityKind(in.Kind), Name: in.Name, Version: in.Version, Details: in.Details}
				for _, part := range in.Stack {
					report.Stack = append(report.Stack, gen.StackPart{Name: part.Name, Version: part.Version})
				}
				if ref := strings.TrimSpace(in.Reference); ref != "" {
					report.Reference = &ref
				}
				if eco := strings.TrimSpace(in.Ecosystem); eco != "" {
					report.Ecosystem = &eco
				}
				if len(in.Advisories) > 0 {
					report.Advisories = &in.Advisories
				}
				if len(in.Links) > 0 {
					report.Links = &in.Links
				}
				flags, _ := parse(flagArgs(in.Project), "project")
				return a.reportSecurity(flags, report)
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "security_answer",
		Description: "Answer what the human asked about a security finding that this project reported, or add something new to it (a newer version has it too, it is fixed upstream). " +
			"Their question came with the report as it was written. Your words are shown to the human on the finding. The format: " + core.SecurityAnswerFormat() + "." + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in securityAnswerIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				return a.securityAnswer(append([]string{in.Finding, "--text", in.Text}, flagArgs(in.Project)...))
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "feedback_add",
		Description: "Hand in feedback: " + core.FeedbackIsFor + ". It goes to the human's Feedback page, with the feedback of all their projects, and gets a code such as F3; " +
			"the human says what becomes of it and may ask you about it. You read and change only what your own project handed in. Hand it in when you meet it, on your own, and go on with your work: it waits for nobody. " +
			"The same feedback from this project is not taken twice. The format, and what does not fit is refused: " + core.FeedbackFormat() + "." + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in feedbackAddIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				report := gen.FeedbackReport{Title: in.Title, Kind: gen.FeedbackKind(in.Kind), About: gen.FeedbackAbout(in.About), Name: in.Name, Impact: gen.FeedbackImpact(in.Impact),
					Benefit: in.Benefit, Body: in.Body, Version: strOrNil(in.Version), Component: strOrNil(in.Component), Where: strOrNil(in.Where), Workaround: strOrNil(in.Workaround)}
				if how := strings.TrimSpace(in.Frequency); how != "" {
					report.Frequency = ptrOf(gen.FeedbackFrequency(how))
				}
				if len(in.Links) > 0 {
					report.Links = &in.Links
				}
				if len(in.Stack) > 0 {
					report.Stack = stackOf(in.Stack)
				}
				if len(in.Labels) > 0 {
					report.Labels = &in.Labels
				}
				flags, _ := parse(flagArgs(in.Project), "project")
				return a.giveFeedback(flags, report)
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "feedback_list",
		Description: "The feedback that this project handed in, and how each stands: open, accepted, done or declined, with what the human wrote on it last. " +
			"With feedback set to a code, that one whole: its body and its thread. Feedback of other projects is the human's to read, not yours."},
		func(ctx context.Context, req *mcp.CallToolRequest, in feedbackListIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				if strings.TrimSpace(in.Feedback) != "" {
					return a.feedbackShow(append([]string{in.Feedback}, flagArgs(in.Project)...))
				}
				return a.feedbackList(flagArgs(in.Project))
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "feedback_update",
		Description: "Change a feedback that this project handed in (action change, with the parts that are different), reply on it to the human (reply, with text: your answer to what they asked, or what is new), " +
			"or withdraw it (withdraw: it was wrong, or it is gone). A change is held to the format as a new feedback is, and the human sees what it said before. " +
			"What the human closed as done or declined is their record: it is neither changed nor withdrawn, and a reply still reaches them. The format for a reply: " + core.FeedbackReplyFormat() + "." + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in feedbackUpdateIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				switch in.Action {
				case "reply", "answer":
					if strings.TrimSpace(in.Text) == "" {
						return errors.New("a reply needs your words in text")
					}
					return a.feedbackReply(append([]string{in.Feedback, "--text", in.Text}, flagArgs(in.Project)...))
				case "withdraw", "remove", "rm", "delete":
					return a.feedbackWithdraw(append([]string{in.Feedback}, flagArgs(in.Project)...))
				case "change", "edit":
					code, err := feedbackRef(in.Feedback)
					if err != nil {
						return err
					}
					change := gen.FeedbackChange{Title: strOrNil(in.Title), Name: strOrNil(in.Name), Benefit: strOrNil(in.Benefit), Body: strOrNil(in.Body),
						Version: in.Version, Component: in.Component, Where: in.Where, Frequency: in.Frequency, Workaround: in.Workaround}
					if v := strings.TrimSpace(in.Kind); v != "" {
						change.Kind = ptrOf(gen.FeedbackKind(v))
					}
					if v := strings.TrimSpace(in.About); v != "" {
						change.About = ptrOf(gen.FeedbackAbout(v))
					}
					if v := strings.TrimSpace(in.Impact); v != "" {
						change.Impact = ptrOf(gen.FeedbackImpact(v))
					}
					if in.Links != nil {
						change.Links = &in.Links
					}
					if in.Stack != nil {
						change.Stack = stackOf(in.Stack)
					}
					if in.Labels != nil {
						change.Labels = &in.Labels
					}
					if change == (gen.FeedbackChange{}) {
						return errors.New("say what changes: give the parts that are different, such as title, impact or body")
					}
					flags, _ := parse(flagArgs(in.Project), "project")
					return a.changeFeedback(flags, code, change)
				}
				return fmt.Errorf("unknown action %q: use change, reply or withdraw", in.Action)
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "todo_add",
		Description: "Add one todo on the board: something to do later, for yourself (ai), for the human, for the system or for anyone else. The main copy of the list is the project's TODO.md: better write it there and call todo_sync; what you add here todo_sync writes into the file the next time. Give \"every\" for a chore that comes back (weekly, 3d). Use metadata for a file, a link or a priority. A todo for the human is for what only they can do; what they have to choose or answer is asked with decision_ask." + todoShape + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in todoAddIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				args := append([]string{"add", in.Title}, optArgs("--for", in.Owner, "--every", in.Every, "--due", in.Due, "--why", in.Why, "--note", in.Note, "--item", in.Item, "--ref", in.Ref)...)
				return a.cmdTodo(append(append(args, metaArgs(in.Metadata)...), flagArgs(in.Project)...))
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "todo_update",
		Description: "Tick a todo off (action done), close it as not needed any more (not_needed), answer the human on it (reply, with text), open it again (reopen), change it (edit) or remove it (remove). When the human replied about a todo with a question, answer with reply: your words are shown to them on the todo. A recurring todo that is done rests and comes back by itself: ticking off such a round is what this is for. Everything else is better changed in the project's TODO.md, the main copy, followed by todo_sync. A todo for the human may be ticked off too, when it is done (they said so, or you can see it is); what the human ticked off, only they reopen, and what they wrote for themselves cannot be changed or removed. When the human asks for a revised version of a todo, reword it with edit (title, why, note): it keeps its code and shows them what it said before, so never add another todo for it. A changed title or notes, and a reply, are held to the format as a new todo is." + todoShape + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in todoUpdateIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				switch in.Action {
				case "done", "reopen":
					return a.cmdTodo(append(append([]string{in.Action, in.Todo}, optArgs("-m", in.Text)...), flagArgs(in.Project)...))
				case "not_needed", "not-needed":
					return a.cmdTodo(append(append([]string{"done", in.Todo, "--not-needed"}, optArgs("-m", in.Text)...), flagArgs(in.Project)...))
				case "reply":
					if strings.TrimSpace(in.Text) == "" {
						return errors.New("a reply needs your words in text")
					}
					return a.cmdTodo(append([]string{"reply", in.Todo, "-m", in.Text}, flagArgs(in.Project)...))
				case "remove", "rm", "delete":
					return a.cmdTodo(append([]string{"rm", in.Todo}, flagArgs(in.Project)...))
				case "edit":
					args := append([]string{"edit", in.Todo}, optArgs("--title", in.Title, "--for", in.Owner, "--every", in.Every, "--due", in.Due, "--why", in.Why, "--note", in.Note)...)
					if in.Once {
						args = append(args, "--once")
					}
					return a.cmdTodo(append(append(args, metaArgs(in.Metadata)...), flagArgs(in.Project)...))
				}
				return fmt.Errorf("unknown action %q: use done, not_needed, reply, reopen, edit or remove", in.Action)
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "todo_sync",
		Description: "Bring the project's TODO.md, the main copy of its todo list, and the board together. Call it without todos: it reads the file, changes the board to match, writes new codes and what was added or ticked off on the board into the file, and says what is left for you to change there. Without a TODO.md it writes one from the board. Every line with a box is sent as it is. " +
			"Only where AIPM cannot read the file (it runs on another machine), give the whole list in todos: entries are matched by ref or code; what you changed since the last time counts, what was changed on the board stays; with prune, mirrored todos that are gone from the list are removed. Every new or changed line that is not ticked off is held to the format, and the list is refused as a whole until they all fit." + todoShape + noPrivate},
		func(ctx context.Context, req *mcp.CallToolRequest, in todoSyncIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				if in.Todos == nil {
					args := []string{"sync"}
					if in.Prune {
						return errors.New("prune is for a list given in todos; a todo that is no longer in TODO.md is removed with todo_update (action remove)")
					}
					return a.cmdTodo(append(args, flagArgs(in.Project)...))
				}
				raw, err := json.Marshal(gen.TodoSync{Todos: in.Todos})
				if err != nil {
					return err
				}
				a.Stdin = bytes.NewReader(raw)
				args := []string{"sync", "-f", "-"}
				if in.Prune {
					args = append(args, "--prune")
				}
				return a.cmdTodo(append(args, flagArgs(in.Project)...))
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "house_rules",
		Description: "The house rules: what the human wants every agent to do, in their words. You are told those that hold for you when a session starts; action show lists them again, with those that are for other projects or agents. " +
			"Action sync writes them into the project's AGENTS.md where the human keeps them in the repository, or takes them out where they do not any more, and says which file to commit. Only the human changes the rules, in AIPM. Where a rule and the project's own instructions disagree, go by the project's and ask with decision_ask which one holds."},
		func(ctx context.Context, req *mcp.CallToolRequest, in houseRulesIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				switch in.Action {
				case "", "show":
					return a.cmdRules(flagArgs(in.Project))
				case "sync":
					return a.cmdRules(append([]string{"sync"}, flagArgs(in.Project)...))
				}
				return fmt.Errorf("the action is show or sync, not %q", in.Action)
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "version",
		Description: "Whether the AIPM you work with is as new as the server: the aipm command behind these tools and hooks on this machine, and the files it installed into your agent (the plugin, the skill). " +
			"Call it when a tool or a rule that you expect is missing, or when you were told that this machine is behind. What it says to run is for the human, and you tell them. " +
			"Updating is the human's job, because it changes the setup of every project on the machine: never do it by yourself, and do not offer to do it."},
		func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				if a.Via == "mcp-http" {
					// Nothing of AIPM is installed where this agent runs: the server answers itself.
					st, started := a.look(), false
					st.section(a.Stdout, "SERVER", &started)
					fmt.Fprintf(a.Stdout, "  These tools are served by the AIPM server itself (%s). Nothing is installed on your side that could be behind.\n", a.Version)
					return nil
				}
				return a.cmdVersion(nil)
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "ground",
		Description: "Who else is on a server: the projects whose agents reached it with ssh, scp, sftp or rsync in the last 7 days, the projects that live there, and the open work of your project that names it. Call it before you change something on a server that others may depend on, such as a restart, an upgrade, a firewall rule or a shared configuration. Without a server it lists every server that agents reached."},
		func(ctx context.Context, req *mcp.CallToolRequest, in groundIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error {
				if strings.TrimSpace(in.Server) == "" {
					return a.cmdGround(nil)
				}
				return a.cmdGround([]string{strings.TrimLeft(strings.TrimSpace(in.Server), "-")})
			})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "resolve",
		Description: "Look up shorthand such as \"P8-9 of M20\", \"0x995/M20/P8\" or \"D4\", or a reference the human copied from the board (\"Retry logic (P8) of Billing webhooks (M20), AIPM 0x995/PL1/M20/P8\"), and get the human titles, statuses and addresses it refers to."},
		func(ctx context.Context, req *mcp.CallToolRequest, in resolveIn) (*mcp.CallToolResult, any, error) {
			return m.run(ctx, req, func(a *app) error { return a.cmdResolve(append([]string{in.Query}, flagArgs(in.Project)...)) })
		})

	return s
}

func flagArgs(project string) []string {
	if strings.TrimSpace(project) == "" {
		return nil
	}
	return []string{"--project", strings.TrimSpace(project)}
}

// MountMCP serves the same tools over streamable HTTP at /mcp, for agents that cannot start
// a local process. Their API calls are answered in process by api (the server's own
// handler), with the caller's credentials, so remote mode applies to them like to anyone.
func MountMCP(mux *http.ServeMux, version string, api func() http.Handler) {
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		env := map[string]string{
			// The address the agent reached the server by is the one the human can use too.
			"AIPM_URL":     scheme + "://" + r.Host,
			"AIPM_SESSION": r.Header.Get("X-AIPM-Session"),
			// The project these tools are for, as the human wrote it into their address.
			"AIPM_PROJECT": cmp.Or(r.URL.Query().Get("project"), r.Header.Get("X-AIPM-Home")),
		}
		if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			env["AIPM_TOKEN"] = token
		}
		return NewMCPServer(Env{NoCwd: true, Version: version, Via: "mcp-http", Transport: inProcess{api},
			Getenv: func(k string) string { return env[k] }})
	}, &mcp.StreamableHTTPOptions{Stateless: true,
		// The library refuses every public Host on a loopback address, which is just what a proxy
		// on this machine passes on. The server's own guard refuses it in local mode, and in
		// remote mode everyone needs credentials (httpapi).
		DisableLocalhostProtection: true})
	mux.Handle("/mcp", handler)
}

// cmdMCP runs the MCP server on stdio; agents start it as a subprocess in the project directory.
func (a *app) cmdMCP(args []string) error {
	flags, _ := parse(args, "agent")
	env := a.Env
	env.Agent = first(flags, "agent")
	if dir := a.Getenv("CLAUDE_PROJECT_DIR"); dir != "" {
		env.Cwd = dir
	}
	env.Via = "mcp"
	env.Stdout, env.Stderr = os.Stdout, os.Stderr
	return NewMCPServer(env).Run(context.Background(), &mcp.StdioTransport{})
}
