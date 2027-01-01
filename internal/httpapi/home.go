package httpapi

import (
	"context"
	"net/http"
	"reflect"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/core"
)

// Every agent stays in its own project (internal/core/home.go has the rule and says whose project
// is whose). This is where the API asks: before every operation, from the one table below, so that
// a new operation cannot be forgotten. A test holds the table against the contract.

// homeHeader is where a caller says which project it works in, or where.
const homeHeader = "X-AIPM-Home"

// viaHeader names the program a request comes through.
const viaHeader = "X-AIPM-Via"

// scope is how far an agent reaches with an operation.
type scope int

const (
	// inProject: the path names a project or something in one, and it must be the agent's own.
	inProject scope = iota + 1
	// narrowed: the answer or the action is limited to the agent's own project by the core.
	narrowed
	// wholeBoard: it is about all projects at once, which is for the human and for agents that may
	// work across projects.
	wholeBoard
	// noProject: it is about no project, or says of others only what the contract names.
	noProject
)

var reaches = map[string]scope{
	"GetProject": inProject, "GetProjectBrief": inProject, "GetProjectNews": inProject, "RenameProject": inProject,
	"ListPlans": inProject, "CreatePlan": inProject, "GetPlan": inProject, "PatchPlan": inProject, "SyncItems": inProject,
	"GetPlanDocument": inProject, "PutPlanDocument": inProject, "PatchItem": inProject, "ReportProgress": inProject, "ReportActivity": inProject,
	"ListProjectDecisions": inProject, "AskDecision": inProject, "GetDecision": inProject, "WithdrawDecision": inProject, "ReviseDecision": inProject, "RecordChatAnswer": inProject,
	"GetInbox": inProject, "AckInbox": inProject, "ListMessages": inProject, "GetQueue": inProject,
	"GetProjectRules": inProject, "ReportRulesFiles": inProject,
	"ListTodos": inProject, "CreateTodo": inProject, "SyncTodos": inProject, "UpdateTodo": inProject, "UndoTodo": inProject, "DeleteTodo": inProject, "GetPicture": inProject,
	"GetProjectVault": inProject, "AskVault": inProject, "CollectVaultLogin": inProject, "EndVaultAsk": inProject,
	// An agent reports what it found in a thing of a third party and answers the human about it,
	// in its own project. The list itself is the human's (humanOnly): no agent reads it.
	"ReportSecurity": inProject, "AnswerSecurity": inProject,
	// An agent hands in feedback about the things its project uses, and reads, changes, withdraws
	// and replies on what its own project handed in. The whole list, how a feedback stands and the
	// human's words on it are the human's (humanOnly).
	"ListProjectFeedback": inProject, "GiveFeedback": inProject, "GetProjectFeedback": inProject, "ChangeFeedback": inProject, "WithdrawFeedback": inProject, "ReplyFeedback": inProject,

	"ListProjects": narrowed, "EnsureProject": narrowed, "ListSessions": narrowed, "ListDecisions": narrowed,
	"ListEvents": narrowed, "StreamEvents": narrowed, "Resolve": narrowed, "ListServers": narrowed,

	"GetOverview": wholeBoard, "GetBoard": wholeBoard, "GetHeatmap": wholeBoard, "GetCatchup": wholeBoard, "GetRounds": wholeBoard, "GetTodoRounds": wholeBoard,
	"GetSendoff": wholeBoard, "ListUnheeded": wholeBoard, "ListRulesByProject": wholeBoard,
	// Which AIPM runs on each machine, with the projects that run there: all projects at once.
	"GetVersionMap": wholeBoard,

	"GetHealth": noProject, "GetMe": noProject, "Login": noProject, "Logout": noProject, "GetSettings": noProject,
	"CreatePairing": noProject, "CollectPairing": noProject, "CancelPairing": noProject,
	// The house rules are the human's words to every agent.
	"GetRules": noProject, "ListRuleVersions": noProject,
	// The status line counts what waits for the human, by project. The human switches it on.
	"GetNeeds": noProject,
	// Whether there is a vault to ask, and how it is. What is asked there is in the projects.
	"GetVault": noProject,
	// A hook tells what a session does and gets what is for the project of that session.
	"IngestHook": noProject,
}

// sinceHomes are operations from after commands began to say where they work. No older command knows
// them, so whoever says nothing here is refused, and not taken for one.
var sinceHomes = map[string]bool{"GetProjectVault": true, "AskVault": true, "CollectVaultLogin": true, "EndVaultAsk": true,
	"ReportSecurity": true, "AnswerSecurity": true, "GetVersionMap": true,
	"ListProjectFeedback": true, "GiveFeedback": true, "GetProjectFeedback": true, "ChangeFeedback": true, "WithdrawFeedback": true, "ReplyFeedback": true}

// partInPath are the things in a project that a path can name.
var partInPath = map[string]core.Part{"Plan": core.PartPlan, "Item": core.PartItem, "Decision": core.PartDecision, "Todo": core.PartTodo, "Picture": core.PartPicture}

// named is what the path of a request names, as the handler gets it. It is read from the request that
// goes to the handler and not from the address: that is decoded once more on the way, so an id that
// is encoded twice in the address would be one thing here and another one there.
func named(request any, field string) string {
	v := reflect.ValueOf(request)
	if v.Kind() != reflect.Struct {
		return ""
	}
	if f := v.FieldByName(field); f.IsValid() && f.Kind() == reflect.String {
		return f.String()
	}
	return ""
}

// homeGate lets an agent do only what stays in its own project.
func (s *Server) homeGate(f gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request interface{}) (interface{}, error) {
		if err := s.mayDo(ctx, request, operationID); err != nil {
			return nil, err
		}
		return f(ctx, w, r, request)
	}
}

func (s *Server) mayDo(ctx context.Context, request any, operationID string) error {
	c := coreCaller(ctx)
	if sinceHomes[operationID] {
		c.Older = false
	}
	if c.Older && !c.Human {
		note(ctx, "home", "not said")
	}
	switch how, ok := reaches[operationID]; {
	case c.Human || humanOnly[operationID] || how == noProject || how == narrowed:
		return nil
	case how == wholeBoard:
		return s.svc.MayReachAll(ctx, c)
	case !ok || how != inProject:
		return core.Forbidden("this operation is not open to agents")
	}
	if ref := named(request, "Project"); ref != "" {
		return s.svc.MayReach(ctx, c, ref)
	}
	for name, part := range partInPath {
		if id := named(request, name); id != "" {
			return s.svc.MayReachPart(ctx, c, part, id)
		}
	}
	return core.Forbidden("this operation is not open to agents")
}

// olderCommand says whether a request comes from an aipm command from before agents had to say
// where they work. It says what it is, and nothing about a home.
func olderCommand(r *http.Request) bool {
	via := r.Header.Get(viaHeader)
	return (via == "cli" || via == "mcp") && r.Header.Get(homeHeader) == ""
}
