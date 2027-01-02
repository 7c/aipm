package core

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// migrations are applied in order; the database remembers how many it has (user_version).
// Never edit an entry that has shipped: add a new one.
var migrations = []string{
	schemaSQL,
	`ALTER TABLE sessions ADD COLUMN attended INTEGER`,
	`ALTER TABLE projects ADD COLUMN stacks TEXT NOT NULL DEFAULT '[]';
	 ALTER TABLE projects ADD COLUMN theme TEXT;
	 CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);`,
	`CREATE TABLE IF NOT EXISTS agent_tokens (
	   id TEXT PRIMARY KEY, name TEXT NOT NULL, hash TEXT NOT NULL UNIQUE, created_at TEXT NOT NULL, last_used_at TEXT);
	 CREATE TABLE IF NOT EXISTS human_sessions (
	   hash TEXT PRIMARY KEY, created_at TEXT NOT NULL, expires_at TEXT NOT NULL);`,
	`ALTER TABLE decisions ADD COLUMN snoozed_until TEXT`,
	`CREATE TABLE IF NOT EXISTS queue_entries (
	   id TEXT PRIMARY KEY,
	   project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	   item_id TEXT REFERENCES items(id) ON DELETE SET NULL,
	   body TEXT NOT NULL, position INTEGER NOT NULL, created_at TEXT NOT NULL);
	 CREATE INDEX IF NOT EXISTS idx_queue_project ON queue_entries (project_id, position);
	 ALTER TABLE projects ADD COLUMN queue_paused INTEGER NOT NULL DEFAULT 0;`,
	`CREATE TABLE IF NOT EXISTS todos (
	   id TEXT PRIMARY KEY,
	   project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	   code TEXT NOT NULL,
	   ref TEXT,
	   title TEXT NOT NULL,
	   notes TEXT NOT NULL DEFAULT '',
	   owner TEXT NOT NULL,
	   recur_every INTEGER, recur_unit TEXT,
	   due_at TEXT, done_at TEXT, done_by TEXT,
	   done_count INTEGER NOT NULL DEFAULT 0,
	   metadata TEXT NOT NULL DEFAULT '{}',
	   item_id TEXT REFERENCES items(id) ON DELETE SET NULL,
	   created_by TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
	   UNIQUE (project_id, code));
	 CREATE UNIQUE INDEX IF NOT EXISTS idx_todos_ref ON todos (project_id, ref) WHERE ref IS NOT NULL;
	 CREATE INDEX IF NOT EXISTS idx_todos_project ON todos (project_id);
	 ALTER TABLE projects ADD COLUMN todo_seq INTEGER NOT NULL DEFAULT 0;`,
	`ALTER TABLE projects ADD COLUMN standing_after INTEGER;
	 ALTER TABLE projects ADD COLUMN standing_since TEXT;
	 ALTER TABLE decisions ADD COLUMN answered_by TEXT;`,
	`ALTER TABLE agent_tokens ADD COLUMN address TEXT;
	 ALTER TABLE human_sessions ADD COLUMN id TEXT NOT NULL DEFAULT '';
	 ALTER TABLE human_sessions ADD COLUMN name TEXT NOT NULL DEFAULT '';
	 ALTER TABLE human_sessions ADD COLUMN address TEXT;
	 ALTER TABLE human_sessions ADD COLUMN admin TEXT NOT NULL DEFAULT '';` + browserIDsSQL,
	// What the mirrored list (TODO.md) said about a todo the last time, as JSON; NULL: never in it.
	`ALTER TABLE todos ADD COLUMN listed TEXT;`,
	`ALTER TABLE decisions ADD COLUMN dismissed_as TEXT;
	 ALTER TABLE decisions ADD COLUMN dismissed_at TEXT;
	 CREATE INDEX IF NOT EXISTS idx_messages_decision ON messages (decision_id);`,
	// When the human wrote a message, if that was before it went out: an Up next entry.
	`ALTER TABLE messages ADD COLUMN written_at TEXT;`,
	// When a plan was finished, archived (and by whom), and last kept by an agent.
	`ALTER TABLE plans ADD COLUMN finished_at TEXT;
	 ALTER TABLE plans ADD COLUMN archived_at TEXT;
	 ALTER TABLE plans ADD COLUMN archived_by TEXT;
	 ALTER TABLE plans ADD COLUMN kept_at TEXT;`,
	// A todo closed as not needed any more, and the exchange about a todo between the human
	// and agents.
	`ALTER TABLE todos ADD COLUMN not_needed INTEGER NOT NULL DEFAULT 0;
	 CREATE TABLE IF NOT EXISTS todo_replies (
	   id TEXT PRIMARY KEY,
	   todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE CASCADE,
	   author TEXT NOT NULL,
	   human INTEGER NOT NULL,
	   kind TEXT NOT NULL,
	   body TEXT NOT NULL,
	   message_id TEXT,
	   created_at TEXT NOT NULL);
	 CREATE INDEX IF NOT EXISTS idx_todo_replies ON todo_replies (todo_id, created_at);`,
	// The human put a todo off until then.
	`ALTER TABLE todos ADD COLUMN later_until TEXT;`,
	// Turns of a session since it last reported to the board, when that was, whether it was
	// reminded since, and when the human last gave it something to do.
	`ALTER TABLE sessions ADD COLUMN quiet_turns INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE sessions ADD COLUMN reported_at TEXT;
	 ALTER TABLE sessions ADD COLUMN reminded INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE sessions ADD COLUMN turn_at TEXT;`,
	// House rules: every version the human saved, where a project keeps them and which it leaves
	// out, what its files of instructions have of them, and what each session was told.
	`CREATE TABLE IF NOT EXISTS rule_versions (
	   version INTEGER PRIMARY KEY,
	   note TEXT NOT NULL DEFAULT '',
	   rules TEXT NOT NULL,
	   restored_from INTEGER,
	   saved_at TEXT NOT NULL);
	 ALTER TABLE projects ADD COLUMN rules_kept TEXT NOT NULL DEFAULT 'board';
	 ALTER TABLE projects ADD COLUMN rules_left_out TEXT NOT NULL DEFAULT '[]';
	 ALTER TABLE projects ADD COLUMN rules_files TEXT;
	 ALTER TABLE projects ADD COLUMN rules_files_at TEXT;
	 ALTER TABLE sessions ADD COLUMN rules_told TEXT;`,
	// Which session was on which server, whom an agent was warned about, what it is told at its
	// next step, and what the human set for a project.
	`CREATE TABLE IF NOT EXISTS server_uses (
	   server TEXT NOT NULL,
	   session TEXT NOT NULL,
	   called TEXT,
	   project_id TEXT REFERENCES projects(id) ON DELETE CASCADE,
	   first_used TEXT NOT NULL,
	   last_used TEXT NOT NULL,
	   times INTEGER NOT NULL DEFAULT 1,
	   PRIMARY KEY (server, session));
	 CREATE TABLE IF NOT EXISTS server_warnings (
	   who TEXT NOT NULL,
	   server TEXT NOT NULL,
	   project_id TEXT NOT NULL,
	   at TEXT NOT NULL,
	   PRIMARY KEY (who, server, project_id));
	 ALTER TABLE sessions ADD COLUMN say_next TEXT;
	 ALTER TABLE projects ADD COLUMN server_watch INTEGER NOT NULL DEFAULT 1;
	 ALTER TABLE projects ADD COLUMN servers_ignored TEXT NOT NULL DEFAULT '[]';`,
	// Up to which event the human has seen a project. The marker for all projects is a setting;
	// the later of the two counts.
	`CREATE TABLE IF NOT EXISTS project_seen (
	   project_id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
	   seq INTEGER NOT NULL,
	   at TEXT NOT NULL);`,
	// What an agent said it did with a message; which session was reminded that it did not
	// acknowledge it; and that the human let that be, as they did with all that is older than this.
	// When a session last ended a turn, which is not when it was closed or fell silent.
	`ALTER TABLE messages ADD COLUMN reply TEXT;
	 ALTER TABLE messages ADD COLUMN reminded_to TEXT;
	 ALTER TABLE messages ADD COLUMN let_be INTEGER NOT NULL DEFAULT 0;
	 UPDATE messages SET let_be = 1 WHERE status = 'delivered';
	 ALTER TABLE sessions ADD COLUMN turn_ended_at TEXT;`,
	// What projects asked the vault for: vault is its address, id and access_id are the vault's own.
	`CREATE TABLE IF NOT EXISTS vault_asks (
	   id TEXT PRIMARY KEY,
	   project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	   code TEXT NOT NULL, vault TEXT NOT NULL,
	   service TEXT NOT NULL, package TEXT NOT NULL, gives TEXT NOT NULL, hours INTEGER NOT NULL, reason TEXT NOT NULL, session TEXT,
	   status TEXT NOT NULL, needs_owner INTEGER NOT NULL DEFAULT 0,
	   asked_at TEXT NOT NULL, answered_at TEXT, answered_by TEXT, note TEXT,
	   access_id TEXT, account TEXT, ends_at TEXT, ended_at TEXT, problem TEXT,
	   UNIQUE (project_id, code));
	 CREATE INDEX IF NOT EXISTS idx_vault_asks_open ON vault_asks (vault, status);
	 ALTER TABLE projects ADD COLUMN vault_seq INTEGER NOT NULL DEFAULT 0;`,
	`ALTER TABLE vault_asks ADD COLUMN asked_from TEXT;`,
	// Since when an agent of the project waits for the vault to be opened at all.
	`ALTER TABLE projects ADD COLUMN vault_shut TEXT;`,
	// What a todo was before it was last ticked off or closed, by whom and when, as JSON: for as long
	// as that can be taken back.
	`ALTER TABLE todos ADD COLUMN before_tick TEXT;`,
	// A question is revised under its code: which version it is, what changed, what the human asked
	// for and which version answered that, and the versions before.
	`ALTER TABLE decisions ADD COLUMN version INTEGER NOT NULL DEFAULT 1;
	 ALTER TABLE decisions ADD COLUMN what_changed TEXT;
	 ALTER TABLE decisions ADD COLUMN revised_at TEXT;
	 ALTER TABLE decisions ADD COLUMN revision_text TEXT;
	 ALTER TABLE decisions ADD COLUMN revision_at TEXT;
	 ALTER TABLE decisions ADD COLUMN revision_answered INTEGER;
	 ALTER TABLE decisions ADD COLUMN revision_message TEXT;
	 CREATE TABLE IF NOT EXISTS decision_versions (
	   decision_id TEXT NOT NULL REFERENCES decisions(id) ON DELETE CASCADE,
	   version INTEGER NOT NULL,
	   question TEXT NOT NULL, context TEXT NOT NULL, options TEXT NOT NULL,
	   what_changed TEXT, at TEXT NOT NULL,
	   PRIMARY KEY (decision_id, version));`,
	// What the title of a todo was before an agent reworded it, on the entry of its exchange that says so.
	`ALTER TABLE todo_replies ADD COLUMN before TEXT;`,
	// Pictures that the human sends with an answer, a reply or a note. The bytes are files in the
	// data folder; message_id is empty until one is sent with something.
	`CREATE TABLE IF NOT EXISTS pictures (
	   id TEXT PRIMARY KEY,
	   project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	   type TEXT NOT NULL, bytes INTEGER NOT NULL, width INTEGER, height INTEGER,
	   message_id TEXT, created_at TEXT NOT NULL);
	 CREATE INDEX IF NOT EXISTS idx_pictures_message ON pictures (message_id);`,
	// The Security list: what agents found in things of third parties. A finding outlives its
	// project, under the name it had. same is what makes a report the same one again.
	`CREATE TABLE IF NOT EXISTS security_findings (
	   id TEXT PRIMARY KEY,
	   seq INTEGER NOT NULL UNIQUE,
	   project_id TEXT REFERENCES projects(id) ON DELETE SET NULL,
	   project_handle TEXT NOT NULL, project_name TEXT NOT NULL,
	   same TEXT NOT NULL,
	   title TEXT NOT NULL, severity TEXT NOT NULL, kind TEXT NOT NULL, name TEXT NOT NULL, version TEXT NOT NULL,
	   stack TEXT NOT NULL DEFAULT '[]', details TEXT NOT NULL, reference TEXT NOT NULL DEFAULT '',
	   state TEXT NOT NULL DEFAULT 'open', closed_at TEXT, closed_note TEXT NOT NULL DEFAULT '',
	   unseen INTEGER NOT NULL DEFAULT 1, asked INTEGER NOT NULL DEFAULT 0, seen_at TEXT,
	   times INTEGER NOT NULL DEFAULT 1, again_at TEXT,
	   reported_by TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
	 CREATE INDEX IF NOT EXISTS idx_security_same ON security_findings (project_id, same);
	 CREATE TABLE IF NOT EXISTS security_words (
	   id TEXT PRIMARY KEY,
	   finding_id TEXT NOT NULL REFERENCES security_findings(id) ON DELETE CASCADE,
	   author TEXT NOT NULL, human INTEGER NOT NULL, body TEXT NOT NULL, message_id TEXT, created_at TEXT NOT NULL);
	 CREATE INDEX IF NOT EXISTS idx_security_words ON security_words (finding_id);`,
	// Which AIPM a session works with, as its hooks say: the version of the command and of the
	// files it installed into the agent, and when the session was last told that it is behind.
	`ALTER TABLE sessions ADD COLUMN hooked INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE sessions ADD COLUMN tools_version TEXT NOT NULL DEFAULT '';
	 ALTER TABLE sessions ADD COLUMN plugin_version TEXT NOT NULL DEFAULT '';
	 ALTER TABLE sessions ADD COLUMN behind_told_at TEXT;`,
	// The version map: what each agent on each machine said it runs, one line for each day (UTC)
	// and each pair of versions, with the first and the last time it said so.
	`CREATE TABLE IF NOT EXISTS version_days (
	   host TEXT NOT NULL, user TEXT NOT NULL, agent TEXT NOT NULL, day TEXT NOT NULL,
	   tools TEXT NOT NULL, plugin TEXT NOT NULL,
	   first_at TEXT NOT NULL, last_at TEXT NOT NULL,
	   PRIMARY KEY (host, user, agent, day, tools, plugin));`,
	// What the notes of the human's todo said before an agent reworded them.
	`ALTER TABLE todo_replies ADD COLUMN before_notes TEXT;`,
	// What a finding is about in its standard form: the registry of a package beside its name; the
	// addresses of advisories and of the thing itself. The human's own notes on a finding, which
	// stand in its thread and go to no agent. And the tokens for the Security list: the human
	// sees a token again after it was made, so its value is kept, beside the hash it is found by.
	`ALTER TABLE security_findings ADD COLUMN ecosystem TEXT NOT NULL DEFAULT '';
	 ALTER TABLE security_findings ADD COLUMN advisories TEXT NOT NULL DEFAULT '[]';
	 ALTER TABLE security_findings ADD COLUMN links TEXT NOT NULL DEFAULT '[]';
	 ALTER TABLE security_words ADD COLUMN note INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE security_words ADD COLUMN edited_at TEXT;
	 CREATE TABLE IF NOT EXISTS security_tokens (
	   id TEXT PRIMARY KEY, name TEXT NOT NULL, token TEXT NOT NULL, hash TEXT NOT NULL UNIQUE,
	   can_read INTEGER NOT NULL DEFAULT 0, can_write INTEGER NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1,
	   expires_at TEXT, addresses TEXT NOT NULL DEFAULT '[]', created_at TEXT NOT NULL,
	   last_used_at TEXT, last_used_from TEXT, uses INTEGER NOT NULL DEFAULT 0);
	 CREATE UNIQUE INDEX IF NOT EXISTS idx_security_tokens_name ON security_tokens (name COLLATE NOCASE);`,
	// What a token with write does to the list. A line of a finding's thread says what kind it is:
	// a note of the human's (which the entry before marked by a column of its own: a board that
	// ran a build on the way has such notes, and they are brought along), or what was changed in
	// the finding (kind 'change', with what the changed part said before). Who closed a finding,
	// by name and, where it was a token, by the token itself; which token wrote something; and
	// the report as it was first written, once somebody changed it (what a token wrote on a board
	// on the way is its own by the name it has). And the tags on findings: a word or two each,
	// with who set it.
	`ALTER TABLE security_findings ADD COLUMN closed_by TEXT NOT NULL DEFAULT '';
	 ALTER TABLE security_findings ADD COLUMN closed_token TEXT;
	 ALTER TABLE security_findings ADD COLUMN first_report TEXT;
	 ALTER TABLE security_words ADD COLUMN kind TEXT NOT NULL DEFAULT '';
	 UPDATE security_words SET kind = 'note' WHERE note = 1;
	 ALTER TABLE security_words DROP COLUMN note;
	 ALTER TABLE security_words ADD COLUMN before TEXT;
	 ALTER TABLE security_words ADD COLUMN token_id TEXT;
	 UPDATE security_words SET token_id = (SELECT t.id FROM security_tokens t WHERE 'token:' || t.name = security_words.author) WHERE author LIKE 'token:%';
	 CREATE TABLE IF NOT EXISTS security_tags (
	   finding_id TEXT NOT NULL REFERENCES security_findings(id) ON DELETE CASCADE,
	   tag TEXT NOT NULL, by TEXT NOT NULL, created_at TEXT NOT NULL,
	   PRIMARY KEY (finding_id, tag));
	 CREATE INDEX IF NOT EXISTS idx_security_tags_tag ON security_tags (tag);`,
	// Feedback: what agents would improve in the things a project uses, each with a markdown body
	// and what it is about, and its thread: what the human and agents wrote on it, what the human
	// asked (with the message that took the question out), how it stands, and what an agent
	// changed. A project that is gone leaves its feedback, under the name it had. The last code
	// that was given is kept apart: one that was removed for good is not given again.
	`CREATE TABLE IF NOT EXISTS feedback (
	   id TEXT PRIMARY KEY,
	   seq INTEGER NOT NULL UNIQUE,
	   project_id TEXT REFERENCES projects(id) ON DELETE SET NULL,
	   project_handle TEXT NOT NULL, project_name TEXT NOT NULL,
	   same TEXT NOT NULL, name_key TEXT NOT NULL,
	   title TEXT NOT NULL, kind TEXT NOT NULL, about TEXT NOT NULL, name TEXT NOT NULL,
	   impact TEXT NOT NULL, benefit TEXT NOT NULL, body TEXT NOT NULL,
	   version TEXT NOT NULL DEFAULT '', component TEXT NOT NULL DEFAULT '', place TEXT NOT NULL DEFAULT '',
	   frequency TEXT NOT NULL DEFAULT '', workaround TEXT NOT NULL DEFAULT '',
	   links TEXT NOT NULL DEFAULT '[]', stack TEXT NOT NULL DEFAULT '[]', labels TEXT NOT NULL DEFAULT '[]',
	   state TEXT NOT NULL DEFAULT 'open', state_at TEXT, state_note TEXT NOT NULL DEFAULT '',
	   unseen INTEGER NOT NULL DEFAULT 1, asked INTEGER NOT NULL DEFAULT 0, seen_at TEXT,
	   reported_by TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
	 CREATE INDEX IF NOT EXISTS idx_feedback_same ON feedback (project_id, same);
	 CREATE TABLE IF NOT EXISTS feedback_words (
	   id TEXT PRIMARY KEY,
	   feedback_id TEXT NOT NULL REFERENCES feedback(id) ON DELETE CASCADE,
	   kind TEXT NOT NULL, author TEXT NOT NULL, human INTEGER NOT NULL, body TEXT NOT NULL,
	   before TEXT, message_id TEXT, created_at TEXT NOT NULL);
	 CREATE INDEX IF NOT EXISTS idx_feedback_words ON feedback_words (feedback_id);
	 CREATE TABLE IF NOT EXISTS feedback_codes (last INTEGER NOT NULL);
	 INSERT INTO feedback_codes (last) VALUES (0);`,
	// Which of its labels the human put on a feedback: an agent's change of the labels leaves
	// those. An entry of its own, because the one above was on the public main branch for some
	// hours before this: a board built from there has run it.
	`ALTER TABLE feedback ADD COLUMN labels_human TEXT NOT NULL DEFAULT '[]';`,
	// The times that were stored with the zeros at their end cut off get their nine digits: the
	// same moments, written so that text sorts as they do.
	sameFormSQL(timesOfEntry36),
}

