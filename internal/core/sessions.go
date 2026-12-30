package core

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/integrations"
)

type sessionRow struct {
	ID, Agent, NativeID, ProjectID, Cwd, Root, Host, User, State string
	StateSince, LastSeen, StartedAt                              time.Time
	EndedAt, Activity, AttentionReason, Model, Transcript        sql.NullString
	Attended                                                     sql.NullBool
	TurnEndedAt                                                  sql.NullString
	// What its hooks said of the AIPM it works with; Hooked: a hook spoke for it at all.
	Hooked        bool
	Tools, Plugin string
}

const sessionCols = `id, agent, native_id, COALESCE(project_id,''), cwd, root, host, user, state, state_since, last_seen, started_at,
	ended_at, activity, attention_reason, model, transcript, attended, turn_ended_at, hooked, tools_version, plugin_version`

func scanSession(sc scanner) (*sessionRow, error) {
	var r sessionRow
	var since, seen, started string
	if err := sc.Scan(&r.ID, &r.Agent, &r.NativeID, &r.ProjectID, &r.Cwd, &r.Root, &r.Host, &r.User, &r.State, &since, &seen, &started,
		&r.EndedAt, &r.Activity, &r.AttentionReason, &r.Model, &r.Transcript, &r.Attended, &r.TurnEndedAt, &r.Hooked, &r.Tools, &r.Plugin); err != nil {
		return nil, err
	}
	r.StateSince, r.LastSeen, r.StartedAt = parseTS(since), parseTS(seen), parseTS(started)
	return &r, nil
}

func (s *Service) sessionsWhere(ctx context.Context, db q, where string, args ...any) ([]*sessionRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+sessionCols+` FROM sessions WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*sessionRow
	for rows.Next() {
		r, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// sessionByID returns nil without error when the session is unknown.
func (s *Service) sessionByID(ctx context.Context, db q, id string) (*sessionRow, error) {
	if id == "" {
		return nil, nil
	}
	r, err := scanSession(db.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM sessions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

func (s *Service) buildSession(r *sessionRow, proj *projectRow) gen.Session {
	out := gen.Session{
		Id: r.ID, Agent: gen.AgentKind(r.Agent), NativeId: r.NativeID, Cwd: r.Cwd, Host: r.Host, User: r.User,
		State: gen.SessionState(r.State), StateSince: r.StateSince, LastSeen: r.LastSeen, StartedAt: r.StartedAt,
		EndedAt: parseTSPtr(r.EndedAt), Activity: strPtr(r.Activity), AttentionReason: strPtr(r.AttentionReason), Model: strPtr(r.Model),
		Listening: s.Listening(r.ID),
		Attended:  nullBool(r.Attended),
		Resumable: r.State == sessEnded && r.Host == s.Host && r.Cwd != "" && resumable(r),
	}
	if r.ProjectID != "" {
		out.ProjectId = &r.ProjectID
		if proj != nil {
			out.ProjectHandle = &proj.Handle
		}
	}
	out.Tools, out.Plugin = emptyPtr(r.Tools), emptyPtr(r.Plugin)
	if r.State != sessEnded {
		_, shown := behindWords(s.toHave(), r.Agent, r.Tools, r.Plugin, r.Hooked)
		out.Behind = emptyPtr(shown)
	}
	return out
}

// touchSession records that an agent session did something through the API. Unknown sessions
// are created so that agents without hooks still show up, and a session that reports is
// shown as working.
func (s *Service) touchSession(ctx context.Context, t *txn, session string, proj *projectRow) error {
	return s.seenSession(ctx, t, session, proj, true)
}

// isKept says whether the server keeps a session it hears of only through the API: those of the
// agents whose sessions have an id of their own.
func isKept(session string) bool {
	agent, _, _ := strings.Cut(session, ":")
	return ValidSessionID(session) && (agent == "claude" || agent == "codex" || agent == "antigravity")
}

// seenSession updates a session's last-seen time. With active set, an idle or ended session
// becomes working again; reading the inbox passes false because waiting is not work.
func (s *Service) seenSession(ctx context.Context, t *txn, session string, proj *projectRow, active bool) error {
	agent, native, _ := strings.Cut(session, ":")
	if !isKept(session) {
		return nil
	}
	now := ts(s.now())
	existing, err := s.sessionByID(ctx, t, session)
	if err != nil {
		return err
	}
	if existing == nil {
		var projectID any
		if proj != nil {
			projectID = proj.ID
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO sessions (id, agent, native_id, project_id, state, state_since, last_seen, started_at)
			VALUES (?,?,?,?,?,?,?,?)`, session, agent, native, projectID, sessWorking, now, now, now); err != nil {
			return err
		}
		return t.emit(ctx, evt{Type: "session.started", Project: proj, Session: session, Actor: session,
			Summary: fmt.Sprintf("%s session connected", agent), Data: map[string]any{"state": sessWorking}})
	}
	if proj != nil && existing.ProjectID == "" {
		_, err = t.ExecContext(ctx, `UPDATE sessions SET last_seen = ?, project_id = ? WHERE id = ?`, now, proj.ID, session)
	} else {
		_, err = t.ExecContext(ctx, `UPDATE sessions SET last_seen = ? WHERE id = ?`, now, session)
	}
	if err != nil || !active || (existing.State != sessIdle && existing.State != sessEnded) {
		return err
	}
	return s.setSessionState(ctx, t, existing, proj, sessWorking, "")
}

