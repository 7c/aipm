// Package ver reads the versions of AIPM and says which of two is the newer one. The command uses
// it to say how it stands to the server and to what it installed into an agent, and the server
// to tell a session whose command is behind.
package ver

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Kind is what kind of build a version names.
type Kind int

const (
	Unnumbered Kind = iota // built by hand, or a word that is no version
	Released               // 0.2.0
	Tried                  // 0.2.0-rc.1
	OnTheWay               // 0.2.0-dev+1a2b3c4, what make builds between two versions
	Between                // 0.1.1-0.20260102030405-0123456789ab, what `go install …@main` builds
)

// Version is a version taken apart.
type Version struct {
	Raw    string
	Kind   Kind
	Number [3]int
	Try    string // rc.1
	Commit string
	At     string // when the commit was made, as 20060102150405
	// Changed says that files differed from the commit.
	Changed bool
}

var (
	versionForm = regexp.MustCompile(`^v?(\d{1,9})\.(\d{1,9})\.(\d{1,9})(?:-([0-9A-Za-z.-]+))?(?:\+([0-9A-Za-z.-]+))?$`)
	betweenForm = regexp.MustCompile(`^((?:(.+)\.)?0\.)?(\d{14})-([0-9a-f]{12})$`)
)

func Read(raw string) Version {
	v := Version{Raw: raw}
	m := versionForm.FindStringSubmatch(raw)
	if m == nil {
		return v
	}
	for i := range v.Number {
		v.Number[i], _ = strconv.Atoi(m[i+1])
	}
	before, after := m[4], m[5]
	v.Changed = after == "dirty" || strings.HasSuffix(after, ".changed")
	if b := betweenForm.FindStringSubmatch(before); b != nil {
		v.Kind, v.Try, v.At, v.Commit = Between, b[2], b[3], b[4]
		return v
	}
	switch before {
	case "":
		v.Kind = Released
	case "dev":
		v.Kind, v.Commit = OnTheWay, strings.TrimSuffix(after, ".changed")
	default:
		v.Kind, v.Try = Tried, before
	}
	return v
}

func (v Version) Num() string { return fmt.Sprintf("%d.%d.%d", v.Number[0], v.Number[1], v.Number[2]) }

// Base is the version a commit between two versions comes after; ok is false when there was none.
func (v Version) Base() (number [3]int, ok bool) {
	number = v.Number
	if v.Try != "" || number[2] == 0 {
		return number, false
	}
	number[2]--
	return number, true
}

// Words says what the number does not say by itself; nothing for a plain version.
func (v Version) Words() string {
	out, commit := "", ""
	if v.Commit != "" {
		commit = ": commit " + v.Commit[:min(7, len(v.Commit))]
	}
	switch v.Kind {
	case Unnumbered:
		return "built by hand, without a number"
	case Tried:
		out = "a try of " + v.Num()
	case OnTheWay:
		out = "on the way to " + v.Num() + commit
	case Between:
		out = "before the first version"
		if base, ok := v.Base(); ok {
			out = "after " + Version{Number: base}.Num()
		} else if v.Try != "" {
			out = "after " + v.Num() + "-" + v.Try
		}
		if at, err := time.Parse("20060102150405", v.At); err == nil {
			commit += " of " + at.Format("2006-01-02")
		}
		out += commit
	}
	if v.Changed {
		out = strings.TrimSpace(out + " with changes")
	}
	return out
}

// ---- which one is newer ----

// Comparison is how one version stands to another.
type Comparison int

const (
	Unclear   Comparison = iota // one of them has no number
	Different                   // not the same, and nobody can say which is newer
	Same
	Older
	Newer
)

func (c Comparison) String() string {
	return [...]string{"unclear", "different", "same", "older", "newer"}[c]
}

// ToThis puts the comparison with this command in words.
func (c Comparison) ToThis() string {
	switch c {
	case Same:
		return "the same as this command"
	case Older:
		return "older than this command"
	case Newer:
		return "newer than this command"
	case Different:
		return "another build than this command"
	}
	return "without a number to compare"
}

// Compare says how a stands to b. Older and newer are only said when they are certain:
// who is told to update and is not better off after it goes round in circles.
func Compare(a, b string) Comparison {
	x, y := Read(a), Read(b)
	if x.Kind == Unnumbered || y.Kind == Unnumbered {
		return Unclear
	}
	sameCommit := len(x.Commit) >= 7 && len(y.Commit) >= 7 && x.Commit[:7] == y.Commit[:7]
	if x.Raw == y.Raw || sameCommit && !x.Changed && !y.Changed {
		return Same
	}
	order := 0
	switch {
	case x.Kind == OnTheWay && y.Kind == OnTheWay:
		order = compareNumbers(x.Number, y.Number)
	case x.Kind == OnTheWay:
		order = orderOnTheWay(x, y)
	case y.Kind == OnTheWay:
		order = -orderOnTheWay(y, x)
	default:
		order = compareNumbers(x.Number, y.Number)
		if order == 0 {
			order = compareSameNumber(x, y)
		}
	}
	switch {
	case order < 0:
		return Older
	case order > 0:
		return Newer
	}
	return Different
}

// ToHave is the version that a machine should have, as a server of this version knows it: the
// server's own when that is one anybody can install, else the newest one published before it. A
// server on the way to its next version must not call a machine behind that has all there is to
// install. Empty when the server cannot say.
func ToHave(server, published string) string {
	v := Read(server)
	switch {
	case v.Kind == Unnumbered:
		return ""
	case (v.Kind == Released || v.Kind == Tried) && !v.Changed:
		return strings.TrimPrefix(v.Raw, "v")
	}
	if Read(published).Kind != Released || Compare(published, server) != Older {
		return ""
	}
	return strings.TrimPrefix(published, "v")
}

func compareNumbers(a, b [3]int) int {
	for i := range a {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	return 0
}

// orderOnTheWay places a build on the way to a version, which came after every version before
// that one, beside any other kind. 0 is for when that is not enough to know.
func orderOnTheWay(dev, other Version) int {
	order := compareNumbers(dev.Number, other.Number)
	if other.Kind == Released && order == 0 {
		return -1
	}
	if base, ok := other.Base(); other.Kind == Between && ok {
		// The commit came after base; whether before or after this build only base can tell.
		if compareNumbers(base, dev.Number) >= 0 {
			return -1
		}
		return 0
	}
	if other.Kind == Between && order > 0 {
		return 0
	}
	return order
}

// compareSameNumber orders what leads to one number: commits, then tries, then the version.
func compareSameNumber(a, b Version) int {
	rank := func(v Version) int {
		switch {
		case v.Kind == Released:
			return 2
		case v.Try != "":
			return 1
		}
		return 0
	}
	if rank(a) != rank(b) {
		return rank(a) - rank(b)
	}
	if a.Kind == Between && b.Kind == Between && a.Try == b.Try {
		return strings.Compare(a.At, b.At)
	}
	return 0
}
