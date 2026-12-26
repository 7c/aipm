package core

import (
	"net"
	"regexp"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
)

// What looks like something that should not be in a rule. House rules go to every agent, and into
// repositories where the human wants them there. This only warns: the human decides.

var (
	urlWithPasswordRe = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s/:@]+:[^\s/@]{3,}@[^\s]+`)
	emailRe           = regexp.MustCompile(`\b([A-Za-z0-9._%+-]+)@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}\b`)
	secretRe          = regexp.MustCompile(`(?i)\b(?:pass(?:word|wd)?|secret|token|api[_-]?key|access[_-]?key)["']?\s*[:=]\s*["']?[^\s"']{8,}`)
	knownTokenRe      = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{15,}|sk-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|eyJ[A-Za-z0-9_-]{15,}\.[A-Za-z0-9_-]{15,}\.)`)
	privateKeyRe      = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)
	ipRe              = regexp.MustCompile(`\b[0-9]{1,3}(?:\.[0-9]{1,3}){3}\b`)
	// Accounts that people and machines log in as; what follows them is a server, not a mailbox.
	accountNames = wordSet("git root admin ubuntu debian deploy ec2-user")
)

// looksPrivate names what a text seems to give away. It never repeats the text itself.
func looksPrivate(text string) []string {
	var out []string
	if urlWithPasswordRe.MatchString(text) {
		out = append(out, "an address with a password in it")
		text = urlWithPasswordRe.ReplaceAllString(text, " ")
	}
	if privateKeyRe.MatchString(text) {
		out = append(out, "a private key")
	}
	if secretRe.MatchString(text) || knownTokenRe.MatchString(text) {
		out = append(out, "a password or token")
	}
	for _, m := range emailRe.FindAllStringSubmatch(text, -1) {
		if !accountNames[strings.ToLower(m[1])] {
			out = append(out, "an e-mail address")
			break
		}
	}
	for _, v := range ipRe.FindAllString(text, -1) {
		if ip := net.ParseIP(v); ip != nil && !ip.IsLoopback() && !ip.IsUnspecified() {
			out = append(out, "an IP address")
			break
		}
	}
	return out
}

func ruleWarnings(rules []gen.HouseRule) []gen.RuleWarning {
	out := []gen.RuleWarning{}
	for i, r := range rules {
		for _, found := range looksPrivate(r.Title + "\n" + r.Text) {
			out = append(out, gen.RuleWarning{Rule: i, Title: r.Title, Found: found})
		}
	}
	return out
}