// timesOfEntry36 are the columns that held a time when entry 36 was written. The list belongs to
// that entry and is not added to: a column that comes later is written with nine digits from its
// first day.
var timesOfEntry36 = []string{
	"agent_tokens.created_at", "agent_tokens.last_used_at",
	"decision_versions.at",
	"decisions.answered_at", "decisions.created_at", "decisions.snoozed_until", "decisions.dismissed_at", "decisions.revised_at", "decisions.revision_at",
	"delivery_attempts.at",
	"events.ts",
	"feedback.state_at", "feedback.seen_at", "feedback.created_at", "feedback.updated_at",
	"feedback_words.created_at",
	"human_sessions.created_at", "human_sessions.expires_at",
	"items.started_at", "items.finished_at", "items.status_since", "items.created_at", "items.updated_at",
	"messages.delivered_at", "messages.acked_at", "messages.created_at", "messages.written_at",
	"pictures.created_at",
	"plan_documents.created_at",
	"plans.created_at", "plans.updated_at", "plans.finished_at", "plans.archived_at", "plans.kept_at",
	"project_seen.at",
	"projects.created_at", "projects.updated_at", "projects.standing_since", "projects.rules_files_at",
	"queue_entries.created_at",
	"rule_versions.saved_at",
	"security_findings.closed_at", "security_findings.seen_at", "security_findings.again_at", "security_findings.created_at", "security_findings.updated_at",
	"security_tags.created_at",
	"security_tokens.expires_at", "security_tokens.created_at", "security_tokens.last_used_at",
	"security_words.created_at", "security_words.edited_at",
	"server_uses.first_used", "server_uses.last_used",
	"server_warnings.at",
	"sessions.state_since", "sessions.last_seen", "sessions.started_at", "sessions.ended_at", "sessions.reported_at", "sessions.turn_at", "sessions.turn_ended_at", "sessions.behind_told_at",
	"todo_replies.created_at",
	"todos.due_at", "todos.done_at", "todos.created_at", "todos.updated_at", "todos.later_until",
	"vault_asks.asked_at", "vault_asks.answered_at", "vault_asks.ends_at", "vault_asks.ended_at",
	"version_days.first_at", "version_days.last_at",
}

