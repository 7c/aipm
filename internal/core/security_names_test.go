package core

import (
	"slices"
	"strings"
	"testing"

	"github.com/7c/aipm/internal/api/gen"
)

// The human asked that agents write the names of packages in one standard form, "so grouping by
// package name shall appear properly" (2026-12-31). A name is one when it says the registry and
// the name there, and nothing else.

func TestAPackageIsNamedByItsRegistryAndItsNameThere(t *testing.T) {
	for _, c := range []struct {
		ecosystem, name, version        string
		wantEco, wantName, wantVer, key string
	}{
		{"npm", "lodash", "4.17.21", "npm", "lodash", "4.17.21", "npm:lodash"},
		// The registry in front of the name, as older agents can write it, and as a package URL.
		{"", "npm:lodash", "4.17.21", "npm", "lodash", "4.17.21", "npm:lodash"},
		{"", "pkg:npm/lodash@4.17.21", "", "npm", "lodash", "4.17.21", "npm:lodash"},
		{"", "pkg:npm/%40angular/core@17.0.0", "17.0.0", "npm", "@angular/core", "17.0.0", "npm:@angular/core"},
		{"", "pkg:maven/org.apache.logging.log4j/log4j-core@2.14.1", "2.14.1", "maven", "org.apache.logging.log4j:log4j-core", "2.14.1", "maven:org.apache.logging.log4j:log4j-core"},
		{"", "pkg:golang/github.com/gorilla/mux@v1.8.0?type=module#sub", "v1.8.0", "go", "github.com/gorilla/mux", "v1.8.0", "go:github.com/gorilla/mux"},
		// Other names for the same registry.
		{"PyPI", "requests", "2.31.0", "pypi", "requests", "2.31.0", "pypi:requests"},
		{"pip", "requests", "2.31.0", "pypi", "requests", "2.31.0", "pypi:requests"},
		{"", "golang:github.com/gorilla/mux", "v1.8.0", "go", "github.com/gorilla/mux", "v1.8.0", "go:github.com/gorilla/mux"},
		{"crates.io", "serde_json", "1.0.0", "cargo", "serde_json", "1.0.0", "cargo:serde-json"},
		{"rubygems", "rails", "7.1.0", "gem", "rails", "7.1.0", "gem:rails"},
		{"apt", "openssl", "3.0.2-0ubuntu1", "deb", "openssl", "3.0.2-0ubuntu1", "deb:openssl"},
		// The version in the name goes where the version is, and is kept when none was given.
		{"npm", "lodash@4.17.21", "4.17.21", "npm", "lodash", "4.17.21", "npm:lodash"},
		{"npm", "@angular/core@17.0.0", "", "npm", "@angular/core", "17.0.0", "npm:@angular/core"},
		{"go", "github.com/gorilla/mux@v1.8.0", "v1.8.0", "go", "github.com/gorilla/mux", "v1.8.0", "go:github.com/gorilla/mux"},
		// What a registry counts as the same name is one name to group by; it stays as written.
		{"pypi", "Flask_SQLAlchemy", "3.1.1", "pypi", "Flask_SQLAlchemy", "3.1.1", "pypi:flask-sqlalchemy"},
		{"pypi", "flask.sqlalchemy", "3.1.1", "pypi", "flask.sqlalchemy", "3.1.1", "pypi:flask-sqlalchemy"},
		{"npm", "Lodash", "4.17.21", "npm", "Lodash", "4.17.21", "npm:lodash"},
		{"maven", "org.apache.logging.log4j:log4j-core", "2.14.1", "maven", "org.apache.logging.log4j:log4j-core", "2.14.1", "maven:org.apache.logging.log4j:log4j-core"},
		// The other ways a version is written with a name: as a requirement, a range, a tag, and as
		// the third part of what Maven calls a package.
		{"pypi", "requests==2.31.0", "", "pypi", "requests", "2.31.0", "pypi:requests"},
		{"pypi", "requests>=2.31", "2.31.0", "pypi", "requests", "2.31.0", "pypi:requests"},
		{"npm", "lodash@latest", "4.17.21", "npm", "lodash", "4.17.21", "npm:lodash"},
		{"npm", "@scope/pkg@^1.2.3", "1.2.5", "npm", "@scope/pkg", "1.2.5", "npm:@scope/pkg"},
		{"gem", "rails@~>7.0", "7.0.8", "gem", "rails", "7.0.8", "gem:rails"},
		{"maven", "org.apache.logging.log4j:log4j-core:2.14.1", "", "maven", "org.apache.logging.log4j:log4j-core", "2.14.1", "maven:org.apache.logging.log4j:log4j-core"},
		{"", "maven:org.apache.logging.log4j:log4j-core:2.14.1", "2.14.1", "maven", "org.apache.logging.log4j:log4j-core", "2.14.1", "maven:org.apache.logging.log4j:log4j-core"},
		// A package URL in capitals, and one of a system's package, whose first part is the system.
		{"", "PKG:npm/lodash@4.17.21", "", "npm", "lodash", "4.17.21", "npm:lodash"},
		{"", "pkg:deb/debian/curl@7.50.3-1", "", "deb", "curl", "7.50.3-1", "deb:curl"},
		// A registry that is not in the list is taken as it is said; one without a registry is generic.
		{"hex", "phoenix", "1.7.0", "hex", "phoenix", "1.7.0", "hex:phoenix"},
		{"", "generic:libfoo", "0.9", "generic", "libfoo", "0.9", "generic:libfoo"},
	} {
		in := gen.SecurityReport{Kind: gen.SecurityPackage, Name: c.name, Version: c.version, Ecosystem: emptyPtr(c.ecosystem)}
		got, problems := standardName(in)
		if len(problems) > 0 || deref(got.Ecosystem, "") != c.wantEco || got.Name != c.wantName || got.Version != c.wantVer {
			t.Errorf("%q of %q: %q of %q, version %q, %v", c.name, c.ecosystem, got.Name, deref(got.Ecosystem, ""), got.Version, problems)
			continue
		}
		if key := nameKey(string(got.Kind), deref(got.Ecosystem, ""), got.Name); key != c.key {
			t.Errorf("%q of %q is grouped as %q, want %q", c.name, c.ecosystem, key, c.key)
		}
	}

	for _, c := range []struct{ ecosystem, name, says string }{
		{"", "lodash", "does not say which registry"},
		{"", "org.apache.logging.log4j:log4j-core", "does not say which registry"},
		{"npm", "the lodash package", "without other words"},
		{"npm", "lodash (npm)", "without other words"},
		{"npm", "https://www.npmjs.com/package/lodash", "its address goes into links"},
		{"node package manager", "lodash", "is no registry"},
		{"npm", "", "does not name"},
		{"", "pkg:npm/", "does not name"},
		{"pypi", "npm:lodash", "says two registries"},
	} {
		in := gen.SecurityReport{Kind: gen.SecurityPackage, Name: c.name, Version: "1.0.0", Ecosystem: emptyPtr(c.ecosystem)}
		in.Title, in.Severity, in.Stack, in.Details = "A finding", gen.SecurityHigh, []gen.StackPart{{Name: "node", Version: "22"}}, itIsNew
		if _, problems := readReport(in); !mentions(problems, c.says) {
			t.Errorf("%q of %q: want a refusal that says %q, got %v", c.name, c.ecosystem, c.says, problems)
		}
	}
}

