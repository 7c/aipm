package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// Standing answers: a rule the human sets for a project. A question that does
// not block work and has exactly one recommended option gets that option when the human has
// not answered it in time. Questions the human snoozed are left alone. Every such answer is
// marked: on the decision, in its event (and so the audit log and the catch-up), and in the
// message the agent receives.

// MaxStandingMinutes is the longest wait a standing answer can have: a day.
const MaxStandingMinutes = 24 * 60

// setStandingAnswer switches p's rule on or off. A rule that is switched on, or changed,
// counts from now, so an old question is not answered the moment the rule appears.
func (s *Service) setStandingAnswer(p *projectRow, in gen.StandingAnswerPatch) error {
	if !in.Enabled {
		p.StandingAfter = sql.NullInt64{}
		p.StandingSince = time.Time{}
		return nil
	}
	if in.AfterMinutes == nil {
		return errBad("say after how many minutes the standing answer takes the recommendation (0 to %d)", MaxStandingMinutes)
	}
	after := *in.AfterMinutes
	if after < 0 || after > MaxStandingMinutes {
		return errBad("a standing answer waits 0 to %d minutes, not %d", MaxStandingMinutes, after)
	}
	if p.StandingAfter.Valid && p.StandingAfter.Int64 == int64(after) {
		return nil
	}
	p.StandingAfter = sql.NullInt64{Int64: int64(after), Valid: true}
	p.StandingSince = s.now()
	return nil
}

// standingSummary says in the project's event what its standing answer now is.
func standingSummary(p *projectRow) string {
	if !p.StandingAfter.Valid {
		return fmt.Sprintf("Standing answer for %s switched off: every question waits for you", p.label())
	}
	return fmt.Sprintf("Standing answer for %s: questions that do not block work get their recommended option %s",
		p.label(), standingDelay(int(p.StandingAfter.Int64), "without your answer"))
}

// standingDelay is "at once", or "after 10 minutes" followed by what the wait is for.
func standingDelay(minutes int, waiting string) string {
	switch {
	case minutes == 0:
		return "at once"
	case minutes%60 == 0:
		return fmt.Sprintf("after %s %s", plural(minutes/60, "hour"), waiting)
	default:
		return fmt.Sprintf("after %s %s", plural(minutes, "minute"), waiting)
	}
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// recommendedOption is the one option the agent recommended, or nil when it recommended none
// or several.
func recommendedOption(options []gen.DecisionOption) *gen.DecisionOption {
	var found *gen.DecisionOption
	for i := range options {
		if options[i].Recommended != nil && *options[i].Recommended {
			if found != nil {
				return nil
			}
			found = &options[i]
		}
	}
	return found
}

// autoAnswerAt is when a standing answer takes an open question, or nil when it never will.
func autoAnswerAt(d gen.Decision, snoozed bool, archived bool, after sql.NullInt64, since time.Time) *time.Time {
	if d.Status != gen.Open || d.Blocking || snoozed || archived || !after.Valid || recommendedOption(d.Options) == nil {
		return nil
	}
	from := d.CreatedAt
	if since.After(from) {
		from = since
	}
	at := from.Add(time.Duration(after.Int64) * time.Minute)
	return &at
}

// ApplyStandingAnswers answers every open question whose standing answer is due and says how
// many it answered. The server calls it every few seconds, and right after a question is
// asked in a project whose rule answers at once.
func (s *Service) ApplyStandingAnswers(ctx context.Context) (int, error) {
	due, err := s.dueStandingAnswers(ctx, s.db)
	if err != nil || len(due) == 0 {
		return 0, err
	}
	answered := 0
	err = s.write(ctx, func(t *txn) error {
		answered = 0
		ids, err := s.dueStandingAnswers(ctx, t) // the human may have answered in the meantime
		if err != nil {
			return err
		}
		for _, id := range ids {
			d, err := s.decisionByRef(ctx, t, id)
			if err != nil {
				return err
			}
			proj, err := s.projectByRef(ctx, t, d.ProjectId)
			if err != nil {
				return err
			}
			rule := int(proj.StandingAfter.Int64)
			if err := s.answer(ctx, t, proj, d, recommendedOption(d.Options), "", &rule, nil); err != nil {
				return err
			}
			answered++
		}
		return nil
	})
	return answered, err
}

// dueStandingAnswers lists the open questions a standing answer is to take now.
func (s *Service) dueStandingAnswers(ctx context.Context, db q) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT d.id FROM decisions d JOIN projects p ON p.id = d.project_id
		WHERE d.status = 'open' AND d.blocking = 0 AND d.snoozed_until IS NULL AND p.archived = 0 AND p.standing_after IS NOT NULL AND NOT `+revisionWaits)
	if err != nil {
		return nil, err
	}
	var candidates []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		candidates = append(candidates, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	now := s.now()
	var due []string
	for _, id := range candidates {
		d, err := s.decisionByRef(ctx, db, id)
		if err != nil {
			return nil, err
		}
		if d.AutoAnswerAt != nil && !d.AutoAnswerAt.After(now) {
			due = append(due, id)
		}
	}
	return due, nil
}

// standingAnswerSummary is the event line of an answer the standing answer gave.
func standingAnswerSummary(d gen.Decision, label string, minutes int) string {
	if minutes == 0 {
		return fmt.Sprintf("Decision %s answered at once by your standing answer: %s, the recommendation", d.Code, label)
	}
	return fmt.Sprintf("Decision %s answered by your standing answer: %s, the recommendation, %s", d.Code, label,
		standingDelay(minutes, "without your answer"))
}

// renderStandingAnswer is the text an agent receives for an answer its project's standing
// answer gave: it says plainly that the human did not type it.
func renderStandingAnswer(proj *projectRow, d gen.Decision, chosen *gen.DecisionOption, minutes int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[AIPM] Decision %s for project %s was answered by the human's standing answer, not typed by the human: "+
		"it takes the recommended option of a question that does not block work %s.\n",
		d.Code, proj.label(), standingDelay(minutes, "without an answer from them"))
	fmt.Fprintf(&b, "Question: %s\n", d.Question)
	fmt.Fprintf(&b, "Answer: %s (option %q)\n", chosen.Label, chosen.Key)
	if d.ItemTitle != nil && d.ItemPath != nil {
		fmt.Fprintf(&b, "This unblocks: %s (%s)\n", *d.ItemTitle, lastRef(*d.ItemPath))
	}
	return strings.TrimRight(b.String(), "\n")
}

// optionLabel is the label of the option a decision was answered with.
func optionLabel(d gen.Decision) string {
	for _, o := range d.Options {
		if d.AnswerOption != nil && o.Key == *d.AnswerOption {
			return o.Label
		}
	}
	return deref(d.AnswerText, "")
}

// answeredByRule reports whether the data of a decision.answered event marks an answer the
// standing answer gave.
func answeredByRule(data string) bool {
	var d struct {
		By string `json:"by"`
	}
	return json.Unmarshal([]byte(data), &d) == nil && d.By == string(gen.AnsweredByStandingAnswer)
}
