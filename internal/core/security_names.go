package core

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

// What a finding is about has a name in one standard form (the human, 2026-12-31: "ask them to
// standartise package names so grouping by package name shall appear properly"). Agents write a
// name as it comes to them: lodash, Lodash, npm:lodash, lodash@4.17.21, the lodash package. So a
// package says its registry and its name there, an image its repository without the tag, and
// nothing else stands in a name.
//
// What is certain the server puts right itself: the registry in front of the name, a package
// URL, a version behind the name. What only the agent can know it refuses with what to write: a
// package without its registry, a name in words. An agent on an older version has no field for
// the registry and writes it in front of the name.

const (
	securityAdvisories = 8   // addresses of advisories with one report
	securityLinks      = 4   // public addresses of the thing itself
	securityAddress    = 300 // characters of one address
)

// ecosystems are the registries by the names they go by. What is not here is taken as it is
// said, when it is said as the registry: there are more registries than a list has.
var ecosystems = map[string]string{
	"npm": "npm", "node": "npm", "nodejs": "npm", "yarn": "npm", "pnpm": "npm",
	"pypi": "pypi", "pip": "pypi", "python": "pypi",
	"go": "go", "golang": "go", "gomod": "go",
	"cargo": "cargo", "crates": "cargo", "crates.io": "cargo", "crate": "cargo", "rust": "cargo",
	"maven": "maven", "gradle": "maven", "java": "maven",
	"gem": "gem", "gems": "gem", "rubygems": "gem", "ruby": "gem",
	"nuget": "nuget", "dotnet": "nuget",
	"composer": "composer", "packagist": "composer", "php": "composer",
	"deb": "deb", "apt": "deb", "dpkg": "deb", "debian": "deb", "ubuntu": "deb",
	"rpm": "rpm", "yum": "rpm", "dnf": "rpm",
	"apk": "apk", "alpine": "apk",
	"brew": "brew", "homebrew": "brew",
	"hex": "hex", "pub": "pub", "swift": "swift", "cocoapods": "cocoapods", "conda": "conda", "cran": "cran", "hackage": "hackage", "conan": "conan",
	"github": "github", "gitlab": "gitlab", "bitbucket": "bitbucket", "huggingface": "huggingface",
	"generic": "generic", "none": "generic",
}

// ecosystemsSaid is what agents are told of them.
const ecosystemsSaid = "npm, pypi, go, cargo, maven, gem, nuget, composer, deb, rpm, apk, brew, github and the like, or generic for one that has no registry"

var (
	ecosystemWord = regexp.MustCompile(`^[a-z][a-z0-9.+-]{0,29}$`)
	// versionBehind is what stands behind a name after an @: a version (lodash@4.17.21,
	// mux@v1.8.0), a range of them (pkg@^1.2.3, rails@~>7.0) or a tag (lodash@latest). No name of
	// a package has an @ but in front of its scope.
	versionBehind = regexp.MustCompile(`^[^\s/@]+$`)
	// versionCompared is a name with a version as a list of requirements writes it: requests==2.31.0.
	versionCompared = regexp.MustCompile(`^([^\s=<>!~]+)\s*(===?|>=|<=|~=|!=|>|<)\s*(\S+)$`)
	// versionOfMaven is the last part of group:artifact:version.
	versionOfMaven = regexp.MustCompile(`^v?[0-9]`)
	// versionAtEnd is a version that slipped into the name of something that is no package.
	versionAtEnd = regexp.MustCompile(`\s+v?[0-9]+(\.[0-9a-z]+)+\S*$`)
	sameInPyPI   = regexp.MustCompile(`[-_.]+`)
)

// ecosystemOf gives the registry that a word names, or "" when it names none that is known.
func ecosystemOf(word string) string { return ecosystems[strings.ToLower(strings.TrimSpace(word))] }

// packageURL reads a package URL (pkg:npm/lodash@4.17.21): its registry, its name and its version.
func packageURL(name string) (ecosystem, pkg, version string, ok bool) {
	if len(name) < 4 || !strings.EqualFold(name[:4], "pkg:") {
		return "", "", "", false
	}
	rest := name[4:]
	// What narrows it down further, and a path inside the package, are no part of its name.
	rest, _, _ = strings.Cut(rest, "#")
	rest, _, _ = strings.Cut(rest, "?")
	kind, rest, _ := strings.Cut(rest, "/")
	if at := strings.LastIndex(rest, "@"); at > 0 {
		rest, version = rest[:at], rest[at+1:]
	}
	if unescaped, err := url.PathUnescape(rest); err == nil {
		rest = unescaped
	}
	if v, err := url.PathUnescape(version); err == nil {
		version = v
	}
	ecosystem = ecosystemOf(kind)
	if ecosystem == "" {
		ecosystem = strings.ToLower(kind)
	}
	rest = strings.Trim(rest, "/")
	switch ecosystem {
	case "maven":
		// Maven names a package by its group and its artifact, with a colon between them.
		if i := strings.LastIndex(rest, "/"); i > 0 {
			rest = rest[:i] + ":" + rest[i+1:]
		}
	case "deb", "rpm", "apk":
		// What stands before the name of a system's package is the system, not a part of the name.
		if i := strings.LastIndex(rest, "/"); i >= 0 {
			rest = rest[i+1:]
		}
	}
	return ecosystem, rest, version, true
}