func TestAnImageIsNamedWithoutItsTag(t *testing.T) {
	for _, c := range []struct{ name, version, wantName, wantVer, key string }{
		{"nginx", "1.25.3", "nginx", "1.25.3", "image:nginx"},
		{"nginx:1.25.3", "", "nginx", "1.25.3", "image:nginx"},
		{"nginx:1.25.3", "1.25.3-alpine", "nginx", "1.25.3-alpine", "image:nginx"},
		{"library/nginx", "1.25", "library/nginx", "1.25", "image:nginx"},
		{"docker.io/library/nginx:latest", "latest", "docker.io/library/nginx", "latest", "image:nginx"},
		{"docker.io/bitnami/redis", "7.2", "docker.io/bitnami/redis", "7.2", "image:bitnami/redis"},
		{"GHCR.io/Owner/App", "sha-1a2b3c", "GHCR.io/Owner/App", "sha-1a2b3c", "image:ghcr.io/owner/app"},
		{"localhost:5000/app:2.0", "", "localhost:5000/app", "2.0", "image:localhost:5000/app"},
		{"localhost:5000/app", "2.0", "localhost:5000/app", "2.0", "image:localhost:5000/app"},
		{"ghcr.io/owner/app@sha256:0123456789abcdef", "", "ghcr.io/owner/app", "sha256:0123456789abcdef", "image:ghcr.io/owner/app"},
	} {
		got, problems := standardName(gen.SecurityReport{Kind: gen.SecurityImage, Name: c.name, Version: c.version})
		if len(problems) > 0 || got.Name != c.wantName || got.Version != c.wantVer || got.Ecosystem != nil {
			t.Errorf("%q: %q, version %q, %v", c.name, got.Name, got.Version, problems)
			continue
		}
		if key := nameKey(string(gen.SecurityImage), "", got.Name); key != c.key {
			t.Errorf("%q is grouped as %q, want %q", c.name, key, c.key)
		}
	}
	if _, problems := standardName(gen.SecurityReport{Kind: gen.SecurityImage, Name: "the nginx image", Version: "1.25"}); !mentions(problems, "without other words") {
		t.Errorf("an image named in words: %v", problems)
	}
}

