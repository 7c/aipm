package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
)

// Themes are the colour themes that can be chosen, for the whole app and per project.
// The colours themselves live in the web UI; the server only knows the names.
var Themes = []gen.ThemeName{"sunny", "ocean", "forest", "berry", "tangerine", "grape", "slate"}

// DefaultTheme is the global theme until the human picks another.
const DefaultTheme gen.ThemeName = "sunny"

func knownTheme(name string) bool {
	for _, t := range Themes {
		if string(t) == name {
			return true
		}
	}
	return false
}

func (s *Service) setting(ctx context.Context, db q, key, def string) (string, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return def, nil
	}
	return v, err
}

// GetSettings returns the settings shared by every browser.
func (s *Service) GetSettings(ctx context.Context) (gen.Settings, error) {
	theme, err := s.setting(ctx, s.db, "theme", string(DefaultTheme))
	if !knownTheme(theme) {
		theme = string(DefaultTheme)
	}
	return gen.Settings{Theme: gen.ThemeName(theme), Themes: Themes}, err
}

// PatchSettings changes shared settings (human action).
func (s *Service) PatchSettings(ctx context.Context, in gen.SettingsPatch) (gen.Settings, error) {
	err := s.write(ctx, func(t *txn) error {
		if in.Theme == nil {
			return nil
		}
		if !knownTheme(string(*in.Theme)) {
			return errBad("unknown theme %q; choose one of %s", *in.Theme, themeNames())
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('theme', ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, string(*in.Theme)); err != nil {
			return err
		}
		return t.emit(ctx, evt{Type: "settings.updated", Actor: "human",
			Summary: fmt.Sprintf("Global theme is now %s", *in.Theme), Data: map[string]any{"theme": string(*in.Theme)}})
	})
	if err != nil {
		return gen.Settings{}, err
	}
	return s.GetSettings(ctx)
}

func themeNames() string {
	names := make([]string, len(Themes))
	for i, t := range Themes {
		names[i] = string(t)
	}
	return strings.Join(names, ", ")
}

// MaxStacks is how many stack tags a project may carry. The tags name what the project is
// built with, not every kind of file found in it.
const MaxStacks = 3

var stackAliases = map[string]string{
	"golang": "go", "ts": "typescript", "js": "javascript", "py": "python", "nodejs": "node", "node.js": "node",
	"sh": "shell", "bash": "shell", "zsh": "shell", "csharp": "c#", "cpp": "c++", "reactjs": "react", "vuejs": "vue",
	"postgresql": "postgres", "k8s": "kubernetes",
}

var stackRe = regexp.MustCompile(`^[a-z0-9][a-z0-9+#. -]{0,23}$`)

// normalizeStacks tidies stack tags (case, common aliases, duplicates) and enforces that
// only the dominant few are given.
func normalizeStacks(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, raw := range in {
		tag := strings.ToLower(strings.TrimSpace(raw))
		if alias, ok := stackAliases[tag]; ok {
			tag = alias
		}
		if !stackRe.MatchString(tag) {
			return nil, errBad("stack %q is not a short name such as go, typescript or react", raw)
		}
		if !seen[tag] {
			seen[tag] = true
			out = append(out, tag)
		}
	}
	if len(out) > MaxStacks {
		return nil, errBad("tag only the dominant stacks of the project, at most %d (got %d: %s). "+
			"Name what it is mainly built with and leave out incidental scripts and tooling",
			MaxStacks, len(out), strings.Join(out, ", "))
	}
	return out, nil
}

func sameStacks(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := append([]string{}, a...), append([]string{}, b...)
	sort.Strings(x)
	sort.Strings(y)
	return strings.Join(x, "\x00") == strings.Join(y, "\x00")
}
