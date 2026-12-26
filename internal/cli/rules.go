package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/client"
	"github.com/7c/aipm/internal/core"
)

const rulesUsage = "aipm rules [sync | install [claude|codex|antigravity] | uninstall [claude|codex|antigravity]] [--json] (the human writes the rules in AIPM)"

var theAgents = []string{"claude", "codex", "antigravity"}

var agentCalled = map[string]string{"claude": "Claude Code", "codex": "Codex", "antigravity": "Antigravity"}

// cmdRules shows the house rules, and writes them into the files of instructions that agents read.
func (a *app) cmdRules(args []string) error {
	flags, pos := parse(args, "project")
	verb := ""
	if len(pos) > 0 {
		verb, pos = pos[0], pos[1:]
	}
	switch verb {
	case "", "show":
		if len(pos) == 0 {
			return a.showRules(flags)
		}
	case "sync":
		if len(pos) == 0 {
			return a.syncRules(flags)
		}
	case "install", "uninstall":
		if len(pos) == 0 || len(pos) == 1 && slices.Contains(theAgents, pos[0]) {
			return a.machineRules(verb == "install", pos)
		}
	}
	return usageError(rulesUsage)
}

// rulesErr says in words what an older server answers when it is asked for house rules.
func rulesErr(err error) error {
	var refusal *client.APIError
	if errors.As(err, &refusal) && refusal.Status == 404 {
		return errors.New("this AIPM server does not know house rules yet: it needs 0.9.0 or later")
	}
	return err
}

func (a *app) projectRules(ctx context.Context, p *gen.Project) (gen.ProjectRules, error) {
	var out gen.ProjectRules
	return out, rulesErr(a.c.Do(ctx, "GET", "/api/v1/projects/"+p.Handle+"/rules", nil, &out))
}

// allRules are the house rules for every project; those that an agent goes by in any folder when
// one is named.
func (a *app) allRules(ctx context.Context, agent string) (gen.HouseRules, error) {
	path := "/api/v1/rules"
	if agent != "" {
		path += "?agent=" + agent
	}
	var out gen.HouseRules
	return out, rulesErr(a.c.Do(ctx, "GET", path, nil, &out))
}

// forWhom is who a rule is for when that is not everyone.
func forWhom(s gen.RuleScope) string {
	var values []string
	if s.Values != nil {
		values = slices.Clone(*s.Values)
	}
	switch s.To {
	case gen.Agents:
		for i, v := range values {
			if name := agentCalled[v]; name != "" {
				values[i] = name
			}
		}
		return "for " + strings.Join(values, " and ") + " only"
	case gen.Stacks:
		return "for " + strings.Join(values, " and ") + " projects"
	case gen.Projects:
		return "for " + strings.Join(values, " and ") + " only"
	}
	return ""
}

func (a *app) noRulesYet() {
	fmt.Fprintln(a.Stdout, a.look().dim("There are no house rules yet. The human writes them in AIPM, on the page House rules."))
}

func (a *app) renderRule(st style, r gen.HouseRule, remark string) {
	line := "  " + st.named(r.Title, r.Code)
	if remark != "" {
		line += st.dim("  · " + remark)
	}
	fmt.Fprintln(a.Stdout, line)
	if r.Text != "" {
		fmt.Fprintln(a.Stdout, "      "+strings.ReplaceAll(r.Text, "\n", "\n      "))
	}
}

