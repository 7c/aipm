package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ConfName is the file at a project's root that says which AIPM project the directory is.
const ConfName = "AIPM.conf"

// Conf is what AIPM.conf holds. Only Project (the id) is read to find the project; Handle and
// Name are there for people reading the file. Dir is where the file was found.
type Conf struct {
	Project, Handle, Name string
	Dir                   string
}

var confID = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// ParseConf reads `key = value` lines; `#` starts a comment and unknown keys are ignored.
func ParseConf(r io.Reader) (Conf, error) {
	var c Conf
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return Conf{}, fmt.Errorf("line %d is not `key = value`: %q", n, line)
		}
		value = strings.TrimSpace(value)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "project":
			c.Project = value
		case "handle":
			c.Handle = value
		case "name":
			c.Name = value
		}
	}
	if err := sc.Err(); err != nil {
		return Conf{}, err
	}
	if c.Project == "" {
		return Conf{}, errors.New("it has no `project = <id>` line")
	}
	if !confID.MatchString(c.Project) {
		return Conf{}, fmt.Errorf("the project id %q is not an id", c.Project)
	}
	return c, nil
}

// FindConf returns the nearest AIPM.conf in dir or a directory above it, like git finds .git;
// nil when there is none. A file that cannot be read is an error naming where it is.
func FindConf(dir string) (*Conf, error) {
	dir = filepath.Clean(dir)
	for cur := dir; ; cur = filepath.Dir(cur) {
		file := filepath.Join(cur, ConfName)
		f, err := os.Open(file)
		if err == nil {
			c, perr := ParseConf(f)
			f.Close()
			if perr != nil {
				return nil, fmt.Errorf("%s: %w", file, perr)
			}
			c.Dir = cur
			return &c, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		if cur == filepath.Dir(cur) {
			return nil, nil
		}
	}
}

// ProjectRoot is the directory of the nearest AIPM.conf, else the repository root, else dir.
func ProjectRoot(dir string) string {
	if c, err := FindConf(dir); err == nil && c != nil {
		return c.Dir
	}
	return FindRoot(dir)
}

// WriteConf writes AIPM.conf into dir, replacing the file in one step.
func WriteConf(dir string, c Conf) error {
	text := fmt.Sprintf(`# AIPM: this directory is the project %s (%s).
# Commit this file. It holds no secrets: it tells AIPM which project this is, so the project
# is still found after the folder is moved or renamed, or used under another user name.
# To make a copy of this directory a project of its own, run: aipm project --new

project = %s
handle = %s
name = %s
`, c.Name, c.Handle, c.Project, c.Handle, c.Name)
	tmp, err := os.CreateTemp(dir, ".AIPM.conf-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, ConfName))
}
