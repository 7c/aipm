// Package audit writes a JSON-lines audit trail, one file per day, and removes old files.
//
// Everything that happens in AIPM is recorded here: API and MCP requests with their
// bodies, hook calls and replies, domain events and the human's own responses. The files
// exist to debug the system and to learn from mistakes.
package audit

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/7c/aipm/internal/plainfile"
)

// Logger appends audit records to <dir>/audit-YYYYMMDD.jsonl.
type Logger struct {
	dir       string
	retention int
	now       func() time.Time

	mu  sync.Mutex
	day string
	f   *os.File
}

// secretRe matches the secrets AIPM itself makes: agent tokens and the secrets of requests to
// be let in. They are kept out of the log where they are handled; this catches one that turns
// up elsewhere, such as the output of a command in a hook payload.
var secretRe = regexp.MustCompile(`aipm_(?:ask_)?[0-9a-f]{32,}`)

// securityTokenRe matches a token for the Security list, wherever it turns up: in a record of a
// request it is taken out before, and this catches one in a line of the activity, such as the
// name of a project that somebody made from a path with a token in it. Also with its underscore
// written as it is in an address (%5F).
var securityTokenRe = regexp.MustCompile(`aipmsec(?:_|%5[Ff])[0-9A-Za-z_-]{6,}`)

var fileRe = regexp.MustCompile(`^audit-(\d{8})\.jsonl$`)

// New creates the directory if needed and removes files older than retentionDays.
func New(dir string, retentionDays int, now func() time.Time) (*Logger, error) {
	if now == nil {
		now = time.Now
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	l := &Logger{dir: dir, retention: retentionDays, now: now}
	return l, l.Prune()
}

// Dir returns the directory the files are written to.
func (l *Logger) Dir() string { return l.dir }

// Write appends one record. Failures are swallowed: auditing must never break a request.
func (l *Logger) Write(kind string, fields map[string]any) {
	if l == nil {
		return
	}
	now := l.now()
	rec := make(map[string]any, len(fields)+2)
	for k, v := range fields {
		rec[k] = v
	}
	rec["ts"] = now.Format(time.RFC3339Nano)
	rec["kind"] = kind
	line, err := json.Marshal(rec)
	if err != nil {
		line, _ = json.Marshal(map[string]any{"ts": rec["ts"], "kind": kind, "error": "unencodable audit record: " + err.Error()})
	}
	line = securityTokenRe.ReplaceAll(secretRe.ReplaceAll(line, []byte("(secret)")), []byte("aipmsec_(not logged)"))
	line = append(line, '\n')

	l.mu.Lock()
	defer l.mu.Unlock()
	day := now.Format("20060102")
	if day != l.day || l.f == nil {
		if l.f != nil {
			l.f.Close()
		}
		f, err := open(filepath.Join(l.dir, "audit-"+day+".jsonl"))
		if err != nil {
			l.f = nil
			return
		}
		l.f, l.day = f, day
		l.pruneLocked(now) // every new day (and the first write) enforces retention
	}
	_, _ = l.f.Write(line)
}

// open opens the file of a day. What else stands under its name is removed: a named pipe there would
// hold up everybody who has something to write down.
func open(path string) (*os.File, error) {
	const flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	f, err := plainfile.Open(path, flags, 0o600)
	if errors.Is(err, plainfile.ErrOther) && os.Remove(path) == nil {
		return plainfile.Open(path, flags, 0o600)
	}
	return f, err
}

// Prune deletes audit files older than the retention period.
func (l *Logger) Prune() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pruneLocked(l.now())
}

func (l *Logger) pruneLocked(now time.Time) error {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return err
	}
	y, m, d := now.Date()
	cutoff := time.Date(y, m, d, 0, 0, 0, 0, now.Location()).AddDate(0, 0, -l.retention)
	for _, e := range entries {
		g := fileRe.FindStringSubmatch(e.Name())
		if g == nil {
			continue
		}
		day, err := time.ParseInLocation("20060102", g[1], now.Location())
		if err != nil || !day.Before(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(l.dir, e.Name()))
	}
	return nil
}

// Close closes the current file.
func (l *Logger) Close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
}

// Clip bounds a body to max bytes and says how much was cut.
func Clip(b []byte, max int) string {
	if len(b) <= max {
		return string(b)
	}
	return string(b[:max]) + fmt.Sprintf("…(+%d bytes)", len(b)-max)
}

// Body turns a request or response body into something worth storing: structured JSON
// when it is JSON and small enough, otherwise clipped text.
func Body(b []byte, max int) any {
	if len(b) == 0 {
		return nil
	}
	if len(b) <= max {
		var v any
		if json.Unmarshal(b, &v) == nil {
			return v
		}
	}
	return Clip(b, max)
}
