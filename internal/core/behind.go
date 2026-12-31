package core

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/ver"
)

// An agent works with the AIPM that is installed on its machine: the aipm command behind its
// hooks and tools, and the files that the command put into the agent (the skill, the hooks). On a
// machine where that is older than the newest version, tools and rules are missing, and nobody notices:
// the agent does what it was told, and it was told less.
//
// So every hook call says the version of the command and of the files, and the server tells a
// session whose side is older: at its start, and then at most once a day. Only what is certain
// is said, and only when there is something to install: a machine is compared with the newest
// published version that the server knows (toHave), not with the server's own build. A board
// that runs a build on the way to its next version would otherwise call every machine behind
// that has all there is. Who is told to update and is no better off after it goes round in
// circles.

// SourcePackage is what `go install` gets the aipm command from.
const SourcePackage = "github.com/7c/aipm/cmd/aipm"

// firstToSay is the first version whose command says its version with a hook.
const firstToSay = "0.12"

// behindAgain is how long a session that was told is left alone.
const behindAgain = 24 * time.Hour

var agentNames = map[string]string{"claude": "Claude Code", "codex": "Codex", "antigravity": "Antigravity"}

// wanted is what a machine is held against: the version to install when it is behind, and the
// oldest version that is enough.
type wanted struct {
	// have is the version that machines should have, as this server knows it: its own when that is
	// one anybody can install, else the newest one published before it. Empty when it cannot say.
	have string
	// enough is the oldest version that gives agents all that have gives them: since then the
	// command, its tools and the files it installs are the same (the human, 2026-12-31: a machine
	// counts as behind only when the agents' side changed). A machine on it misses nothing.
	enough string
	// own is the server's own build, and ownSince the oldest version that gives agents what that
	// build gives them: a command of the same build has files that are held against it.
	own, ownSince string
}

func (s *Service) wanted() wanted {
	return wanted{have: ver.ToHave(s.Version, s.Published), enough: ver.Enough(s.Version, s.Published, s.AgentsSince, s.PublishedAgentsSince),
		own: s.Version, ownSince: s.AgentsSince}
}

// Enough is the oldest version that a machine may have and be up to date, as this server holds
// machines against it, or "" when the server cannot say.
func (s *Service) Enough() string { return s.wanted().enough }

// EnoughForCommands is what the server tells a command that asks: the oldest version of the aipm
// command that misses nothing of what this server's own build gives agents. It is "" where no
// published version is that: a build on the way whose agents' side changed already gives agents
// something that nothing out there has, and a command must not be told that it lacks nothing.
func (s *Service) EnoughForCommands() string {
	w := s.wanted()
	if w.enough == "" || ver.Read(w.ownSince).Kind != ver.Released {
		return ""
	}
	if order := ver.Compare(w.ownSince, w.have); order == ver.Newer || order == ver.Different || order == ver.Unclear {
		return ""
	}
	return w.enough
}

// versionLevel says how a machine stands to what there is for its agents, from what its hooks said.
func versionLevel(w wanted, tools, plugin string) gen.VersionLevel {
	switch {
	case w.have == "":
		return gen.VersionUpToDate // nobody can tell
	case tools == "":
		return gen.VersionNotSaid
	case ver.Compare(tools, w.enough) == ver.Older:
		return gen.VersionOlder
	case plugin != "" && ver.Compare(plugin, tools) == ver.Older && filesLack(w, tools, plugin):
		return gen.VersionFilesOlder
	}
	return gen.VersionUpToDate
}

// filesLack says whether files that are older than their command lack something. Files from a
// version that is enough are the files of the command. A command newer than anything the server
// knows is held against itself, unless it is the server's own build, whose "since" the server knows.
func filesLack(w wanted, tools, plugin string) bool {
	if ver.Compare(tools, w.have) != ver.Newer {
		return ver.Compare(plugin, w.enough) == ver.Older
	}
	if ver.Compare(tools, w.own) == ver.Same && ver.Read(w.ownSince).Kind == ver.Released {
		return ver.Compare(plugin, w.ownSince) == ver.Older
	}
	return true
}

