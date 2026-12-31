package ver

import (
	"os"
	"strings"
	"testing"
)

// What a comparison says in words is read by people and looked for by scripts.
func TestAComparisonInWords(t *testing.T) {
	for c, want := range map[Comparison]string{
		Same: "the same as this command", Older: "older than this command", Newer: "newer than this command",
		Different: "another build than this command", Unclear: "without a number to compare",
	} {
		if got := c.ToThis(); got != want {
			t.Errorf("%v: %q, want %q", c, got, want)
		}
	}
	for c, want := range map[Comparison]string{Unclear: "unclear", Different: "different", Same: "same", Older: "older", Newer: "newer"} {
		if got := c.String(); got != want {
			t.Errorf("%d: %q, want %q", c, got, want)
		}
	}
}

// The server tells a session that it is behind only when that is certain.
func TestWhichOneIsOlderForCertain(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want Comparison
	}{
		{"0.11.0", "0.13.0", Older},
		{"0.13.0", "0.13.0", Same},
		{"0.12.0", "0.13.0-dev+1a2b3c4", Older},
		{"0.13.0-dev+1a2b3c4", "0.13.0-dev+5d6e7f8", Different},
		{"0.13.0-dev+1a2b3c4.changed", "0.13.0-dev+1a2b3c4", Different},
		{"0.13.0-dev+1a2b3c4", "0.13.0", Older},
		{"0.11.0", "test", Unclear},
		{"", "0.13.0", Unclear},
	} {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("%s against %s: %v, want %v", c.a, c.b, got, c.want)
		}
	}
	if v := Read("0.13.0-dev+1a2b3c4.changed"); v.Kind != OnTheWay || !v.Changed || v.Commit != "1a2b3c4" || v.Words() != "on the way to 0.13.0: commit 1a2b3c4 with changes" {
		t.Errorf("a build with changes: %+v, %q", v, v.Words())
	}
}

// A machine is behind when there is something for it to install: the version to have is the
// server's own when anybody can install that, else the newest one published before it.
func TestTheVersionToHave(t *testing.T) {
	for _, c := range []struct{ name, server, published, want string }{
		{"a published version", "0.13.0", "0.12.0", "0.13.0"},
		{"with a v before it", "v0.13.0", "0.12.0", "0.13.0"},
		{"a try of one", "0.13.0-rc.1", "0.12.0", "0.13.0-rc.1"},
		{"a build on the way to the next one", "0.13.0-dev+1a2b3c4", "0.12.0", "0.12.0"},
		{"the same with changes", "0.13.0-dev+1a2b3c4.changed", "0.12.0", "0.12.0"},
		{"a commit after a version", "0.12.1-0.20261230150405-0123456789ab", "0.12.0", "0.12.0"},
		{"a build without a number", "test", "0.12.0", ""},
		{"no build at all", "", "0.12.0", ""},
		{"on the way, and nothing is known to be out", "0.13.0-dev+1a2b3c4", "", ""},
		{"what is said to be out is no version", "0.13.0-dev+1a2b3c4", "soon", ""},
		{"what is said to be out is not older than the build", "0.12.0-dev+1a2b3c4", "0.12.0", ""},
	} {
		if got := ToHave(c.server, c.published); got != c.want {
			t.Errorf("%s: a server that runs %q, with %q out before it, wants machines to have %q, not %q", c.name, c.server, c.published, c.want, got)
		}
	}
}

// A machine is behind only when a newer version would give its agents something. Every build
// says since which version its agents' side is the same, and that version is enough.
func TestTheOldestVersionThatIsEnough(t *testing.T) {
	for _, c := range []struct{ name, server, published, since, publishedSince, want string }{
		{"a build on the way: what was out before, and since when that one is the same", "0.16.0-dev+1a2b3c4", "0.15.0", "0.16.0", "0.14.0", "0.14.0"},
		{"the same when the build did not change the agents' side either", "0.16.0-dev+1a2b3c4", "0.15.0", "0.14.0", "0.14.0", "0.14.0"},
		{"a published version that changed the agents' side", "0.16.0", "0.15.0", "0.16.0", "0.14.0", "0.16.0"},
		{"a published version that did not", "0.16.0", "0.15.0", "0.14.0", "0.14.0", "0.14.0"},
		{"with a v before them", "v0.16.0", "v0.15.0", "v0.14.0", "v0.14.0", "0.14.0"},
		{"what was out before changed it itself", "0.16.0-dev+1a2b3c4", "0.15.0", "0.16.0", "0.15.0", "0.15.0"},
		{"nothing is known of what was out before", "0.16.0-dev+1a2b3c4", "0.15.0", "0.16.0", "", "0.15.0"},
		{"what is said of it is no version", "0.16.0-dev+1a2b3c4", "0.15.0", "0.16.0", "soon", "0.15.0"},
		{"what is said of it is newer than what is out", "0.16.0-dev+1a2b3c4", "0.15.0", "0.16.0", "0.15.1", "0.15.0"},
		{"a published version whose own is newer than itself", "0.16.0", "0.15.0", "0.17.0", "0.14.0", "0.16.0"},
		{"a published version that says nothing", "0.16.0", "0.15.0", "", "0.14.0", "0.16.0"},
		{"a try of a version goes by its own", "0.16.0-rc.1", "0.15.0", "0.14.0", "0.13.0", "0.14.0"},
		{"a build without a number", "test", "0.15.0", "0.14.0", "0.14.0", ""},
		{"on the way, and nothing is known to be out", "0.16.0-dev+1a2b3c4", "", "0.16.0", "0.14.0", ""},
	} {
		if got := Enough(c.server, c.published, c.since, c.publishedSince); got != c.want {
			t.Errorf("%s: a server that runs %q (agents' side since %q), with %q out before it (since %q), takes %q as enough, not %q",
				c.name, c.server, c.since, c.published, c.publishedSince, c.want, got)
		}
	}
	// What this build says of itself and of what was out before it are versions, in their order.
	for name, v := range map[string]string{"AgentsSince": AgentsSince, "PublishedAgentsSince": PublishedAgentsSince} {
		if Read(v).Kind != Released {
			t.Errorf("%s is %q, which is no version", name, v)
		}
	}
	if order := Compare(PublishedAgentsSince, Published); order != Older && order != Same {
		t.Errorf("the agents' side of %s is said to be the same since %s, which is not older", Published, PublishedAgentsSince)
	}
	if len(PublishedAgentsSide) != 64 {
		t.Errorf("the fingerprint of the agents' side of %s: %q", Published, PublishedAgentsSide)
	}
}

// make bump writes down which version was out before the one that is on its way. It is the
// second one in the list of changes, whose first is the one in VERSION.
func TestWhatWasPublishedBeforeIsWrittenDown(t *testing.T) {
	changes, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	number, err := os.ReadFile("../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, line := range strings.Split(string(changes), "\n") {
		if v, ok := strings.CutPrefix(line, "## "); ok && Read(strings.TrimSpace(v)).Kind == Released {
			listed = append(listed, strings.TrimSpace(v))
		}
	}
	if len(listed) < 2 || listed[0] != strings.TrimSpace(string(number)) {
		t.Fatalf("the list of changes begins with %v, and VERSION says %q", listed[:min(2, len(listed))], strings.TrimSpace(string(number)))
	}
	if Published != listed[1] {
		t.Errorf("Published is %q, and the version before %s in CHANGELOG.md is %s: make bump writes both", Published, listed[0], listed[1])
	}
	if Compare(Published, listed[0]) != Older {
		t.Errorf("%s is not older than %s", Published, listed[0])
	}
}
