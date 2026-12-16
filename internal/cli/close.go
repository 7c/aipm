package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/client"
)

const closeUsage = `aipm close <code> --answer "what the human said in the chat" [--option KEY]   or: aipm close <code>... --not-needed`

// cmdClose closes questions that wait on the board although nobody will answer them there: the
// human answered in the conversation, or the answer is not needed any more.
func (a *app) cmdClose(args []string) error {
	flags, codes := parse(args, "answer", "option", "project")
	answer, option := strings.TrimSpace(first(flags, "answer")), strings.TrimSpace(first(flags, "option"))
	notNeeded, err := onOff(flags, "not-needed")
	if err != nil {
		return err
	}
	answered := answer != "" || option != ""
	if len(codes) == 0 || answered == notNeeded || (answered && len(codes) > 1) {
		return usageError(closeUsage)
	}
	ctx := context.Background()
	p, err := a.lookup(ctx, flags)
	if err != nil {
		return err
	}
	var asked []gen.Decision
	if err := a.c.Do(ctx, "GET", "/api/v1/projects/"+p.Handle+"/decisions", nil, &asked); err != nil {
		return err
	}
	var chosen []gen.Decision
	for _, code := range codes {
		found := false
		for _, d := range asked {
			if strings.EqualFold(d.Code, code) {
				chosen, found = append(chosen, d), true
			}
		}
		if !found {
			return fmt.Errorf("project %s has no question %s; aipm status lists the open ones", a.look().named(p.Name, p.Handle), code)
		}
	}
	st := a.look()
	if notNeeded {
		// One that was closed on the board meanwhile keeps nobody from closing the others.
		var closed error
		done := 0
		for _, d := range chosen {
			err := a.c.Do(ctx, "POST", "/api/v1/decisions/"+d.Id+"/withdraw", nil, nil)
			var refusal *client.APIError
			switch {
			case err == nil:
				a.done("Decision %s is taken back: %s\n", st.warn(d.Code), st.bold(d.Question))
				done++
			case errors.As(err, &refusal) && refusal.Status == http.StatusConflict:
				closed = err
				if len(chosen) > 1 {
					fmt.Fprintf(a.Stdout, "%s %s\n", st.dim("–"), refusal.Message)
				}
			default:
				return err
			}
		}
		if done == 0 {
			return closed
		}
		return nil
	}
	return a.recordAnswer(ctx, chosen[0], option, answer)
}

// recordAnswer writes down what the human said in the conversation. Words that are those of an
// option stand for that option.
func (a *app) recordAnswer(ctx context.Context, d gen.Decision, option, answer string) error {
	if option == "" {
		for _, o := range d.Options {
			if strings.EqualFold(o.Key, answer) || strings.EqualFold(strings.TrimSpace(o.Label), answer) {
				option, answer = o.Key, ""
				break
			}
		}
	}
	var out gen.Decision
	err := a.c.Do(ctx, "POST", "/api/v1/decisions/"+d.Id+"/chat-answer", gen.DecisionAnswer{Option: strOrNil(option), Text: strOrNil(answer)}, &out)
	var refusal *client.APIError
	if errors.As(err, &refusal) && refusal.Status == 404 {
		// The question was found a moment ago: it is the call that is not there.
		return errors.New("this AIPM server cannot record answers from the chat yet: update the server, or close the question with --not-needed")
	}
	if err != nil {
		return err
	}
	st := a.look()
	words := answerLabel(out)
	if said := deref(out.AnswerText); said != "" && said != words {
		words += " — " + said
	}
	a.done("Decision %s is closed: %s\nAnswer from the chat: %s\n", st.warn(out.Code), st.bold(out.Question), st.bold(words))
	fmt.Fprintln(a.Stdout, st.prose("The board shows it as recorded by you, and the human can correct it there."))
	return nil
}
