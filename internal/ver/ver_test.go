package ver

import "testing"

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