// withoutVersion takes the version off the name of a package, in the ways it is commonly written
// with one: behind an @, as a requirement (==), or as the third part of what Maven calls it.
func withoutVersion(ecosystem, name string) (bare, version string) {
	if at := strings.LastIndex(name, "@"); at > 0 && versionBehind.MatchString(name[at+1:]) {
		return name[:at], name[at+1:]
	}
	if m := versionCompared.FindStringSubmatch(name); m != nil {
		if strings.HasPrefix(m[2], "==") {
			return m[1], m[3]
		}
		return m[1], m[2] + m[3]
	}
	if ecosystem == "maven" && strings.Count(name, ":") >= 2 {
		if last := strings.LastIndex(name, ":"); versionOfMaven.MatchString(name[last+1:]) {
			return name[:last], name[last+1:]
		}
	}
	return name, ""
}

// standardName puts what a report is about into its standard form, and says what it cannot put
// right, one sentence each. The report is tidied before: every part of it is one line.
func standardName(in gen.SecurityReport) (gen.SecurityReport, []string) {
	var problems []string
	said := strings.TrimSpace(deref(in.Ecosystem, ""))
	in.Ecosystem = nil
	switch in.Kind {
	case gen.SecurityPackage:
		ecosystem := ""
		if said != "" {
			if ecosystem = ecosystemOf(said); ecosystem == "" {
				if ecosystem = strings.ToLower(said); !ecosystemWord.MatchString(ecosystem) {
					return in, []string{fmt.Sprintf("%q is no registry: %s", clip(said, 40), ecosystemsSaid)}
				}
			}
		}
		name, version := in.Name, ""
		if eco, pkg, ver, ok := packageURL(name); ok {
			if ecosystem != "" && eco != ecosystem {
				return in, []string{fmt.Sprintf("the package says two registries, %s and %s: one of them", ecosystem, eco)}
			}
			ecosystem, name, version = eco, pkg, ver
		}
		// The registry in front of the name, as often as it stands there: a name is read again with
		// every change of a finding, and must be the same then. A colon inside a name, as Maven has
		// it, is none: its first part is no registry.
		for {
			front, rest, ok := strings.Cut(name, ":")
			eco := ecosystemOf(front)
			if !ok || eco == "" || strings.Contains(front, "/") {
				break
			}
			if ecosystem != "" && eco != ecosystem {
				return in, []string{fmt.Sprintf("the package says two registries, %s and %s: one of them", ecosystem, eco)}
			}
			ecosystem, name = eco, strings.TrimSpace(rest)
		}
		// A version with the name, the same way. An @ in front is part of a name, as in @angular/core.
		for {
			bare, behind := withoutVersion(ecosystem, name)
			if behind == "" {
				break
			}
			if name = strings.TrimSpace(bare); version == "" {
				version = behind
			}
		}
		name = strings.TrimSpace(name)
		switch {
		case name == "":
			// Said by the check of the format, which names what is missing.
		case strings.Contains(name, "://"):
			problems = append(problems, fmt.Sprintf("the name of the package is an address (%s): name it as its registry names it; its address goes into links", clip(name, 60)))
		case strings.ContainsAny(name, " \t"):
			problems = append(problems, fmt.Sprintf("the name of the package has words in it (%s): name it as its registry names it, without other words, such as lodash or github.com/gorilla/mux", clip(name, 60)))
		case ecosystem == "":
			problems = append(problems, fmt.Sprintf("the package %s does not say which registry it is from: give ecosystem, or write the registry in front of the name, such as npm:lodash, pypi:requests, "+
				"go:github.com/gorilla/mux, or generic:%s for one that has no registry. Registries: %s", clip(name, 60), clip(name, 60), ecosystemsSaid))
		}
		in.Name = name
		if ecosystem != "" {
			in.Ecosystem = &ecosystem
		}
		if in.Version == "" {
			in.Version = version
		}
	case gen.SecurityImage:
		name, version := in.Name, ""
		if at := strings.Index(name, "@"); at > 0 {
			name, version = name[:at], name[at+1:]
		}
		// A tag stands behind the last part of the name. A colon further up is the port of a registry.
		for colon := strings.LastIndex(name, ":"); colon > strings.LastIndex(name, "/") && colon > 0; colon = strings.LastIndex(name, ":") {
			if version == "" {
				version = name[colon+1:]
			}
			name = name[:colon]
		}
		if name = strings.TrimSpace(name); strings.ContainsAny(name, " \t") {
			problems = append(problems, fmt.Sprintf("the name of the image has words in it (%s): name it as its repository, without the tag and without other words, such as nginx or ghcr.io/owner/app", clip(name, 60)))
		}
		in.Name = name
		if in.Version == "" {
			in.Version = version
		}
	}
	return in, problems
}

