package cli

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Where the command keeps what it keeps, whose home it reads and which system it runs on. Every
// command asks these, on every machine: they stand apart from the start of the server, which
// only the board's own machine runs.

// AuditRetentionDays is how long audit files are kept.
const AuditRetentionDays = 7

// home is the folder with the command's data: what --data says, what AIPM_HOME says, or .aipm in
// the home folder of whoever runs it.
func (a *app) home(flags map[string][]string) string {
	if v := first(flags, "data"); v != "" {
		return v
	}
	if v := a.Getenv("AIPM_HOME"); v != "" {
		return v
	}
	dir := a.userHome()
	if dir == "" {
		dir = a.Cwd
	}
	return filepath.Join(dir, ".aipm")
}

// userHome is the home folder of whoever runs the command, empty when there is none.
func (a *app) userHome() string {
	for _, name := range []string{"HOME", "USERPROFILE"} {
		if dir := a.Getenv(name); dir != "" {
			return dir
		}
	}
	dir, _ := os.UserHomeDir()
	return dir
}

// adminToken reads the admin token, creating it on first use.
func adminToken(dataDir string) (string, error) {
	path := filepath.Join(dataDir, "token")
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) >= 16 {
		return strings.TrimSpace(string(b)), nil
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", err
	}
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw[:])
	return token, os.WriteFile(path, []byte(token+"\n"), 0o600)
}

// goos is the system this runs on, as Go names it.
func (a *app) goos() string {
	if a.GOOS != "" {
		return a.GOOS
	}
	return runtime.GOOS
}