func (a *app) showRules(flags map[string][]string) error {
	ctx, st, started := context.Background(), a.look(), false
	asJSON := first(flags, "json") != ""
	p, err := a.lookup(ctx, flags)
	if errors.Is(err, errNotRegistered) || errors.Is(err, errNoDirectory) {
		all, err := a.allRules(ctx, "")
		switch {
		case err != nil:
			return err
		case asJSON:
			return printJSON(a, all)
		case all.Version == 0:
			a.noRulesYet()
			return nil
		}
		st.section(a.Stdout, fmt.Sprintf("HOUSE RULES, version %d", all.Version), &started)
		for _, r := range all.Rules {
			a.renderRule(st, r, forWhom(r.Scope))
		}
		return nil
	}
	if err != nil {
		return err
	}
	pr, err := a.projectRules(ctx, p)
	switch {
	case err != nil:
		return err
	case asJSON:
		return printJSON(a, pr)
	case pr.Version == 0:
		a.noRulesYet()
		return nil
	}

	st.section(a.Stdout, fmt.Sprintf("HOUSE RULES of %s, version %d", p.Name, pr.Version), &started)
	var others []gen.ProjectRule
	for _, r := range pr.Rules {
		if !r.Applies {
			others = append(others, r)
			continue
		}
		remark := ""
		if r.Rule.Scope.To == gen.Agents {
			remark = forWhom(r.Rule.Scope)
		}
		a.renderRule(st, r.Rule, remark)
	}
	if len(others) == len(pr.Rules) {
		fmt.Fprintln(a.Stdout, st.dim("  None of them is for this project."))
	}
	if len(others) > 0 {
		st.section(a.Stdout, "NOT IN THIS PROJECT", &started)
		for _, r := range others {
			remark := forWhom(r.Rule.Scope)
			if r.LeftOut {
				remark = "the human left it out here"
			}
			fmt.Fprintf(a.Stdout, "  %s%s\n", st.named(r.Rule.Title, r.Rule.Code), st.dim("  · "+remark))
		}
	}
	st.section(a.Stdout, "WHERE THEY ARE KEPT", &started)
	fmt.Fprintln(a.Stdout, "  "+st.prose(keptWhere(pr.Standing)))
	return nil
}

// keptWhere says where a project has the rules, and what is to be done about it.
func keptWhere(s gen.RulesStanding) string {
	switch s.State {
	case gen.RulesStandingStateMissing:
		return "In this project's repository, says the human, and they are not there yet. Write them: `aipm rules sync`"
	case gen.RulesStandingStateBehind:
		return fmt.Sprintf("In this project's repository, where they are not up to date (version %d). Write them again: `aipm rules sync`", s.Version)
	case gen.RulesStandingStateLeftover:
		return "On the board only, says the human, and the repository still has them. Take them out: `aipm rules sync`"
	}
	if s.Kept == gen.RulesKeptRepository {
		return "In this project's repository. AIPM tells the agents what is not in the files they read."
	}
	return "On the board only: AIPM tells the agents, and nothing is written into the project."
}

// rulesChange is what is to happen to one file of instructions.
type rulesChange struct {
	file, name string // where it is, and how it is called to a person
	had        string // its text
	exists     bool
	text       string // the text it is to have
	block      *rulesInFile
	rules      []gen.HouseRule // empty: it is to have none
}

// planRules works out how a file gets these rules, or loses those it has when there are none.
func planRules(file, name string, version int, rules []gen.HouseRule) (rulesChange, error) {
	c := rulesChange{file: file, name: name, rules: rules}
	c.had, c.exists = readInstructions(file)
	c.text = c.had
	if !c.exists {
		if _, err := os.Lstat(file); err == nil {
			return c, fmt.Errorf("%s cannot be read as a text file in UTF-8 of at most %d KB", name, maxInstructions>>10)
		}
	}
	var err error
	if c.block, err = findBlock(c.had); err != nil {
		return c, fmt.Errorf("%s: %w. No file was changed", name, err)
	}
	block := ""
	if len(rules) > 0 {
		if c.block != nil && !c.block.edited && sameRules(c.block.rules, rules) {
			return c, nil
		}
		block = rulesBlock(version, rules)
	}
	c.text, err = withBlock(c.had, block)
	return c, err
}

// sameRules says whether a block has these rules with the words they have now.
func sameRules(stamps []string, rules []gen.HouseRule) bool {
	if len(stamps) != len(rules) {
		return false
	}
	return !slices.ContainsFunc(rules, func(r gen.HouseRule) bool { return !slices.Contains(stamps, core.Stamp(r)) })
}

func (c rulesChange) changes() bool { return c.text != c.had || !c.exists && c.text != "" }