func (s *Service) setSessionState(ctx context.Context, t *txn, sess *sessionRow, proj *projectRow, state, reason string) error {
	return s.setSessionStateAt(ctx, t, sess, proj, state, reason, time.Time{})
}

// setSessionStateAt is setSessionState for a state that began earlier than it is noticed: the log
// says since when.
func (s *Service) setSessionStateAt(ctx context.Context, t *txn, sess *sessionRow, proj *projectRow, state, reason string, since time.Time) error {
	if sess.State == state && sess.AttentionReason.String == reason {
		return nil
	}
	now := s.now()
	var ended any
	if state == sessEnded {
		ended = ts(now)
	}
	if _, err := t.ExecContext(ctx, `UPDATE sessions SET state = ?, state_since = ?, attention_reason = ?, ended_at = ? WHERE id = ?`,
		state, ts(now), emptyNull(reason), ended, sess.ID); err != nil {
		return err
	}
	sess.State, sess.StateSince = state, now
	sess.AttentionReason = sql.NullString{String: reason, Valid: reason != ""}
	words := map[string]string{sessWorking: "is working", sessIdle: "is idle", sessEnded: "ended",
		sessAttention: "is waiting for you in the terminal"}
	typ := "session.state"
	if state == sessEnded {
		typ = "session.ended"
	}
	summary := fmt.Sprintf("%s session %s", sess.Agent, words[state])
	if reason != "" {
		summary += ": " + clip(reason, 140)
	}
	data := map[string]any{"state": state}
	if !since.IsZero() {
		data["silent_since"] = ts(since)
	}
	return t.emit(ctx, evt{Type: typ, Project: proj, Session: sess.ID, Actor: sess.ID, Summary: summary, Data: data})
}

// ListSessions lists sessions, optionally of one project.
func (s *Service) ListSessions(ctx context.Context, projectRef string, includeEnded bool) ([]gen.Session, error) {
	where, args := "1=1", []any{}
	if projectRef != "" {
		p, err := s.projectByRef(ctx, s.db, projectRef)
		if err != nil {
			return nil, err
		}
		where += " AND project_id = ?"
		args = append(args, p.ID)
	}
	if !includeEnded {
		where += " AND state != 'ended'"
	}
	rows, err := s.sessionsWhere(ctx, s.db, where+` ORDER BY last_seen DESC LIMIT 200`, args...)
	if err != nil {
		return nil, err
	}
	projects := map[string]*projectRow{}
	out := make([]gen.Session, 0, len(rows))
	for _, r := range rows {
		var proj *projectRow
		if r.ProjectID != "" {
			if proj = projects[r.ProjectID]; proj == nil {
				if proj, err = s.projectByRef(ctx, s.db, r.ProjectID); err == nil {
					projects[r.ProjectID] = proj
				}
			}
		}
		out = append(out, s.buildSession(r, proj))
	}
	return out, nil
}

