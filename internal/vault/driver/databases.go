package driver

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// databases are the rules that all servers with databases share: what a package gives is a level in
// some databases, or a new one of its own.
type databases struct {
	// levels go from little to much, and each one includes those before it.
	levels        []Choice
	name, pattern *regexp.Regexp
	// system says whether a database holds what every right rests on.
	system func(string) bool
}

// own is the level of a new database that goes with the account.
const own = "own"

const ownDatabase = "A new, empty database of its own. It is deleted with everything in it when the access ends"

func (d databases) rightsFields(help string) []Field {
	return []Field{
		{Name: "level", Title: "What it may do", Required: true, Choices: append(slices.Clone(d.levels), Choice{own, "Everything, in a new database of its own"})},
		{Name: "databases", Title: "Databases", Help: strings.TrimSpace("Their names, with commas in between. Leave it empty for a database of its own. " + help)},
	}
}

func (d databases) ceilingFields() []Field {
	return []Field{
		{Name: "level", Title: "The most a package may give", Choices: d.levels},
		{Name: "databases", Title: "In these databases", Help: "Names with commas in between; * stands for any characters, such as shop_*"},
		{Name: "own", Title: "New databases of their own", Choices: []Choice{{"yes", "Allowed"}, {"no", "Not allowed"}}},
	}
}

func (d databases) list(text string, allowed *regexp.Regexp) ([]string, error) {
	var out []string
	for _, name := range strings.Split(text, ",") {
		name = strings.TrimSpace(name)
		if name == "" || slices.Contains(out, name) {
			continue
		}
		if !allowed.MatchString(name) {
			return nil, fmt.Errorf("%q is not the name of a database", name)
		}
		if d.system(name) || strings.HasPrefix(strings.ToLower(name), Prefix) {
			return nil, fmt.Errorf("%s is never given: it belongs to the server or to one account", name)
		}
		out = append(out, name)
	}
	return out, nil
}

func (d databases) rights(v Values) (Values, error) {
	out, err := Fill(d.rightsFields(""), v)
	if err != nil {
		return nil, err
	}
	list, err := d.list(out["databases"], d.name)
	switch {
	case err != nil:
		return nil, err
	case out["level"] == own && len(list) > 0:
		return nil, errors.New("a database of its own is new: name no other databases with it")
	case out["level"] != own && len(list) == 0:
		return nil, errors.New("Databases is missing")
	}
	if len(list) > 0 {
		out["databases"] = strings.Join(list, ", ")
	}
	return out, nil
}

func (d databases) ceiling(v Values) (Values, error) {
	out, err := Fill(d.ceilingFields(), v)
	if err != nil {
		return nil, err
	}
	list, err := d.list(out["databases"], d.pattern)
	switch {
	case err != nil:
		return nil, err
	case out["level"] == "" && len(list) > 0:
		return nil, errors.New("say what a package may give at most in these databases")
	case out["level"] != "" && len(list) == 0:
		return nil, errors.New("say in which databases")
	case out["level"] == "" && out["own"] != "yes":
		return nil, errors.New("this would allow nothing: name databases, or allow new ones")
	}
	if len(list) > 0 {
		out["databases"] = strings.Join(list, ", ")
	}
	return out, nil
}

func (d databases) rank(level string) int {
	return slices.IndexFunc(d.levels, func(c Choice) bool { return c.Value == level })
}

func (d databases) within(rights, ceiling Values) error {
	if rights["level"] == own {
		if ceiling["own"] != "yes" {
			return errors.New("new databases of their own are not allowed here")
		}
		return nil
	}
	most := d.rank(ceiling["level"])
	if most < 0 {
		return errors.New("only new databases of their own are allowed here")
	}
	if rank := d.rank(rights["level"]); rank < 0 || rank > most {
		return fmt.Errorf("%q is more than %q", rights["level"], ceiling["level"])
	}
	allowed, err := d.list(ceiling["databases"], d.pattern)
	if err != nil {
		return err
	}
	list, err := d.list(rights["databases"], d.name)
	if err != nil {
		return err
	}
	for _, name := range list {
		if !slices.ContainsFunc(allowed, func(pattern string) bool { return matches(pattern, name) }) {
			return fmt.Errorf("the database %s is not among those allowed", name)
		}
	}
	return nil
}

// where names the databases of rights or of a ceiling in a sentence.
func where(v Values) string {
	if v["databases"] == "*" {
		return "every database"
	}
	return inWords(strings.Split(v["databases"], ", "))
}

func inWords(list []string) string {
	if n := len(list); n > 1 {
		return strings.Join(list[:n-1], ", ") + " and " + list[n-1]
	}
	return strings.Join(list, "")
}

// matches compares a name with a pattern in which * stands for any characters.
func matches(pattern, name string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == name
	}
	if !strings.HasPrefix(name, parts[0]) {
		return false
	}
	name = name[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(name, part)
		if i < 0 {
			return false
		}
		name = name[i+len(part):]
	}
	return strings.HasSuffix(name, last)
}