// A service, a tool and anything else has the name its maker gives it. It is not changed, and
// what is the same thing is grouped together: whatever the capitals, and with a version that
// slipped into the name.
func TestOtherThingsAreGroupedByTheirNameAlone(t *testing.T) {
	for _, c := range []struct {
		kind      gen.SecurityKind
		name, key string
	}{
		{gen.SecurityService, "Acme Mail", "acme mail"},
		{gen.SecurityService, "  ACME   mail ", "acme mail"},
		{gen.SecurityTool, "nginx 1.25.3", "nginx"},
		{gen.SecurityTool, "nginx", "nginx"},
		{gen.SecurityService, "PostgreSQL v16.2", "postgresql"},
		{gen.SecurityOther, "Windows 11", "windows 11"},
		{gen.SecurityOther, "TLS", "tls"},
	} {
		got, problems := standardName(gen.SecurityReport{Kind: c.kind, Name: singleLine(c.name), Version: "seen 2026-12-01", Ecosystem: ptr("npm")})
		if len(problems) > 0 || got.Name != singleLine(c.name) || got.Ecosystem != nil {
			t.Errorf("%q: %+v %v", c.name, got, problems)
		}
		if key := nameKey(string(c.kind), "", got.Name); key != c.key {
			t.Errorf("%q is grouped as %q, want %q", c.name, key, c.key)
		}
	}
	// What was reported before names had a form is folded as far as can be told.
	for name, want := range map[string]string{"lodash": "lodash", "Lodash@4.17.21": "lodash", "npm:lodash": "npm:lodash", "pkg:pypi/Flask_SQLAlchemy@3.1": "pypi:flask-sqlalchemy"} {
		if key := nameKey(string(gen.SecurityPackage), "", name); key != want {
			t.Errorf("an earlier package %q is grouped as %q, want %q", name, key, want)
		}
	}
}