// timesWrittenShort are the columns into which a version before the stored form wrote its times
// the short way: those of entry 36, and when a project's vault was shut, which that entry left
// out. They are brought into the stored form at every start, as an older version that is used
// again for a while writes them short again. The list is not added to either: no version that
// knows a later column writes a short time.
var timesWrittenShort = append(slices.Clone(timesOfEntry36), "projects.vault_shut")

// sameFormSQL writes the times in these columns ("table.column") the way ts writes them: with
// nine digits behind the second. It changes only what this program wrote itself and wrote
// shorter, a time in UTC that ends in Z, with or without digits behind the second: "...00Z" and
// "...00.04Z". Anything else stays as it is, and so does a time that has its nine digits.
func sameFormSQL(columns []string) string {
	var b strings.Builder
	for _, column := range columns {
		table, c, _ := strings.Cut(column, ".")
		// Behind the 19 signs up to the second comes "Z", or a point, digits and "Z".
		digits := "CASE WHEN length(" + c + ") > 21 THEN substr(" + c + ", 21, length(" + c + ") - 21) ELSE '' END"
		fmt.Fprintf(&b, `UPDATE %[1]s SET %[2]s = substr(%[2]s, 1, 19) || '.' || substr(%[3]s || '000000000', 1, 9) || 'Z'
	   WHERE length(%[2]s) BETWEEN 20 AND 29
	     AND %[2]s GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]*Z'
	     AND (length(%[2]s) = 20 OR (length(%[2]s) > 21 AND substr(%[2]s, 20, 1) = '.' AND %[3]s NOT GLOB '*[^0-9]*'));
	 `, table, c, digits)
	}
	return b.String()
}

// planRepairSQL keeps what a plan's status says and its finished, kept and archived times in
// step: plans finished before those existed take their last change as the time they were
// finished, and a plan that is open again is not finished, kept or archived. It runs at every
// start, since an older version that is used again for a while changes the status alone.
const planRepairSQL = `
	 UPDATE plans SET finished_at = updated_at WHERE finished_at IS NULL AND status IN ('done', 'abandoned');
	 UPDATE plans SET finished_at = NULL, archived_at = NULL, archived_by = NULL, kept_at = NULL
	   WHERE status NOT IN ('done', 'abandoned') AND (finished_at IS NOT NULL OR archived_at IS NOT NULL OR kept_at IS NOT NULL);`

// browserIDsSQL gives browsers that signed in before they were listed an id and a name. It runs
// at every start: an older version that is used again for a while leaves such rows too.
const browserIDsSQL = `
	 UPDATE human_sessions SET id = 'brw_' || lower(hex(randomblob(8))), name = 'A browser' WHERE id = '';`

func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
