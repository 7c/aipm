package core

// Status values as stored and as used in the API.
const (
	stTodo       = "todo"
	stInProgress = "in_progress"
	stWaiting    = "waiting_decision"
	stBlocked    = "blocked"
	stReview     = "review"
	stDone       = "done"
	stSkipped    = "skipped"

	planPlanning  = "planning"
	planPlanned   = "planned"
	planActive    = "active"
	planPaused    = "paused"
	planDone      = "done"
	planAbandoned = "abandoned"

	sessWorking   = "working"
	sessIdle      = "idle"
	sessAttention = "attention"
	sessEnded     = "ended"

	msgQueued    = "queued"
	msgDelivered = "delivered"
	msgAcked     = "acked"

	decOpen      = "open"
	decAnswered  = "answered"
	decWithdrawn = "withdrawn"

	kindAnswer   = "answer"
	kindNote     = "note"
	kindClosed   = "closed"   // a question was closed without an answer in AIPM
	kindReview   = "reviewed" // the human accepted a module or phase in review, or sent it back
	kindTodo     = "todo"     // the human ticked off a todo that a module or phase waits on
	kindVault    = "vault"    // what became of an access that the project asked the vault for
	kindRevision = "revision" // the human asked for a revised version of a question
	kindSecurity = "security" // the human asked about a finding of the Security list
	kindFeedback = "feedback" // the human asked about feedback that the project handed in
)

var itemStatuses = map[string]bool{
	stTodo: true, stInProgress: true, stWaiting: true, stBlocked: true, stReview: true, stDone: true, stSkipped: true,
}

var planStatuses = map[string]bool{
	planPlanning: true, planPlanned: true, planActive: true, planPaused: true, planDone: true, planAbandoned: true,
}

// statusWords are the plain-language names shown to humans. An item that is stored as "todo"
// is "not started": a todo is an entry on the todo list.
var statusWords = map[string]string{
	stTodo: "not started", stInProgress: "working", stWaiting: "waiting on you", stBlocked: "blocked",
	stReview: "in review", stDone: "done", stSkipped: "skipped",
}
