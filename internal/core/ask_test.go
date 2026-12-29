package core

import (
	"strings"
	"testing"
)

// Agents ask the human in three places. One rule says which is for what, and every agent gets it.
func TestEveryAgentIsToldWhereToAskWhat(t *testing.T) {
	for _, want := range []string{"decision_ask", "choose or answer", "todo for the human", "only they can do", "module or phase", "asks nothing"} {
		if !strings.Contains(WhereToAsk, want) {
			t.Errorf("the rule does not say %q:\n%s", want, WhereToAsk)
		}
	}
	if !strings.Contains(Protocol, WhereToAsk) {
		t.Error("the reminder that goes with everything AIPM tells an agent does not have the rule")
	}
}

// A todo for the human that reads like a question is one for a decision: AIPM says so when an
// agent adds it. What only the human can do with their own hands is a todo.
func TestWhatReadsLikeAQuestion(t *testing.T) {
	for _, title := range []string{
		"Decide: delete the two old landing pages",
		"Decide which extra statistics to store",
		"decide on the day of the launch",
		"Choose the day of the launch",
		"Pick a name for the app",
		"Which machine should we order",
		"Should we keep v1",
		"Approve the new price list",
		"Confirm whether the import may run at night",
		"Is it OK to drop the old table",
		"OK to restart the server on Sunday",
		"Keep v1 webhooks?",
		"  Do we still need the old exports?  ",
		"Yes or no: move to the new registrar",
	} {
		if !AsksAQuestion(title) {
			t.Errorf("%q is a question for the human", title)
		}
	}
	for _, title := range []string{
		"Put the staging key in .env",
		"Look at the staging site",
		"Sign in to the registrar and renew the domain",
		"Call the bank",
		"Check the supplier login and switch its nightly import back on",
		"Order a larger database machine",
		"Send the signed contract",
		"Set up the mail account: its address, password and limits",
		"Add the second DNS provider and test it",
		"Review the draft report",
		"Pickup the parcel",
		"Decision log: keep it tidy",
		"Approval mail: forward it to the accountant",
		"",
	} {
		if AsksAQuestion(title) {
			t.Errorf("%q is something to do, not a question", title)
		}
	}
}