func (c rulesChange) write() error {
	switch {
	case !c.exists:
		if err := os.MkdirAll(filepath.Dir(c.file), 0o755); err != nil {
			return err
		}
		return createTodoFile(c.file, c.text)
	case strings.TrimSpace(c.text) == "":
		// It held the rules and nothing else. A link is not the file, so that is emptied instead.
		if info, err := os.Lstat(c.file); err == nil && info.Mode().IsRegular() {
			if now, _ := readInstructions(c.file); now != c.had {
				return errors.New("the file was changed meanwhile")
			}
			return os.Remove(c.file)
		}
	}
	return rewriteTodoFile(c.file, c.had, c.text)
}

// writeRules does what was planned and says so. What somebody had written into a block by hand is
// shown: AIPM replaces it, and the human may want it as a rule.
func (a *app) writeRules(st style, plan []rulesChange, version int) error {
	for _, c := range plan {
		if !c.changes() {
			continue
		}
		if err := c.write(); err != nil {
			return fmt.Errorf("%s could not be written: %w", c.name, err)
		}
		switch _, err := os.Lstat(c.file); {
		case len(c.rules) > 0:
			a.done("%s has the house rules, version %d.\n", st.bold(c.name), version)
		case err != nil:
			a.done("The house rules are taken out of %s. It held nothing else, so it is gone.\n", st.bold(c.name))
		default:
			a.done("The house rules are taken out of %s.\n", st.bold(c.name))
		}
		if c.block != nil && c.block.edited {
			fmt.Fprintln(a.Stdout, "  "+st.warn("They had been changed by hand there.")+" This is what was in their place; the human can make a rule of it in AIPM:")
			fmt.Fprintln(a.Stdout, "      "+strings.ReplaceAll(strings.TrimSpace(c.block.body), "\n", "\n      "))
		}
	}
	return nil
}

// syncRules brings the files of this project, and the machine's own where they have the rules, up
// to date.
func (a *app) syncRules(flags map[string][]string) error {
	ctx, st := context.Background(), a.look()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	here, err := a.lookupHere(ctx)
	if errors.Is(err, errNoDirectory) {
		return errors.New("the files of this project are not on this machine: run `aipm rules sync` in its folder")
	}
	if err != nil && !errors.Is(err, errNotRegistered) {
		return err
	}
	if here == nil || here.Handle != p.Handle {
		return fmt.Errorf("this directory is not the project %s (%s): run `aipm rules sync` in its folder", p.Name, p.Handle)
	}
	pr, err := a.projectRules(ctx, p)
	if err != nil {
		return err
	}
	if pr.Version == 0 {
		a.noRulesYet()
		return nil
	}
	dir, home := a.projectDir(), a.userHome()
	file, name, notOurs := rulesFileOf(dir, machinePaths(home, a.Getenv)...)

	// A repository is read by every agent, so it has no rules for one of them only.
	var shared []gen.HouseRule
	keep := pr.Standing.Kept == gen.RulesKeptRepository
	if keep {
		if notOurs != nil {
			return fmt.Errorf("%w. Put that right first, or the human keeps the rules on the board instead", notOurs)
		}
		for _, r := range pr.Rules {
			if r.Applies && r.Rule.Scope.To != gen.Agents {
				shared = append(shared, r.Rule)
			}
		}
	}
	var plan []rulesChange
	if notOurs == nil {
		c, err := planRules(file, name, pr.Version, shared)
		// Without rules to write, a file that cannot be read is not ours to complain about.
		if err != nil && (keep || c.had != "") {
			return err
		}
		if err == nil {
			plan = append(plan, c)
		}
	}
	inRepository := len(plan)
	for _, m := range machineFilesOf(theAgents, home, a.Getenv) {
		c, _, err := a.planMachineRules(ctx, m, false)
		if err != nil {
			return err
		}
		if c != nil {
			plan = append(plan, *c)
		}
	}
	if err := a.writeRules(st, plan, pr.Version); err != nil {
		return err
	}

	seen := rulesFilesSeen(dir, dir, "", home, a.Getenv)
	for i := range seen {
		seen[i].Loaded = nil // nobody starts here
	}
	if err := a.c.Do(ctx, "PUT", "/api/v1/projects/"+p.Handle+"/rules/files", map[string]any{"files": seen}, nil); err != nil {
		return fmt.Errorf("the files are written, but the board did not hear of it: %w. Sync again", err)
	}
	var commit []string
	changed := false
	for i, c := range plan {
		if c.changes() {
			changed = true
			if i < inRepository {
				commit = append(commit, c.name)
			}
		}
	}
	switch {
	case len(commit) > 0:
		fmt.Fprintf(a.Stdout, "  Commit %s with the project.\n", strings.Join(commit, " and "))
	case len(shared) > 0 && !changed:
		fmt.Fprintf(a.Stdout, "Nothing to change: %s has the house rules of %s as they are now, version %d.\n", st.bold(name), named(st, p), pr.Version)
	case !keep:
		fmt.Fprintf(a.Stdout, "The human keeps the house rules of %s on the board: AIPM tells the agents, and nothing is to be written here.\n", named(st, p))
	case !changed:
		fmt.Fprintf(a.Stdout, "Nothing to change: no house rule for everyone holds in %s.\n", named(st, p))
	}
	return nil
}

