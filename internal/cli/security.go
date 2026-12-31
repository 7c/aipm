package cli

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
)

// Reporting to the human's Security list: what an agent found in something of a third party
// while it worked. There is a way in and no way out: a report, an answer, and nothing to read.

const (
	securityReportUsage = `aipm security report "the finding in words" --severity critical|high|medium|low|info --kind package|service|image|tool|other
    --name NAME [--ecosystem npm|pypi|go|...] --version VERSION --stack name=version... (--details TEXT | --details-file FILE)
    [--advisory ADDRESS]... [--link ADDRESS]... [--reference CVE-or-GHSA-number] [--json]
  Only what is new: look first whether its makers know it already (a CVE record or an advisory, an issue about the same problem, a fix in their
  commits or in a build that is not published yet). What is known is not reported. The details say where you looked, in a paragraph that begins "New:".
  A package is named as its registry names it, with the registry as --ecosystem; an image as its repository, without the tag.`
	securityAnswerUsage = `aipm security answer S3 "your answer, or what is new" [--json]`
	securityWriteOnly   = "Only the human reads the Security list: there is nothing of it to list or show here. Report with\n  " +
		securityReportUsage + "\nand answer what the human asks about a finding, or add to one, with\n  " + securityAnswerUsage
)

// findingCode is what the code of a finding looks like.
var findingCode = regexp.MustCompile(`^S[0-9]{1,9}$`)

func (a *app) cmdSecurity(args []string) error {
	if len(args) == 0 {
		return usageError(securityWriteOnly)
	}
	switch args[0] {
	case "report":
		return a.securityReport(args[1:])
	case "answer":
		return a.securityAnswer(args[1:])
	}
	return usageError(securityWriteOnly)
}

// stackParts reads the parts of a stack as name=version. The name ends at the first "=".
func stackParts(given []string) ([]gen.StackPart, error) {
	parts := make([]gen.StackPart, 0, len(given))
	for _, g := range given {
		name, version, ok := strings.Cut(g, "=")
		if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(version) == "" {
			return nil, usageError(fmt.Sprintf("a part of the stack is name=version, such as --stack node=22.3.0; got %q\n%s", g, securityReportUsage))
		}
		parts = append(parts, gen.StackPart{Name: strings.TrimSpace(name), Version: strings.TrimSpace(version)})
	}
	return parts, nil
}

func (a *app) securityReport(args []string) error {
	flags, pos := parse(args, "project", "severity", "kind", "name", "ecosystem", "version", "stack", "details", "details-file", "reference", "advisory", "link")
	if len(pos) != 1 {
		return usageError(securityReportUsage)
	}
	stack, err := stackParts(flags["stack"])
	if err != nil {
		return err
	}
	details := first(flags, "details")
	if file := first(flags, "details-file"); file != "" {
		if !filepath.IsAbs(file) {
			file = filepath.Join(a.Cwd, file)
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("the file with the details cannot be read: %w", err)
		}
		details = string(raw)
	}
	in := gen.SecurityReport{Title: pos[0], Severity: gen.SecuritySeverity(first(flags, "severity")), Kind: gen.SecurityKind(first(flags, "kind")),
		Name: first(flags, "name"), Version: first(flags, "version"), Stack: stack, Details: details}
	if ref := first(flags, "reference"); ref != "" {
		in.Reference = &ref
	}
	if eco := first(flags, "ecosystem"); eco != "" {
		in.Ecosystem = &eco
	}
	if given := flags["advisory"]; len(given) > 0 {
		in.Advisories = &given
	}
	if given := flags["link"]; len(given) > 0 {
		in.Links = &given
	}
	return a.reportSecurity(flags, in)
}

// reportSecurity sends a report and says what became of it. The command and the tool both end here.
func (a *app) reportSecurity(flags map[string][]string, in gen.SecurityReport) error {
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var receipt gen.SecurityReceipt
	if err := a.c.Do(ctx, "POST", "/api/v1/projects/"+p.Handle+"/security", in, &receipt); err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(a, receipt)
	}
	st, out, begun := a.look(), a.Stdout, false
	st.section(out, "SECURITY", &begun)
	name := fmt.Sprintf("%s (%s)", st.bold(fmt.Sprintf("%q", strings.Join(strings.Fields(in.Title), " "))), st.ref(receipt.Code))
	if receipt.Again {
		fmt.Fprintf(out, "  %s was reported before by this project. It was counted there and not added again.\n", name)
	} else {
		fmt.Fprintf(out, "  %s Reported %s: %s, about the %s %s %s.\n", st.ok("✔"), name, severityWord(st, in.Severity),
			strings.TrimSpace(string(in.Kind)), strings.TrimSpace(in.Name), strings.TrimSpace(in.Version))
	}
	fmt.Fprintf(out, "  Only the human reads the Security list: you cannot look this up again, so keep the code.\n")
	how := "with: " + st.command(fmt.Sprintf(`aipm security answer %s "..."`, receipt.Code))
	if strings.HasPrefix(a.Via, "mcp") {
		how = "with the security_answer tool and finding " + receipt.Code + "."
	}
	fmt.Fprintf(out, "  When they ask about it, the question reaches you with the report. Answer, or add what is new, %s\n", how)
	return nil
}

// severityWord is a severity in the colour of how bad it is.
func severityWord(st style, s gen.SecuritySeverity) string {
	word := strings.ToLower(strings.TrimSpace(string(s)))
	switch gen.SecuritySeverity(word) {
	case gen.SecurityCritical, gen.SecurityHigh:
		return st.bad(word)
	case gen.SecurityMedium:
		return st.warn(word)
	}
	return st.dim(word)
}

func (a *app) securityAnswer(args []string) error {
	// --text is for words that begin with a dash, as a list does.
	flags, pos := parse(args, "project", "text")
	if text := first(flags, "text"); text != "" && len(pos) == 1 {
		pos = append(pos, text)
	}
	if len(pos) != 2 || strings.TrimSpace(pos[1]) == "" {
		return usageError(securityAnswerUsage)
	}
	// What is given as the code becomes part of the address of the request, which the server's
	// log keeps: words pasted there by mistake, such as the title, are not sent anywhere.
	code := strings.ToUpper(strings.TrimSpace(pos[0]))
	if !findingCode.MatchString(code) {
		given := []rune(strings.Join(strings.Fields(pos[0]), " "))
		if len(given) > 40 {
			given = append(given[:40], '…')
		}
		return fmt.Errorf("%q is not the code of a finding. A code looks like S3: you got it when the finding was reported, and the human's question names it", string(given))
	}
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var receipt gen.SecurityReceipt
	if err := a.c.Do(ctx, "POST", "/api/v1/projects/"+p.Handle+"/security/"+url.PathEscape(code)+"/answers", gen.SecurityAnswer{Text: pos[1]}, &receipt); err != nil {
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(a, receipt)
	}
	st, out, begun := a.look(), a.Stdout, false
	st.section(out, "SECURITY", &begun)
	fmt.Fprintf(out, "  %s Your words are on the finding (%s). The human reads them in their Security list.\n", st.ok("✔"), st.ref(receipt.Code))
	return nil
}
