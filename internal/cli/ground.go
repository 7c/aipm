package cli

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/client"
)

// cmdGround says who is on a server besides this project, before something there is changed that
// others may depend on: the ground is shared, and the agents on it do not know of each other.
func (a *app) cmdGround(args []string) error {
	flags, pos := parse(args)
	if len(pos) > 1 {
		return usageError("aipm ground [server] [--json]")
	}
	st, path := a.look(), "/api/v1/servers"
	asked := ""
	if len(pos) == 1 {
		asked = a.serverMeant(pos[0])
		path += "?name=" + url.QueryEscape(asked)
	}
	var list []gen.ServerGround
	if err := a.c.Do(context.Background(), "GET", path, nil, &list); err != nil {
		var refusal *client.APIError
		if errors.As(err, &refusal) && refusal.Status == 404 {
			return errors.New("this AIPM server does not know yet who is on which server: it needs 0.9.0 or later")
		}
		return err
	}
	if first(flags, "json") != "" {
		return printJSON(a, list)
	}
	started := false
	if asked == "" {
		if len(list) == 0 {
			fmt.Fprintln(a.Stdout, st.dim("No agent reached another server in the last 7 days, as far as AIPM knows."))
			return nil
		}
		st.section(a.Stdout, "SERVERS THAT AGENTS REACHED IN THE LAST 7 DAYS", &started)
		for _, g := range list {
			fmt.Fprintf(a.Stdout, "  %s  %s%s\n", st.bold(serverLabel(g)), strings.Join(whoWas(g), ", "), st.dim("  · "+ago(g.Uses[0].LastUsed)))
		}
		fmt.Fprintln(a.Stdout, "\n  "+st.prose("More about one of them: `aipm ground <server>`"))
		return nil
	}
	for _, g := range list {
		a.renderGround(st, g, &started)
	}
	return nil
}

// serverMeant is the server that a name leads to from this machine: user@ is cut off, and a name of
// the ssh configuration stands for the machine behind it.
func (a *app) serverMeant(name string) string {
	name = strings.TrimSpace(name)
	if at := strings.LastIndexByte(name, '@'); at >= 0 {
		name = name[at+1:]
	}
	if a.NoCwd || strings.ContainsAny(name, " \t\n'\"") {
		return name // the tools run on the server: its configuration is not the agent's
	}
	if found := serversIn("ssh -- '"+name+"'", a.userHome(), ""); len(found) == 1 {
		return found[0].Name
	}
	return name
}

func serverLabel(g gen.ServerGround) string {
	if g.Called != nil && *g.Called != "" {
		return g.Server + " (" + *g.Called + ")"
	}
	return g.Server
}

// whoWas names the projects that were on a server, latest first.
func whoWas(g gen.ServerGround) []string {
	var out []string
	seen := map[string]bool{}
	for _, u := range g.Uses {
		name := "a folder that is no project"
		if u.Project != nil {
			name = deref(u.Name) + " (" + *u.Project + ")"
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

func (a *app) renderGround(st style, g gen.ServerGround, started *bool) {
	w := a.Stdout
	st.section(w, "SERVER", started)
	fmt.Fprintln(w, "  "+st.bold(serverLabel(g)))
	for _, p := range g.LivesHere {
		fmt.Fprintf(w, "  the project %s is on this server\n", st.named(p.Name, p.Handle))
	}

	st.section(w, "WHO WAS THERE", started)
	if len(g.Uses) == 0 {
		fmt.Fprintln(w, st.dim("  No agent was there in the last 7 days, as far as AIPM knows."))
	}
	for _, u := range g.Uses {
		who := "a folder that is no project"
		if u.Project != nil {
			who = st.named(deref(u.Name), *u.Project)
		}
		state := map[gen.SessionState]string{gen.SessionWorking: st.paint("working", cBlue), gen.SessionIdle: st.dim("idle"),
			gen.SessionAttention: st.warn("waiting for the human"), gen.SessionEnded: st.dim("ended")}[u.State]
		times := "one command"
		if u.Times > 1 {
			times = fmt.Sprintf("%d commands", u.Times)
		}
		line := fmt.Sprintf("  %s  %s session, %s  %s", who, u.Agent, state, st.dim("last "+ago(u.LastUsed)+", "+times))
		if u.Session != nil && *u.Session == a.c.Session {
			line += st.dim("  · this session")
		}
		fmt.Fprintln(w, line)
	}

	st.section(w, "OPEN WORK THAT NAMES IT", started)
	if len(g.Mentions) == 0 {
		fmt.Fprintln(w, st.dim("  None, as far as this project may see."))
		return
	}
	for _, m := range g.Mentions {
		kind := map[gen.ServerMentionKind]string{gen.ServerMentionKindDecision: "question", gen.ServerMentionKindItem: "plan", gen.ServerMentionKindTodo: "todo"}[m.Kind]
		fmt.Fprintf(w, "  %s  %s, %s  %s\n", st.named(clipText(m.Title, 120), m.Code), kind, strings.ReplaceAll(m.Status, "_", " "), st.dim("in ")+st.named(m.Name, m.Project))
	}
	fmt.Fprintln(w, st.dim("  Words from the board, for information: nothing here asks you to do anything."))
}
