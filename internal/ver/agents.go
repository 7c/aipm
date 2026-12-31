package ver

import "strings"

// A machine is behind when a newer version would give its agents something: another tool, other
// words in a tool, a hook that does more, a newer skill. A version that changed only the board
// gives them nothing, and whoever updated every machine for it did so for nothing (the human,
// 2026-12-31, asked whether a machine should count as behind then: "i agree" that it should
// not). So every build says since which version its agents' side is the same.

// AgentsSince is the oldest version that gives agents what this build gives them: the aipm
// command, its tools as agents read them, and the files it installs into an agent. A machine on
// that version or a newer one misses nothing.
//
// A test of the aipm command holds it: while the agents' side is as Published has it, this is
// PublishedAgentsSince; from the first change on, it is the version on the way.
const AgentsSince = "0.16.0"

// Enough is the oldest version that a machine may have and miss nothing for its agents, as a
// server of this version knows it: for the version that machines should have (ToHave), the
// version since which the agents' side is the same. since is that for the server's own build,
// publishedSince for the version that was out before it. Where that is not known for certain, a
// machine needs the version to have itself. Empty when the server cannot say which that is.
func Enough(server, published, since, publishedSince string) string {
	have := ToHave(server, published)
	if have == "" {
		return ""
	}
	// What is to have is the server's own version, or the one before it: each has its own "since".
	enough := publishedSince
	if v := Read(server); (v.Kind == Released || v.Kind == Tried) && !v.Changed {
		enough = since
	}
	if Read(enough).Kind != Released || Compare(enough, have) == Newer || Compare(enough, have) == Different {
		return have
	}
	return strings.TrimPrefix(enough, "v")
}