func TestAReportCarriesAdvisoriesAndPublicLinks(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	in := aReport()
	in.Name, in.Ecosystem = "tarsplit@2.4.1", ptr("NPM")
	in.Reference = ptr("CVE-2026-0001")
	in.Advisories = &[]string{" https://nvd.example.org/vuln/detail/CVE-2026-0001 ", "https://github.example.com/advisories/GHSA-aaaa-bbbb-cccc", "https://nvd.example.org/vuln/detail/CVE-2026-0001"}
	in.Links = &[]string{"https://registry.example.org/package/tarsplit", "http://code.example.org/tarsplit/tarsplit"}
	receipt := reportFinding(t, s, p.Handle, in, asAgentA)
	got := finding(t, s, receipt.Code)
	if got.Name != "tarsplit" || deref(got.Ecosystem, "") != "npm" || got.NameKey != "npm:tarsplit" || got.Version != "2.4.1" {
		t.Errorf("what it is about: %q of %q, grouped as %q, version %q", got.Name, deref(got.Ecosystem, ""), got.NameKey, got.Version)
	}
	if !slices.Equal(got.Advisories, []string{"https://nvd.example.org/vuln/detail/CVE-2026-0001", "https://github.example.com/advisories/GHSA-aaaa-bbbb-cccc"}) ||
		!slices.Equal(got.Links, []string{"https://registry.example.org/package/tarsplit", "http://code.example.org/tarsplit/tarsplit"}) || deref(got.Reference, "") != "CVE-2026-0001" {
		t.Errorf("its addresses: advisories %q, links %q, reference %q", got.Advisories, got.Links, deref(got.Reference, ""))
	}
	// Without any, both are lists all the same: the page counts them.
	bare := aReport()
	bare.Title = "Another finding in the same package"
	plain := finding(t, s, reportFinding(t, s, p.Handle, bare, asAgentA).Code)
	if plain.Advisories == nil || plain.Links == nil || len(plain.Advisories)+len(plain.Links) != 0 {
		t.Errorf("a report without addresses: %#v %#v", plain.Advisories, plain.Links)
	}
	// The same thing under another spelling of its name is the same finding.
	again := in
	again.Name, again.Ecosystem = "npm:TarSplit", nil
	if receipt2, _, err := s.ReportSecurity(ctx, p.Handle, again, asAgentA); err != nil || !receipt2.Again || receipt2.Code != receipt.Code {
		t.Errorf("the same finding with its name written another way: %+v %v", receipt2, err)
	}

	// An address is one of the web, without a login in it.
	for _, c := range []struct {
		advisories, links []string
		says              string
	}{
		{[]string{"CVE-2026-0001"}, nil, "an advisory is given by its address"},
		{[]string{"ftp://files.example.org/advisory.txt"}, nil, "http or https"},
		{[]string{"https://user:secret@advisories.example.org/1"}, nil, "has a login in it"},
		{nil, []string{"https://token@code.example.org/tarsplit"}, "has a login in it"},
		{nil, []string{"see the README"}, "a link is the address"},
		{[]string{"https://advisories.example.org/" + strings.Repeat("a", 300)}, nil, "at most 300"},
		{[]string{"https://a.example.org/1", "https://a.example.org/2", "https://a.example.org/3", "https://a.example.org/4", "https://a.example.org/5", "https://a.example.org/6", "https://a.example.org/7", "https://a.example.org/8", "https://a.example.org/9"}, nil, "at most 8"},
		{nil, []string{"https://a.example.org/1", "https://a.example.org/2", "https://a.example.org/3", "https://a.example.org/4", "https://a.example.org/5"}, "at most 4"},
	} {
		bad := aReport()
		bad.Title = "A finding with an address that is none"
		if c.advisories != nil {
			bad.Advisories = &c.advisories
		}
		if c.links != nil {
			bad.Links = &c.links
		}
		if _, _, err := s.ReportSecurity(ctx, p.Handle, bad, asAgentA); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("advisories %q, links %q: want a refusal that says %q, got %v", c.advisories, c.links, c.says, err)
		}
	}
	// A refusal says how the name is to be written, for an agent whose tools do not know yet.
	old := aReport()
	old.Name, old.Ecosystem = "tarsplit", nil
	if _, _, err := s.ReportSecurity(ctx, p.Handle, old, asAgentA); err == nil || !strings.Contains(err.Error(), "npm:lodash") || !strings.Contains(err.Error(), "generic:") {
		t.Errorf("a package without its registry: %v", err)
	}

	// The question of the human takes all of it back to the project.
	asked, err := s.AskSecurity(ctx, receipt.Code, gen.SecurityQuestion{Text: "Is the fixed version out?"}, asHuman)
	if err != nil {
		t.Fatal(err)
	}
	inbox, err := s.GetInbox(ctx, p.Handle, agentA, 0, "test")
	if err != nil || len(inbox.Messages) != 1 || len(asked.Words) != 1 {
		t.Fatalf("the question in the project's inbox: %+v, %v", inbox, err)
	}
	text := inbox.Messages[0].Text
	for _, want := range []string{`the package "tarsplit" (npm), version "2.4.1"`, "> Advisories: https://nvd.example.org/vuln/detail/CVE-2026-0001, https://github.example.com/advisories/GHSA-aaaa-bbbb-cccc",
		"> Links: https://registry.example.org/package/tarsplit, http://code.example.org/tarsplit/tarsplit"} {
		if !strings.Contains(text, want) {
			t.Errorf("the report that goes back with a question lacks %q:\n%s", want, text)
		}
	}
}

func TestAgentsAreToldHowToNameWhatAFindingIsAbout(t *testing.T) {
	format := SecurityFormat()
	for _, want := range []string{"npm:lodash", "pypi:requests", "go:github.com/gorilla/mux", "generic:", "without the tag", "advisories", "public links", "at most 8", "at most 4"} {
		if !strings.Contains(format, want) {
			t.Errorf("the format for reports does not say %q:\n%s", want, format)
		}
	}
	if !strings.Contains(ReportSecurity, "standard form") {
		t.Errorf("the rule every agent has does not ask for a standard name: %s", ReportSecurity)
	}
}
