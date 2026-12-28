package audit

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"
)

func readLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("line is not JSON: %q", sc.Text())
		}
		out = append(out, m)
	}
	return out
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func TestWritesJSONLinesIntoADatedFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	now := time.Date(2026, 11, 19, 23, 59, 0, 0, time.Local)
	l, err := New(dir, 7, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.Write("http", map[string]any{"method": "POST", "path": "/api/v1/decisions/x/answer", "actor": "human",
		"request": map[string]any{"text": "yes, ship it"}})
	l.Write("event", map[string]any{"type": "decision.answered"})

	lines := readLines(t, filepath.Join(dir, "audit-20261119.jsonl"))
	if len(lines) != 2 || lines[0]["kind"] != "http" || lines[0]["actor"] != "human" || lines[1]["kind"] != "event" {
		t.Fatalf("unexpected lines: %+v", lines)
	}
	if lines[0]["request"].(map[string]any)["text"] != "yes, ship it" {
		t.Fatalf("the human's response must be in the audit log: %+v", lines[0])
	}
	if _, err := time.Parse(time.RFC3339Nano, lines[0]["ts"].(string)); err != nil {
		t.Fatalf("ts is not a timestamp: %v", lines[0]["ts"])
	}

	// A new day starts a new file.
	now = now.Add(2 * time.Minute)
	l.Write("event", map[string]any{"type": "item.status"})
	if got := names(t, dir); len(got) != 2 || got[1] != "audit-20261120.jsonl" {
		t.Fatalf("expected a file per day, got %v", got)
	}
	if n := len(readLines(t, filepath.Join(dir, "audit-20261120.jsonl"))); n != 1 {
		t.Fatalf("new day file has %d lines", n)
	}
}

func TestRetentionRemovesFilesOlderThanSevenDays(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"audit-20261101.jsonl", "audit-20261111.jsonl", "audit-20261112.jsonl", "audit-20261118.jsonl",
		"notes.txt", "audit-garbage.jsonl"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 11, 19, 10, 0, 0, 0, time.Local)
	l, err := New(dir, 7, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := names(t, dir)
	want := []string{"audit-20261112.jsonl", "audit-20261118.jsonl", "audit-garbage.jsonl", "notes.txt"}
	if len(got) != len(want) {
		t.Fatalf("after prune: %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("after prune: %v, want %v", got, want)
		}
	}

	// Rolling over to a new day prunes again.
	now = time.Date(2026, 11, 20, 0, 1, 0, 0, time.Local)
	l.Write("event", nil)
	for _, n := range names(t, dir) {
		if n == "audit-20261112.jsonl" {
			t.Fatalf("file older than 7 days should be removed on rollover: %v", names(t, dir))
		}
	}
}

func TestConcurrentWritesStayWholeLines(t *testing.T) {
	dir := t.TempDir()
	l, err := New(dir, 7, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			l.Write("http", map[string]any{"n": i, "body": string(make([]byte, 2000))})
		}(i)
	}
	wg.Wait()
	l.Close()
	files := names(t, dir)
	if len(files) != 1 {
		t.Fatalf("files: %v", files)
	}
	if n := len(readLines(t, filepath.Join(dir, files[0]))); n != 50 {
		t.Fatalf("expected 50 whole lines, got %d", n)
	}
}

func TestClipKeepsLargeBodiesBounded(t *testing.T) {
	if got := Clip(make([]byte, 100), 10); len(got) > 40 {
		t.Fatalf("clip did not bound the value: %d", len(got))
	}
	if got := Body([]byte(`{"a":1}`), 100); got.(map[string]any)["a"] != float64(1) {
		t.Fatalf("JSON bodies should be stored structured: %#v", got)
	}
	if got := Body([]byte(`plain`), 100); got != "plain" {
		t.Fatalf("non-JSON bodies are stored as text: %#v", got)
	}
	if got := Body(nil, 100); got != nil {
		t.Fatalf("empty body should be nil: %#v", got)
	}
}

// Whoever can write into the folder must not hold up what is written down there.
func TestWhatElseStandsUnderTheNameOfTheLog(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.Local)
	l, err := New(dir, 7, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	elsewhere := filepath.Join(t.TempDir(), "notes")
	if err := os.WriteFile(elsewhere, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, put := range []func(path string) error{
		func(path string) error { return pipe(path) },
		func(path string) error { return os.Symlink(elsewhere, path) },
		func(path string) error { return os.Mkdir(path, 0o700) },
	} {
		now = now.AddDate(0, 0, 1)
		path := filepath.Join(dir, "audit-"+now.Format("20060102")+".jsonl")
		if err := put(path); err != nil {
			t.Skip(err) // not every system has all of them
		}
		done := make(chan bool)
		go func() { l.Write("event", map[string]any{"type": "x"}); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("it waits")
		}
		if n := len(readLines(t, path)); n != 1 {
			t.Errorf("%d lines", n)
		}
	}
	if raw, _ := os.ReadFile(elsewhere); string(raw) != "mine" {
		t.Errorf("it wrote elsewhere: %q", raw)
	}
}
