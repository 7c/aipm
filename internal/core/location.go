package core

import (
	"path"
	"regexp"
	"strings"
)

// Location identifies where a project lives: which machine and which directory.
type Location struct {
	User string
	Host string
	Path string
}

// String renders the canonical form `user@host:/abs/path`.
func (l Location) String() string {
	if l.User == "" {
		return l.Host + ":" + l.Path
	}
	return l.User + "@" + l.Host + ":" + l.Path
}

// ParseLocation accepts
//
//	user@host:/abs/path   canonical
//	user@host@/abs/path   as typed by humans
//	user@/abs/path        local directory
//	host:/abs/path
//	/abs/path             local directory
//
// The path may be one of Windows, C:\abs\path or C:/abs/path, after a host or alone.
// Missing user and host fall back to the given defaults.
func ParseLocation(raw, defUser, defHost string) (Location, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Location{}, errBad("location is empty")
	}
	loc := Location{User: defUser, Host: defHost}
	idx := strings.Index(raw, "/")
	if drive := driveAt(raw); drive >= 0 && (idx < 0 || drive < idx) {
		idx = drive
	}
	if idx < 0 {
		return Location{}, errBad("location %q has no absolute path", raw)
	}
	prefix := raw[:idx]
	loc.Path = raw[idx:]
	if prefix != "" && !strings.HasSuffix(prefix, "@") && !strings.HasSuffix(prefix, ":") {
		return Location{}, errBad("location %q must contain an absolute path", raw)
	}
	prefix = strings.TrimRight(prefix, ":@")
	if prefix != "" {
		// prefix is user, host, user@host
		parts := strings.FieldsFunc(prefix, func(r rune) bool { return r == '@' })
		switch len(parts) {
		case 1:
			// "root@/opt/x" means a user on this machine; "host:/opt/x" means a host.
			if strings.Contains(raw[:idx], ":") && !strings.Contains(raw[:idx], "@") {
				loc.Host = parts[0]
			} else {
				loc.User = parts[0]
			}
		case 2:
			loc.User, loc.Host = parts[0], parts[1]
		default:
			return Location{}, errBad("location %q is not understood", raw)
		}
	}
	return normalizeLocation(loc)
}

func normalizeLocation(loc Location) (Location, error) {
	loc.User = strings.TrimSpace(loc.User)
	loc.Host = shortHost(strings.ToLower(loc.Host))
	loc.Path = oneForm(loc.Path)
	if !strings.HasPrefix(loc.Path, "/") && !onDrive.MatchString(loc.Path) {
		return Location{}, errBad("path %q must be absolute", loc.Path)
	}
	loc.Path = cleanPath(loc.Path)
	return loc, nil
}

// onDrive is an absolute path of Windows: a drive, and from its root on.
var onDrive = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

// driveAt is where a path of Windows begins in a location: at its start, after "host:", or, with
// backslashes, after "user@". "dev@h:/srv" is a machine called h. -1 when there is none.
func driveAt(raw string) int {
	for i := range raw {
		if !onDrive.MatchString(raw[i:]) {
			continue
		}
		if i == 0 || raw[i-1] == ':' || raw[i-1] == '@' && raw[i+2] == '\\' {
			return i
		}
	}
	return -1
}

// oneForm writes a path of Windows the way AIPM keeps it, C:/Users/ann/shop, and leaves every
// other one alone: agents say c:\Users\ann\shop too, and it is the same folder.
func oneForm(p string) string {
	if !onDrive.MatchString(p) {
		return p
	}
	return cleanPath(strings.ToUpper(p[:1]) + strings.ReplaceAll(p[1:], `\`, "/"))
}

func cleanPath(p string) string {
	if p = path.Clean(p); len(p) == 2 && p[1] == ':' {
		p += "/"
	}
	return p
}

// within reports whether dir is base or lies below it.
func within(base, dir string) bool {
	if base == dir {
		return true
	}
	return strings.HasPrefix(dir, strings.TrimSuffix(base, "/")+"/")
}