// ReportActivity stores a one-line note on what the agent is doing.
func (s *Service) ReportActivity(ctx context.Context, projectRef, text, session string) error {
	session = agentSession(session) // what is not a session id names nobody
	text = strings.TrimSpace(text)
	if text == "" {
		return errBad("text is required")
	}
	return s.write(ctx, func(t *txn) error {
		proj, err := s.projectByRef(ctx, t, projectRef)
		if err != nil {
			return err
		}
		if err := s.touchSession(ctx, t, session, proj); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `UPDATE sessions SET activity = ? WHERE id = ?`, text, session); err != nil {
			return err
		}
		return t.emit(ctx, evt{Type: "session.activity", Project: proj, Session: sessionField(session), Actor: actorOf(session),
			Summary: clip(text, 200)})
	})
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// hookFields is all AIPM uses of what an agent hands its hooks. The rest is the human's prompts,
// the agent's replies and the output of its commands; those are neither sent to the server nor
// kept in its audit log.
var hookFields = map[string]string{
	"hook_event_name": "string", "session_id": "string", "cwd": "string", "source": "string", "model": "string",
	"transcript_path": "string", "notification_type": "string",
	// Set when a helper of the agent (a subagent) calls the hook, under the session of the agent.
	"agent_id": "string",
	// Antigravity names them in camelCase, and says where a turn stands.
	"hookEventName": "string", "conversationId": "string", "modelName": "string", "transcriptPath": "string",
	"terminationReason": "string", "invocationNum": "number", "continuationActive": "bool", "rootConversationId": "string",
}

// SlimHook is the part of an agent's hook input that AIPM uses, and the names of what it left out.
func SlimHook(native map[string]any) (slim map[string]any, leftOut []string) {
	slim = map[string]any{}
	for k, v := range native {
		kind := hookFields[k]
		// The text of a notification says what the agent wants permission for.
		if k == "message" && native["hook_event_name"] == "Notification" {
			kind = "string"
		}
		var fits bool
		switch kind {
		case "string":
			_, fits = v.(string)
		case "number":
			_, fits = v.(float64)
		case "bool":
			_, fits = v.(bool)
		}
		if fits {
			slim[k] = v
		} else {
			leftOut = append(leftOut, k)
		}
	}
	sort.Strings(leftOut)
	return slim, leftOut
}

// antigravityHook puts what Antigravity's hooks send into the words of the other agents. A turn
// starts with the model call numbered 0, which is the human's prompt; later model calls of the
// same turn are mid-turn. The events AIPM does not use keep the session alive and do nothing.
func fromAntigravity(native map[string]any) map[string]any {
	event := str(native["hookEventName"])
	switch event {
	case "PreInvocation":
		if n, _ := native["invocationNum"].(float64); n == 0 {
			event = "UserPromptSubmit"
		} else {
			event = "PostToolBatch"
		}
	case "SessionStart", "Stop", "PreToolUse":
	default:
		event = ""
	}
	out := map[string]any{"hook_event_name": event, "session_id": str(native["conversationId"]), "cwd": str(native["cwd"]),
		"model": str(native["modelName"]), "transcript_path": str(native["transcriptPath"]), "agent_id": str(native["agent_id"])}
	// Only a turn that came to its own end goes on with what the human lined up. One that the human
	// stopped is theirs, and one that failed or ran out of steps would use up the list in vain.
	if why := str(native["terminationReason"]); event == "Stop" && why != "" && why != "NO_TOOL_CALL" {
		out["cancelled"] = true
	}
	return out
}

// HandleHook processes a native agent hook payload and decides what the hook prints.
func (s *Service) HandleHook(ctx context.Context, agent string, req gen.HookRequest) (gen.HookResponse, error) {
	if agent != "claude" && agent != "codex" && agent != "antigravity" {
		return gen.HookResponse{}, errBad("unknown agent %q", agent)
	}
	if agent != "antigravity" {
		return s.handleHook(ctx, agent, req, false)
	}
	if root := str(req.Native["rootConversationId"]); root != "" && root != str(req.Native["conversationId"]) {
		// A helper that a conversation started is a conversation of its own to Antigravity. To the
		// human it is not: what they say is for the one they opened, and so is what its helper is to
		// be told about a server.
		if str(req.Native["hookEventName"]) == "PreToolUse" {
			helper := str(req.Native["conversationId"])
			req.Native = map[string]any{"hookEventName": "PreToolUse", "conversationId": root, "agent_id": helper, "cwd": req.Native["cwd"]}
			return s.antigravityHook(ctx, req)
		}
		err := s.write(ctx, func(t *txn) error {
			_, err := t.ExecContext(ctx, `UPDATE sessions SET last_seen = ? WHERE id = ? AND state != 'ended'`, ts(s.now()), "antigravity:"+root)
			return err
		})
		return gen.HookResponse{Stdout: "{}"}, err
	}
	return s.antigravityHook(ctx, req)
}

// AllowAntigravity is what the hook before a command says to Antigravity: its own checks decide, as
// without a hook. Nothing at all should mean the same, but was seen to be taken for a refusal.
const AllowAntigravity = `{"decision":"allow"}`

