package cli

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// style renders text for a human: colour when someone is looking at a terminal, plain
// text when the output is captured by an agent or a pipe. Logs are never styled; they are
// JSON for machines.
type style struct{ on bool }

// newStyle decides whether to colour. AIPM_COLOR=always|never overrides everything,
// NO_COLOR switches colour off, CLICOLOR_FORCE switches it on, otherwise colour is used
// only when out is a terminal.
func newStyle(getenv func(string) string, out io.Writer) style {
	switch getenv("AIPM_COLOR") {
	case "always":
		return style{true}
	case "never":
		return style{false}
	}
	if getenv("NO_COLOR") != "" {
		return style{false}
	}
	if v := getenv("CLICOLOR_FORCE"); v != "" && v != "0" {
		return style{true}
	}
	if f, ok := out.(*os.File); ok {
		if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			return style{getenv("TERM") != "dumb"}
		}
	}
	return style{false}
}

const (
	cBold    = "1"
	cDim     = "2"
	cRed     = "31"
	cGreen   = "32"
	cYellow  = "33"
	cBlue    = "34"
	cMagenta = "35"
	cCyan    = "36"
)

func (s style) paint(text string, codes ...string) string {
	code := strings.Join(codes, ";")
	if !s.on || text == "" || code == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s style) bold(t string) string { return s.paint(t, cBold) }
func (s style) dim(t string) string  { return s.paint(t, cDim) }
func (s style) ok(t string) string   { return s.paint(t, cGreen) }
func (s style) warn(t string) string { return s.paint(t, cYellow) }
func (s style) bad(t string) string  { return s.paint(t, cRed) }
func (s style) ref(t string) string  { return s.paint(t, cCyan) }

// section prints a part heading; every part of the output stands on its own.
func (s style) section(w io.Writer, title string, firstDone *bool) {
	if *firstDone {
		fmt.Fprintln(w)
	}
	*firstDone = true
	fmt.Fprintln(w, s.heading(title))
}

// bar draws a progress bar of the given width.
func (s style) bar(done, total, width int) string {
	filled := 0
	if total > 0 {
		filled = done * width / total
	}
	if filled > width {
		filled = width
	}
	return s.paint(strings.Repeat("█", filled), cGreen) + s.paint(strings.Repeat("░", width-filled), cDim)
}

var statusLook = map[string]struct{ icon, word, colour string }{
	"todo":             {"○", "not started", cDim},
	"in_progress":      {"◐", "working", cBlue},
	"waiting_decision": {"?", "waiting on you", cYellow},
	"blocked":          {"✖", "blocked", cRed},
	"review":           {"◇", "in review", cMagenta},
	"done":             {"✔", "done", cGreen},
	"skipped":          {"–", "skipped", cDim},
}

// badge renders an item status as an icon and a plain word.
func (s style) badge(status string) string {
	look, ok := statusLook[status]
	if !ok {
		return "[" + status + "]"
	}
	return s.paint(look.icon+" ["+look.word+"]", look.colour)
}

var attentionLook = map[gen.Attention]struct{ word, colour string }{
	gen.AttentionNeedsYou: {"needs you", cYellow},
	gen.AttentionWorking:  {"working", cBlue},
	gen.AttentionIdle:     {"idle", cDim},
	gen.AttentionOffline:  {"offline", cDim},
	gen.AttentionDone:     {"done", cGreen},
	gen.AttentionEmpty:    {"no plan yet", cDim},
}

func (s style) attention(a gen.Attention) string {
	look, ok := attentionLook[a]
	if !ok {
		return string(a)
	}
	return s.paint(look.word, look.colour)
}

// ansiRe is a colour, or an end of a link.
var ansiRe = regexp.MustCompile("\x1b\\[[0-9;]*m|\x1b\\]8;;[^\x1b]*\x1b\\\\")

func stripANSI(v string) string { return ansiRe.ReplaceAllString(v, "") }

// ago says how long ago something happened, in words.
func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

var eventColours = map[string]string{"decision": cYellow, "message": cMagenta, "item": cBlue, "plan": cCyan, "project": cGreen, "session": cDim}

// formatEvent renders one domain event as a line for the server console.
func formatEvent(ev gen.Event, s style) string {
	handle := "-"
	if ev.ProjectHandle != nil {
		handle = *ev.ProjectHandle
	}
	family, _, _ := strings.Cut(ev.Type, ".")
	return fmt.Sprintf("%s  %s  %s  %s", s.dim(ev.Ts.Local().Format("15:04:05")), s.ref(fmt.Sprintf("%-6s", handle)),
		s.paint(fmt.Sprintf("%-18s", ev.Type), eventColours[family]), ev.Summary)
}

// look is the style of what this command prints, errLook that of its errors and warnings:
// one of them may go to a file while the other is on the screen.
func (a *app) look() style    { return newStyle(a.Getenv, a.Stdout) }
func (a *app) errLook() style { return newStyle(a.Getenv, a.Stderr) }

// done prints a confirmation line with a check mark.
func (a *app) done(format string, args ...any) {
	fmt.Fprint(a.Stdout, a.look().ok("✔")+" "+fmt.Sprintf(format, args...))
}
