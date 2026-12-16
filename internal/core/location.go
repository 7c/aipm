package core

import (
	"path"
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
// Missing user and host fall back to the given defaults.
func ParseLocation(raw, defUser, defHost string) (Location, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Location{}, errBad("location is empty")
	}
	loc := Location{User: defUser, Host: defHost}
	idx := strings.Index(raw, "/")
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
	if !strings.HasPrefix(loc.Path, "/") {
		return Location{}, errBad("path %q must be absolute", loc.Path)
	}
	loc.Path = path.Clean(loc.Path)
	return loc, nil
}

// within reports whether dir is base or lies below it.
func within(base, dir string) bool {
	if base == dir {
		return true
	}
	if base == "/" {
		return strings.HasPrefix(dir, "/")
	}
	return strings.HasPrefix(dir, base+"/")
}