// behindWords says whether the AIPM of a session is behind, from the versions that its hooks
// said: told is for the agent, shown is one line for the human. Both are empty when it is not
// behind, or when nobody can tell. have is the version to have. hooked says that a hook spoke for
// the session at all: one that is known from the tools alone has no command that could say a
// version.
func behindWords(w wanted, agent, tools, plugin string, hooked bool) (told, shown string) {
	if !hooked {
		return "", ""
	}
	// One command for every agent on that machine: who updates for one wants the others too.
	const install = "`aipm install available`"
	// Updating is the human's job (the human, 2026-12-30): the agent passes on what is behind and
	// what they run. It is not told to update, and not to get their word for it either: an agent
	// that asks "shall I?" has offered it.
	const tell = "Tell the human so in your next reply, with what they run to update"
	const theirs = "Updating is the human's job: never do it by yourself, and do not offer to do it."
	const look = "To look again: the version tool, or aipm version."
	command := ""
	have := w.have
	switch versionLevel(w, tools, plugin) {
	case gen.VersionNotSaid:
		command = "does not say its version, so it is older than " + firstToSay
		shown = fmt.Sprintf("an aipm that says no version, older than the newest version (%s)", have)
	case gen.VersionOlder:
		command = "is " + tools
		shown = fmt.Sprintf("aipm %s, older than the newest version (%s)", tools, have)
	case gen.VersionFilesOlder:
		name := agentNames[agent]
		if name == "" {
			name = agent
		}
		return fmt.Sprintf("[AIPM] The files that AIPM installed into %s here are from %s, and the aipm command is %s: the skill and the hooks are out of date. "+
				"%s them: %s. %s %s", name, plugin, tools, tell, install, theirs, look),
			fmt.Sprintf("files of %s, older than its aipm (%s)", plugin, tools)
	default:
		return "", ""
	}
	return fmt.Sprintf("[AIPM] The AIPM on this machine is behind: the aipm command here %s, and version %s is out. "+
		"Tools and rules that the human counts on may be missing in this session. %s it: `go install %s@v%s`, and then %s. %s %s",
		command, have, tell, SourcePackage, have, install, theirs, look), shown
}

// toolsSaid writes down the versions that a hook call says, and gives what the session is to be
// told now, at its start or at a prompt: the first time, and then when it was last told a day ago.
func (s *Service) toolsSaid(ctx context.Context, t *txn, sess *sessionRow, hc gen.HookContext, event string) (string, error) {
	sid, agent := sess.ID, sess.Agent
	tools, plugin := clip(strings.TrimSpace(deref(hc.Tools, "")), 80), clip(strings.TrimSpace(deref(hc.Plugin, "")), 80)
	if _, err := t.ExecContext(ctx, `UPDATE sessions SET hooked = 1, tools_version = ?, plugin_version = ? WHERE id = ?`, tools, plugin, sid); err != nil {
		return "", err
	}
	if err := t.versionSaid(ctx, sess.Host, sess.User, agent, tools, plugin, s.now()); err != nil {
		return "", err
	}
	told, _ := behindWords(s.wanted(), agent, tools, plugin, true)
	if told == "" || event != "SessionStart" && event != "UserPromptSubmit" {
		return "", nil
	}
	var last sql.NullString
	if err := t.QueryRowContext(ctx, `SELECT behind_told_at FROM sessions WHERE id = ?`, sid).Scan(&last); err != nil {
		return "", err
	}
	// A session starts again when it is compacted, resumed or cleared, many times a day: a new one
	// was never told, and that is how the start of a session is known here.
	now := s.now()
	if last.Valid && now.Sub(parseTS(last.String)) < behindAgain {
		return "", nil
	}
	_, err := t.ExecContext(ctx, `UPDATE sessions SET behind_told_at = ? WHERE id = ?`, ts(now), sid)
	return told, err
}