// nameKey is what findings about the same thing have in common: to group them by. For a package
// its registry and its name, with what the registry counts as the same written one way; for an
// image its repository as Docker would pull it; for anything else its name alone, whatever the
// capitals. What was reported before names had a form is folded as far as can be told.
func nameKey(kind, ecosystem, name string) string {
	name = strings.Join(strings.Fields(name), " ")
	switch gen.SecurityKind(kind) {
	case gen.SecurityPackage:
		if eco, pkg, _, ok := packageURL(name); ok {
			ecosystem, name = eco, pkg
		} else if front, rest, ok := strings.Cut(name, ":"); ok && ecosystem == "" && ecosystemOf(front) != "" && !strings.Contains(front, "/") {
			ecosystem, name = ecosystemOf(front), strings.TrimSpace(rest)
		}
		name, _ = withoutVersion(ecosystem, name)
		name = strings.ToLower(name)
		switch ecosystem {
		case "pypi":
			name = sameInPyPI.ReplaceAllString(name, "-")
		case "cargo":
			name = strings.ReplaceAll(name, "_", "-")
		case "":
			return name
		}
		return ecosystem + ":" + name
	case gen.SecurityImage:
		name = strings.ToLower(name)
		if at := strings.Index(name, "@"); at > 0 {
			name = name[:at]
		}
		if colon := strings.LastIndex(name, ":"); colon > strings.LastIndex(name, "/") && colon > 0 {
			name = name[:colon]
		}
		for _, hub := range []string{"registry-1.docker.io/", "index.docker.io/", "docker.io/"} {
			name = strings.TrimPrefix(name, hub)
		}
		return "image:" + strings.TrimPrefix(name, "library/")
	}
	return strings.ToLower(versionAtEnd.ReplaceAllString(name, ""))
}

// What keeps a text from being a public address of the web.
const (
	faultLong   = "long"   // it is longer than an address may be
	faultNone   = "none"   // it is no address at all
	faultScheme = "scheme" // it is not of the web
	faultHost   = "host"   // it names no host
	faultLogin  = "login"  // it has a login in it
)

// addressFault says what keeps a text from being a public address of the web, "" when nothing
// does. For one with a login it also gives the address without it, to be shown: what stands
// before the @ may be a password.
func addressFault(address string) (fault, withoutLogin string) {
	parsed, err := url.Parse(address)
	switch {
	case utf8.RuneCountInString(address) > securityAddress:
		return faultLong, ""
	case err != nil || strings.ContainsAny(address, " \t") || !strings.Contains(address, "://"):
		return faultNone, ""
	case parsed.Scheme != "http" && parsed.Scheme != "https":
		return faultScheme, ""
	case parsed.Host == "":
		return faultHost, ""
	case parsed.User != nil:
		return faultLogin, clip(parsed.Scheme+"://…@"+parsed.Host, 80)
	}
	return "", ""
}

// addresses puts a list of addresses in order: each one once, without spaces around it. what is
// "an advisory" or "a link", for what is said of one that does not fit.
func addresses(given *[]string, what, means string, most int) ([]string, []string) {
	out, problems := []string{}, []string{}
	if given == nil {
		return out, nil
	}
	for _, raw := range *given {
		address := singleLine(raw)
		if address == "" || containsString(out, address) {
			continue
		}
		out = append(out, address)
		shown := clip(address, 80)
		switch fault, login := addressFault(address); fault {
		case faultLong:
			problems = append(problems, fmt.Sprintf("%s has %d characters (at most %d): %s", what, utf8.RuneCountInString(address), securityAddress, shown))
		case faultNone:
			problems = append(problems, fmt.Sprintf("%s, such as https://…, not %q. What has no address, such as a CVE number, goes into reference", means, shown))
		case faultScheme:
			problems = append(problems, fmt.Sprintf("%s is an http or https address, not %q", what, shown))
		case faultHost:
			problems = append(problems, fmt.Sprintf("%s, not %q", means, shown))
		case faultLogin:
			// Not shown again: what stands before the @ may be a password.
			problems = append(problems, fmt.Sprintf("%s has a login in it (%s): a public address has none, and no credentials go into a report", what, login))
		}
	}
	if len(out) > most {
		problems = append(problems, fmt.Sprintf("there are %d %s (at most %d): the ones that matter", len(out), map[string]string{"an advisory": "advisories", "a link": "links"}[what], most))
	}
	return out, problems
}