// antigravityHook answers a hook of Antigravity, which reads what a hook prints strictly: it must
// always be JSON with only the keys of that event, or nothing reaches the agent.
func (s *Service) antigravityHook(ctx context.Context, req gen.HookRequest) (gen.HookResponse, error) {
	req.Native = fromAntigravity(req.Native)
	resp, err := s.handleHook(ctx, "antigravity", req, true)
	if err == nil && resp.Stdout == "" {
		resp.Stdout = "{}"
		if str(req.Native["hook_event_name"]) == "PreToolUse" {
			resp.Stdout = AllowAntigravity
		}
	}
	return resp, err
}

func (s *Service) handleHook(ctx context.Context, agent string, req gen.HookRequest, ag bool) (gen.HookResponse, error) {
	var resp gen.HookResponse
	event, native := str(req.Native["hook_event_name"]), str(req.Native["session_id"])
	if native == "" {
		return resp, nil
	}
	// The id is kept, shown, and put on a command line when the session is resumed.
	if !ValidNativeID(native) {
		return resp, errBad("%q is not a session id an agent would give: %s", clip(native, 60), SessionIDRule)
	}
	sid := agent + ":" + native
	waitMode := req.Ctx.Mode != nil && *req.Ctx.Mode == gen.Wait

	var proj *projectRow
	err := s.write(ctx, func(t *txn) error {
		sess, p, err := s.upsertHookSession(ctx, t, agent, native, sid, &req)
		if err != nil {
			return err
		}
		proj = p
		if waitMode {
			return nil
		}
		// Which AIPM it works with, and what it is to be told when a newer version is out.
		behind, err := s.toolsSaid(ctx, t, sess, req.Ctx, event)
		if err != nil {
			return err
		}
		inject := func(msgs []gen.Message, lead, trail string) {
			text := strings.TrimSpace(strings.TrimSpace(lead+"\n\n"+inboxText(msgs)) + "\n\n" + trail)
			if text == "" {
				return
			}
			out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
				"hookEventName": event, "additionalContext": text}})
			if ag {
				out, _ = json.Marshal(map[string]any{"injectSteps": []any{
					map[string]any{"systemMessage": map[string]any{"systemMessage": text}}}})
			}
			resp.Stdout = string(out)
		}
		switch event {
		case "SessionStart":
			source := str(req.Native["source"])
			if source != "compact" || sess.State == sessEnded {
				if err := s.setSessionState(ctx, t, sess, proj, sessIdle, ""); err != nil {
					return err
				}
			}
			if proj == nil {
				inject(nil, behind, "")
				return nil
			}
			rules, ask, err := s.rulesAtStart(ctx, t, sess, proj, req.Ctx.RulesFiles)
			if err != nil {
				return err
			}
			msgs, err := s.takeTx(ctx, t, proj, sid, "session-start", true)
			if err != nil {
				return err
			}
			rules = strings.TrimSpace(strings.TrimSpace(rules+"\n"+unlessAsked(ask, msgs)) + "\n\n" + behind)
			// The human's words come through whole; what the board says of the project gets the room
			// that they leave.
			room := maxAtStart - utf8.RuneCountInString(rules) - utf8.RuneCountInString(inboxText(msgs)) - 4
			lead, err := s.digestWithin(ctx, t, proj, room)
			if err != nil {
				return err
			}
			lead = strings.TrimSpace(lead + "\n\n" + rules)
			inject(msgs, lead, "")
			// A session is open now: the list continues if something can wake it. What goes
			// out is not put into this start context, which would not start a turn.
			_, err = s.releaseNext(ctx, t, proj, "")
			return err
		case "PreToolUse":
			// Before a shell command that goes to another server.
			servers := deref(req.Ctx.Servers, nil)
			if len(servers) == 0 {
				return nil
			}
			if sess.State == sessAttention {
				// It waited for the human in the terminal, which is no work.
				if err := t.workStarts(ctx, sid, s.now()); err != nil {
					return err
				}
			}
			if err := s.setSessionState(ctx, t, sess, proj, sessWorking, ""); err != nil {
				return err
			}
			warning, err := s.reachServers(ctx, t, sess, proj, str(req.Native["agent_id"]), servers)
			if err != nil || warning == "" {
				return err
			}
			if ag {
				return t.saidLater(ctx, sid, warning)
			}
			inject(nil, warning, "")
		case "UserPromptSubmit", "PostToolBatch", "PostToolUse":
			if sess.State == sessAttention {
				// It waited for the human in the terminal, which is no work.
				if err := t.workStarts(ctx, sid, s.now()); err != nil {
					return err
				}
			}
			if err := s.setSessionState(ctx, t, sess, proj, sessWorking, ""); err != nil {
				return err
			}
			if str(req.Native["agent_id"]) != "" {
				// A helper of the agent: the human's words and the board are for the agent itself, which
				// hears of them at its own next step.
				return nil
			}
			reminder, err := s.remindQuiet(ctx, t, sess, proj, event == "UserPromptSubmit")
			if err != nil {
				return err
			}
			reminder = strings.TrimSpace(reminder + "\n\n" + behind)
			if proj == nil {
				inject(nil, "", reminder)
				return nil
			}
			via := "prompt"
			if event != "UserPromptSubmit" {
				via = "mid-turn"
			}
			rules, ask, err := s.rulesSince(ctx, t, sess, proj)
			if err != nil {
				return err
			}
			later, err := t.takeSaidLater(ctx, sid)
			if err != nil {
				return err
			}
			msgs, err := s.takeTx(ctx, t, proj, sid, via, false)
			if err != nil {
				return err
			}
			rules = strings.TrimSpace(strings.TrimSpace(rules+"\n"+unlessAsked(ask, msgs)) + "\n\n" + later)
			late, err := s.remindOfUnheeded(ctx, t, proj, sid)
			if err != nil {
				return err
			}
			reminder = strings.TrimSpace(late + "\n\n" + reminder)
			trail := ""
			if event == "UserPromptSubmit" {
				if trail, err = s.openQuestions(ctx, t, proj, sid); err != nil {
					return err
				}
			}
			inject(msgs, rules, strings.TrimSpace(trail+"\n\n"+reminder))
		case "Stop":
			if err := t.dropSaidLater(ctx, sid); err != nil {
				return err
			}
			if proj != nil && req.Native["cancelled"] != true {
				msgs, err := s.takeTx(ctx, t, proj, sid, "stop-gate", false)
				if err != nil {
					return err
				}
				if len(msgs) == 0 {
					// Nothing is waiting, so the turn would end here: hand over what the
					// human lined up next, if anything.
					released, err := s.releaseNext(ctx, t, proj, sid)
					if err != nil {
						return err
					}
					if released {
						if msgs, err = s.takeTx(ctx, t, proj, sid, "stop-gate", false); err != nil {
							return err
						}
					}
				}
				if len(msgs) > 0 {
					decision := "block"
					if ag {
						decision = "continue"
					}
					out, _ := json.Marshal(map[string]any{"decision": decision, "reason": StopGateLead + "\n\n" + inboxText(msgs)})
					resp.Stdout = string(out)
					return s.setSessionState(ctx, t, sess, proj, sessWorking, "")
				}
			}
			if _, err := t.ExecContext(ctx, `UPDATE sessions SET turn_at = NULL, turn_ended_at = ? WHERE id = ?`, ts(s.now()), sid); err != nil {
				return err // the turn is over: what its helpers still do counts for nobody
			}
			return s.setSessionState(ctx, t, sess, proj, sessIdle, "")
		case "Notification":
			kind, message := str(req.Native["notification_type"]), str(req.Native["message"])
			needs := kind == "permission_prompt" || kind == "elicitation_dialog" ||
				(kind == "" && strings.Contains(strings.ToLower(message), "permission"))
			if needs {
				if message == "" {
					message = "The agent needs your permission"
				}
				return s.setSessionState(ctx, t, sess, proj, sessAttention, message)
			}
		case "SessionEnd":
			if err := s.setSessionState(ctx, t, sess, proj, sessEnded, ""); err != nil {
				return err
			}
			t.after = append(t.after, func() { s.cancelWaiters(sid) })
		}
		return nil
	})
	if err != nil || !waitMode {
		return resp, err
	}

	// Wait mode: the idle waiter armed at turn end. It long-polls and wakes the session.
	if proj == nil {
		return resp, nil
	}
	// A headless run has nobody to type the next prompt, and it cannot exit while this waiter
	// runs. Park it only while it is waiting for an answer it asked for.
	if req.Ctx.Attended != nil && !*req.Ctx.Attended {
		waiting, err := s.awaitsAnswer(ctx, s.db, sid)
		if err != nil || !waiting {
			return resp, err
		}
	}
	msgs, replaced, err := s.waitMessages(ctx, proj, sid, s.HookWait, "idle-wake", true)
	switch {
	case err != nil:
		return resp, err
	case replaced:
		return resp, nil
	case len(msgs) > 0:
		resp.ExitCode, resp.Stderr = 2, inboxText(msgs)
		return resp, nil
	}
	if sess, _ := s.sessionByID(ctx, s.db, sid); sess == nil || sess.State == sessEnded {
		return resp, nil
	}
	resp.Retry = true
	return resp, nil
}