// projectDir is the folder of the project this command runs in.
func (a *app) projectDir() string {
	if conf, err := FindConf(a.Cwd); err == nil && conf != nil {
		return conf.Dir
	}
	return FindRoot(a.Cwd)
}

// planMachineRules is planRules for a file that agents read in every folder. It gets the rules
// that are for everybody who reads it; the others are returned. Without want it is only for a
// file that has the rules already, and nil otherwise.
func (a *app) planMachineRules(ctx context.Context, m machineFile, want bool) (*rulesChange, []gen.HouseRule, error) {
	if !want {
		// Marks that are broken there are no reason to stop a project's sync.
		text, _ := readInstructions(m.file)
		if b, err := findBlock(text); err != nil || b == nil {
			return nil, nil, nil
		}
	}
	var rules, others []gen.HouseRule
	version := 0
	for i, agent := range m.readers {
		its, err := a.allRules(ctx, agent)
		if err != nil {
			return nil, nil, err
		}
		if i == 0 {
			rules, version = its.Rules, its.Version
			continue
		}
		in := func(list []gen.HouseRule) func(gen.HouseRule) bool {
			return func(r gen.HouseRule) bool {
				return slices.ContainsFunc(list, func(o gen.HouseRule) bool { return o.Code == r.Code })
			}
		}
		var both []gen.HouseRule
		for _, r := range rules {
			if in(its.Rules)(r) {
				both = append(both, r)
			} else {
				others = append(others, r)
			}
		}
		for _, r := range its.Rules {
			if !in(rules)(r) && !in(others)(r) {
				others = append(others, r)
			}
		}
		rules = both
	}
	c, err := planRules(m.file, homely(m.file, a.userHome()), version, rules)
	return &c, others, err
}

