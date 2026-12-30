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
// machine where that is older than the server, tools and rules are missing, and nobody notices:
// the agent does what it was told, and it was told less.
//
// So every hook call says the version of the command and of the files, and the server tells a
// session whose side is older: at its start, and then at most once a day. Only what is certain
// is said. Two builds on the way to the same version cannot be told apart, and who is told to
// update and is no better off after it goes round in circles.

// SourcePackage is what `go install` gets the aipm command from.
const SourcePackage = "github.com/7c/aipm/cmd/aipm"

// firstToSay is the first version whose command says its version with a hook.
const firstToSay = "0.12"

// behindAgain is how long a session that was told is left alone.
const behindAgain = 24 * time.Hour

var agentNames = map[string]string{"claude": "Claude Code", "codex": "Codex", "antigravity": "Antigravity"}

// behindWords says whether the AIPM of a session is behind the server, from the versions that
// its hooks said: told is for the agent, shown is one line for the human. Both are empty when it
// is not behind, or when nobody can tell. hooked says that a hook spoke for the session at all:
// one that is known from the tools alone has no command that could say a version.
func behindWords(server, agent, tools, plugin string, hooked bool) (told, shown string) {
	if !hooked || ver.Read(server).Kind == ver.Unnumbered {
		return "", ""
	}
	// One command for every agent on that machine: who updates for one wants the others too.
	const install = "aipm install available"
	const tell = "Tell the human in your next reply, and do not update it without their word."
	const look = "To look again: the version tool, or aipm version."
	command := ""
	switch {
	case tools == "":
		command = "does not say its version, so it is older than " + firstToSay
		shown = fmt.Sprintf("an aipm that says no version, older than the server (%s)", server)
	case ver.Compare(tools, server) == ver.Older:
		command = "is " + tools
		shown = fmt.Sprintf("aipm %s, older than the server (%s)", tools, server)
	}
	if command != "" {
		return fmt.Sprintf("[AIPM] The AIPM on this machine is behind the server: the aipm command here %s, and the server is %s. "+
			"Tools and rules that the human counts on may be missing in this session. %s %s Then: %s. %s",
			command, server, tell, howToGet(server), install, look), shown
	}
	if plugin != "" && ver.Compare(plugin, tools) == ver.Older {
		name := agentNames[agent]
		if name == "" {
			name = agent
		}
		return fmt.Sprintf("[AIPM] The files that AIPM installed into %s here are from %s, and the aipm command is %s: the skill and the hooks are out of date. "+
				"%s To update them: %s. %s", name, plugin, tools, tell, install, look),
			fmt.Sprintf("files of %s, older than its aipm (%s)", plugin, tools)
	}
	return "", ""
}

// howToGet says how a machine gets the version that the server runs, if anybody can get it.
func howToGet(server string) string {
	v, at := ver.Read(server), ""
	switch v.Kind {
	case ver.Released, ver.Tried:
		at = "v" + strings.TrimPrefix(server, "v")
	case ver.Between:
		at = v.Commit
	}
	if at == "" || v.Changed {
		return "The server runs a build that is not published: ask the human how this machine gets it."
	}
	return "To update: go install " + SourcePackage + "@" + at + "."
}

// toolsSaid writes down the versions that a hook call says, and gives what the session is to be
// told now, at its start or at a prompt: the first time, and then when it was last told a day ago.
func (s *Service) toolsSaid(ctx context.Context, t *txn, sid, agent string, hc gen.HookContext, event string) (string, error) {
	tools, plugin := clip(strings.TrimSpace(deref(hc.Tools, "")), 80), clip(strings.TrimSpace(deref(hc.Plugin, "")), 80)
	if _, err := t.ExecContext(ctx, `UPDATE sessions SET hooked = 1, tools_version = ?, plugin_version = ? WHERE id = ?`, tools, plugin, sid); err != nil {
		return "", err
	}
	told, _ := behindWords(s.Version, agent, tools, plugin, true)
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