func (s *Service) upsertHookSession(ctx context.Context, t *txn, agent, native, sid string, req *gen.HookRequest) (*sessionRow, *projectRow, error) {
	// Both are what the agent's side says, and they name the machine wherever it is shown.
	host := clip(shortHost(strings.ToLower(deref(req.Ctx.Host, s.Host))), machineNameMax)
	user := clip(deref(req.Ctx.User, ""), machineNameMax)
	cwd := req.Ctx.Cwd
	if cwd == "" {
		cwd = str(req.Native["cwd"])
	}
	cwd = oneForm(cwd)
	root := oneForm(deref(req.Ctx.Root, cwd))
	// The id from the nearest AIPM.conf decides, wherever the directory is now. An id this
	// server does not know must not stand in the agent's way: the location decides then.
	var proj *projectRow
	if ref := strings.TrimSpace(deref(req.Ctx.Project, "")); ref != "" {
		p, err := s.projectByRef(ctx, t, ref)
		if err != nil && !isNotFound(err) {
			return nil, nil, err
		}
		proj = p
	}
	var err error
	if proj == nil {
		if proj, err = s.projectAt(ctx, t, host, root); err != nil {
			return nil, nil, err
		}
	}
	if proj == nil {
		if proj, err = s.projectAt(ctx, t, host, cwd); err != nil {
			return nil, nil, err
		}
	}
	now := s.now()
	sess, err := s.sessionByID(ctx, t, sid)
	if err != nil {
		return nil, nil, err
	}
	model, transcript := str(req.Native["model"]), str(req.Native["transcript_path"])
	if sess == nil {
		var projectID any
		if proj != nil {
			projectID = proj.ID
		}
		sess = &sessionRow{ID: sid, Agent: agent, NativeID: native, Cwd: cwd, Root: root, Host: host, User: user,
			State: sessIdle, StateSince: now, LastSeen: now, StartedAt: now}
		if proj != nil {
			sess.ProjectID = proj.ID
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO sessions
			(id, agent, native_id, project_id, cwd, root, host, user, state, state_since, last_seen, started_at, model, transcript, attended)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, sid, agent, native, projectID, cwd, root, host, user, sessIdle, ts(now), ts(now), ts(now),
			emptyNull(model), emptyNull(transcript), boolArg(req.Ctx.Attended)); err != nil {
			return nil, nil, err
		}
		if err := t.emit(ctx, evt{Type: "session.started", Project: proj, Session: sid, Actor: sid,
			Summary: fmt.Sprintf("%s session started in %s", agent, cwd)}); err != nil {
			return nil, nil, err
		}
		return sess, proj, nil
	}
	cross, err := s.crossProject(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	if sess.ProjectID != "" && (proj == nil || proj.ID != sess.ProjectID && !cross) {
		// The session keeps its home, also when the agent changed directory, and where it works
		// there: from a folder of another project it is not to be taken for one that works in it.
		if home, err := s.projectByRef(ctx, t, sess.ProjectID); err == nil {
			proj = home
			root = cmp.Or(sess.Root, root)
			// The files it told of are those of the folder it is in, not of its home.
			req.Ctx.RulesFiles = nil
		}
	}
	var projectID any
	if proj != nil {
		projectID = proj.ID
		sess.ProjectID = proj.ID
	}
	if _, err := t.ExecContext(ctx, `UPDATE sessions SET project_id = ?, cwd = ?, root = ?, host = ?, user = ?, last_seen = ?,
		model = COALESCE(?, model), transcript = COALESCE(?, transcript), attended = COALESCE(?, attended) WHERE id = ?`,
		projectID, cwd, root, host, user, ts(now), emptyNull(model), emptyNull(transcript), boolArg(req.Ctx.Attended), sid); err != nil {
		return nil, nil, err
	}
	sess.Cwd, sess.Root, sess.Host, sess.User, sess.LastSeen = cwd, root, host, user, now
	return sess, proj, nil
}

// Reap demotes sessions that went silent: working ones become idle, long-silent ones end.
func (s *Service) Reap(ctx context.Context) error {
	now := s.now()
	closed, err := s.closedInAgy(ctx, now)
	if err != nil {
		return err
	}
	return s.write(ctx, func(t *txn) error {
		rows, err := s.sessionsWhere(ctx, t, `state != 'ended' AND last_seen < ?`, ts(now.Add(-quietAfter)))
		if err != nil {
			return err
		}
		for _, sess := range rows {
			var proj *projectRow
			if sess.ProjectID != "" {
				proj, _ = s.projectByRef(ctx, t, sess.ProjectID)
			}
			switch {
			case (now.Sub(sess.LastSeen) > 36*time.Hour || closed[sess.ID].Equal(sess.LastSeen)) && !s.Listening(sess.ID):
				err = s.setSessionState(ctx, t, sess, proj, sessEnded, "")
			case sess.State == sessWorking:
				err = s.setSessionStateAt(ctx, t, sess, proj, sessIdle, "", sess.LastSeen.Add(quietAfter))
			}
			if err != nil {
				return err
			}
		}
		if err := t.forgetVersions(ctx, now); err != nil {
			return err
		}
		return t.forgetServers(ctx, now)
	})
}

// resumable says whether AIPM knows how to resume the session headlessly. Of Antigravity only the
// conversations of its agy command: one of its app belongs to the app, and lives in another folder.
func resumable(r *sessionRow) bool {
	if r.Agent == "antigravity" {
		return strings.Contains(strings.ReplaceAll(r.Transcript.String, `\`, "/"), "/.gemini/antigravity-cli/")
	}
	return r.Agent == "claude" || r.Agent == "codex"
}

// agyListEvery is how often agy is asked which conversations are open, while some may be closed.
const agyListEvery = 10 * time.Minute

// closedInAgy names the sessions of this machine whose conversation agy says is open nowhere, with
// when each was last seen: Antigravity has no hook for the end of a conversation.
func (s *Service) closedInAgy(ctx context.Context, now time.Time) (map[string]time.Time, error) {
	if now.Sub(s.agyAsked) < agyListEvery {
		return nil, nil
	}
	rows, err := s.sessionsWhere(ctx, s.db, `agent = 'antigravity' AND host = ? AND state = 'idle' AND last_seen < ?`, s.Host, ts(now.Add(-quietAfter)))
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(r *sessionRow) bool { return !resumable(r) })
	if len(rows) == 0 {
		return nil, nil
	}
	s.agyAsked = now
	states := s.agyStates(ctx)
	out := map[string]time.Time{}
	for _, r := range rows {
		if states[r.NativeID] == "idle" {
			out[r.ID] = r.LastSeen
		}
	}
	return out, nil
}

// agyStates asks agy which of its conversations are open in some process, "active", and which are
// not, "idle". It is empty when agy cannot say.
func (s *Service) agyStates(ctx context.Context) map[string]string {
	bin, err := s.LookPath("antigravity")
	if err != nil {
		return nil
	}
	list, err := s.Output(ctx, bin, "conversations", "list", "--limit", "0")
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, line := range strings.Split(list, "\n") {
		// id, size, its unit, day, time, state, and then the title, which may say anything
		if f := strings.Fields(line); len(f) > 5 && (f[5] == "idle" || f[5] == "active") {
			out[f[0]] = f[5]
		}
	}
	return out
}

// agyPermissions are the settings for one run of agy that let it use the AIPM tools: without a
// person there, agy refuses every tool that would have to ask. A list given for one run replaces
// the human's list of that name, so theirs goes along; what they deny or want to be asked about is
// in other lists and stays in force (tried with agy 1.6.4).
func agyPermissions(home string) string {
	const ours = "mcp(aipm_aipm/*)" // the plugin's name, then the server's
	var theirs struct {
		Permissions struct{ Allow []string }
	}
	if raw, err := os.ReadFile(filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")); err == nil {
		if json.Unmarshal(raw, &theirs) != nil {
			theirs.Permissions.Allow = nil // agy does not read such a file either
		}
	}
	allow := theirs.Permissions.Allow
	if !slices.Contains(allow, ours) {
		allow = append(allow, ours)
	}
	out, _ := json.Marshal(map[string]any{"permissions": map[string]any{"allow": allow}})
	return string(out)
}

// WakePrompt is what a headlessly resumed session is told.
const WakePrompt = "AIPM has messages from the human waiting for this project. Call the aipm inbox_check tool, act on what it returns, then continue the plan."

// WakeSession resumes an ended session headlessly so it picks up pending messages (human action).
func (s *Service) WakeSession(ctx context.Context, id string) (gen.WakeResult, error) {
	var out gen.WakeResult
	sess, err := s.sessionByID(ctx, s.db, id)
	if err != nil {
		return out, err
	}
	if sess == nil {
		return out, errNotFound("session %q not found", id)
	}
	if sess.State != sessEnded {
		return out, errConflict("this session is still open; it receives messages at its next checkpoint, or type in it")
	}
	if sess.Host != s.Host {
		return out, errConflict("this session ran on %s; it can only be resumed there", sess.Host)
	}
	if !resumable(sess) {
		return out, errConflict("AIPM can resume only the conversations of Antigravity's agy command: open this one in Antigravity and write in it")
	}
	name := integrations.AgentProgram(sess.Agent)
	var args []string
	switch sess.Agent {
	case "claude":
		// A headless run cannot ask for permission, so the AIPM tools are allowed up front: the
		// agent must at least be able to read its messages and report back. Everything else
		// follows the human's own Claude Code settings.
		// The prompt goes before --allowedTools, which takes every value after it.
		args = []string{"-p", "--resume", sess.NativeID, WakePrompt, "--allowedTools", "mcp__plugin_aipm_aipm"}
	case "codex":
		// Codex refuses to run outside a trusted git repository unless told to skip that check;
		// the session already ran in this directory (verified with Codex 0.170).
		args = []string{"exec", "resume", "--skip-git-repo-check", sess.NativeID, WakePrompt}
	case "antigravity":
		if s.agyStates(ctx)[sess.NativeID] == "active" {
			return out, errConflict("this conversation is still open in a terminal: write in it there")
		}
		home, _ := os.UserHomeDir()
		args = []string{"--conversation", sess.NativeID, "--settings", agyPermissions(home), "-p", WakePrompt}
	}
	bin, err := s.LookPath(sess.Agent)
	if err != nil {
		return out, errConflict("%s is not installed on this machine", name)
	}
	dir := sess.Cwd
	if dir == "" {
		dir = sess.Root
	}
	if err := s.Exec(dir, s.logFile("wake"), bin, args...); err != nil {
		return out, errConflict("could not start %s: %v", name, err)
	}
	shown := make([]string, len(args))
	for i, arg := range args {
		shown[i] = arg
		if arg == WakePrompt {
			shown[i] = "\"…\""
		} else if strings.Contains(arg, `"`) {
			shown[i] = "'" + arg + "'"
		}
	}
	out = gen.WakeResult{Started: true, Command: name + " " + strings.Join(shown, " ")}
	var proj *projectRow
	if sess.ProjectID != "" {
		proj, _ = s.projectByRef(ctx, s.db, sess.ProjectID)
	}
	err = s.write(ctx, func(t *txn) error {
		return t.emit(ctx, evt{Type: "session.wake", Project: proj, Session: sess.ID, Actor: "human",
			Summary: fmt.Sprintf("Human resumed the %s session headlessly", sess.Agent)})
	})
	return out, err
}

func (s *Service) logFile(kind string) string {
	dir := filepath.Join(s.DataDir, "runs")
	_ = os.MkdirAll(dir, 0o700)
	return filepath.Join(dir, fmt.Sprintf("%s-%s.log", kind, s.now().Format("20060102-150405")))
}

// startGrace is how long a started command is watched for an immediate failure.
const startGrace = 1500 * time.Millisecond

// execDetached starts a command and lets it run on; its output goes to logPath. A command
// that fails within the first moments (a wrong flag, an untrusted directory) is reported as
// an error with the end of what it printed, instead of looking like a successful start.
func execDetached(dir, logPath, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		cmd.Stdout, cmd.Stderr = f, f
		defer f.Close()
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err == nil {
			return nil
		}
		out, _ := os.ReadFile(logPath)
		if len(out) > 400 {
			out = out[len(out)-400:]
		}
		return fmt.Errorf("it stopped at once (%v): %s", err, strings.TrimSpace(string(out)))
	case <-time.After(startGrace):
		return nil
	}
}

// runForOutput runs a command that is expected to answer within seconds.
func runForOutput(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

func nullBool(v sql.NullBool) *bool {
	if !v.Valid {
		return nil
	}
	return &v.Bool
}

func boolArg(p *bool) any {
	if p == nil {
		return nil
	}
	return *p
}

// awaitsAnswer reports whether the session asked a decision that is still open.
func (s *Service) awaitsAnswer(ctx context.Context, db q, session string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM decisions WHERE asked_by = ? AND status = 'open'`, session).Scan(&n)
	return n > 0, err
}