// machineRules puts the rules for every folder into the files of instructions of the agents on
// this machine, or takes them out: for work outside of any project, and without AIPM's hooks.
func (a *app) machineRules(install bool, agents []string) error {
	ctx, st, home := context.Background(), a.look(), a.userHome()
	if a.NoCwd {
		return errors.New("the files of your machine are not here: run `aipm rules install` there")
	}
	named := len(agents) > 0
	if !named {
		agents = theAgents
	}
	for _, agent := range agents {
		if !filepath.IsAbs(machineRulesFile(agent, home, a.Getenv)) {
			return fmt.Errorf("where %s has its settings is not known: %s has to be a full path", agentCalled[agent],
				map[string]string{"claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME"}[agent])
		}
	}
	var plan []rulesChange
	version := 0
	if install {
		all, err := a.allRules(ctx, "")
		if err != nil {
			return err
		}
		if version = all.Version; version == 0 {
			a.noRulesYet()
			return nil
		}
	}
	if install {
		var here []string
		for _, agent := range agents {
			if a.agentIsHere(agent, machineRulesFile(agent, home, a.Getenv)) {
				here = append(here, agent)
			} else if named {
				return fmt.Errorf("%s was not found on this machine", agentCalled[agent])
			}
		}
		agents = here
	}
	var notes []string
	for _, m := range machineFilesOf(agents, home, a.Getenv) {
		if install {
			c, others, err := a.planMachineRules(ctx, m, true)
			if err != nil {
				return err
			}
			plan = append(plan, *c)
			if len(others) > 0 {
				names, readers := make([]string, len(others)), make([]string, len(m.readers))
				for i, r := range others {
					names[i] = st.named(r.Title, r.Code)
				}
				for i, agent := range m.readers {
					readers[i] = agentCalled[agent]
				}
				notes = append(notes, fmt.Sprintf("%s read %s, so it has only what is for all of them. Not in it: %s.",
					strings.Join(readers, " and "), st.bold(c.name), strings.Join(names, ", ")))
			}
			continue
		}
		c, err := planRules(m.file, homely(m.file, home), 0, nil)
		if err != nil {
			if !named && c.had == "" {
				continue
			}
			return err
		}
		plan = append(plan, c)
	}
	if len(plan) == 0 && install {
		return errors.New("no Claude Code, Codex or Antigravity was found on this machine")
	}
	if err := a.writeRules(st, plan, version); err != nil {
		return err
	}
	changed := false
	for _, c := range plan {
		switch {
		case c.changes():
			changed = true
		case install && len(c.rules) == 0:
			fmt.Fprintf(a.Stdout, "No house rule is for every folder, so %s stays as it is.\n", st.bold(c.name))
		case install:
			fmt.Fprintf(a.Stdout, "Nothing to change: %s has the house rules, version %d.\n", st.bold(c.name), version)
		case named:
			fmt.Fprintf(a.Stdout, "Nothing to change: %s has no house rules.\n", st.bold(c.name))
		}
	}
	for _, note := range notes {
		fmt.Fprintln(a.Stdout, "  "+note)
	}
	switch {
	case install && changed:
		fmt.Fprintln(a.Stdout, "  "+st.prose("Every session on this machine reads them, in any folder. `aipm rules sync` in a project keeps them up to date."))
	case !install && !changed && !named:
		fmt.Fprintln(a.Stdout, "Nothing to change: no agent on this machine has house rules in its own file.")
	}
	return nil
}

// agentIsHere says whether an agent is used on this machine: its program is there, or the folder
// of its settings.
func (a *app) agentIsHere(agent, file string) bool {
	settings := filepath.Dir(file)
	if agent == "claude" {
		settings = filepath.Dir(settings) // its rules have a folder of their own in there
	}
	if info, err := os.Stat(settings); err == nil && info.IsDir() {
		return true
	}
	_, _, err := a.findAgent(agent)
	return err == nil
}

// renderRulesOf names the rules of a project in its status. A server that has none says nothing.
func (a *app) renderRulesOf(st style, handle string, started *bool) {
	pr, err := a.projectRules(context.Background(), &gen.Project{Handle: handle})
	if err != nil || pr.Version == 0 {
		return
	}
	var lines []string
	for _, r := range pr.Rules {
		if !r.Applies {
			continue
		}
		line := "  " + st.named(r.Rule.Title, r.Rule.Code)
		if r.Rule.Scope.To == gen.Agents {
			line += st.dim("  · " + forWhom(r.Rule.Scope))
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return
	}
	st.section(a.Stdout, "HOUSE RULES", started)
	fmt.Fprintln(a.Stdout, strings.Join(lines, "\n"))
	fmt.Fprintln(a.Stdout, st.prose("  In full: `aipm rules`"))
	switch pr.Standing.State {
	case gen.RulesStandingStateMissing, gen.RulesStandingStateBehind, gen.RulesStandingStateLeftover:
		fmt.Fprintln(a.Stdout, "  "+st.warn("To be done:")+" "+st.prose(keptWhere(pr.Standing)))
	}
}
