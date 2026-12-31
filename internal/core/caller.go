package core

import (
	"regexp"
	"strings"
)

// Caller is who a request comes from, as the transport layer authenticated it (a token, a
// signed-in browser). Core takes authority from here and never from text the caller
// supplied itself, such as the session header or a field of a hook payload.
type Caller struct {
	// Human is the human: the web UI of a server that asks for no credentials, a signed-in
	// browser, or the admin token.
	Human bool
	// Local is a caller on the server's own machine: anyone while the server asks for no
	// credentials, otherwise only the holder of the token the server keeps for its own machine.
	Local bool
	// Session is the agent session the caller says it is, as "<agent>:<native id>".
	Session string
	// Home is where the caller says it works: the id or handle of a project, or a place such as
	// "root@shop:/opt/shop". It counts only while the server knows no project of the session.
	Home string
	// From is the machine it calls from, as the server knows it: the name of the token the machine
	// was let in with, or else its network address.
	From string
	// Older is an aipm command from before agents had to say where they work.
	Older bool
	// Token is the token for the Security list that the caller holds, with what it may do. Such a
	// caller is neither the human nor an agent of a project: it reaches that list and nothing else.
	Token *SecurityAccess
}

// Name is how the caller is written down: as the actor of events, and as who created or
// finished a todo. Only an authenticated human is ever named "human".
func (c Caller) Name() string {
	switch {
	case c.Human:
		return ownerHuman
	case c.Token != nil:
		return tokenAuthor + c.Token.Name
	case ValidSessionID(c.Session):
		return c.Session
	}
	return unnamedAgent
}

// unnamedAgent is the actor of an agent that named no session.
const unnamedAgent = "agent"

var (
	sessionAgentRe  = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,23}$`)
	sessionNativeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

// reservedActors are the names events use for who acted when it was not an agent: the human,
// the server itself, and the holder of a token for the Security list, who is written down as
// "token:" and the name of the token. No session may be called that: an agent that named its
// session token:checker would write under the name of a token.
var reservedActors = map[string]bool{ownerHuman: true, ownerSystem: true, strings.TrimSuffix(tokenAuthor, ":"): true}

// SessionIDRule says in words what a session id looks like, for error messages.
const SessionIDRule = "a session id looks like <agent>:<native id>, for example claude:3f2a9c1e-5b7d: " +
	"the agent is a short lower-case word (never human, system or token), and the native id is made of letters, digits, " +
	"dots, dashes and underscores and starts with a letter or a digit"

// ValidNativeID reports whether v can be the id an agent gave its own session. Such an id
// ends up on a command line when a session is resumed, so it must not be readable as a
// flag and must not contain spaces.
func ValidNativeID(v string) bool { return sessionNativeRe.MatchString(v) }

// ValidSessionID reports whether v is a session id: "<agent>:<native id>".
func ValidSessionID(v string) bool {
	agent, native, ok := strings.Cut(v, ":")
	return ok && sessionAgentRe.MatchString(agent) && !reservedActors[agent] && ValidNativeID(native)
}

// agentSession is the session an agent named, or "" when what it sent is not a session id.
func agentSession(v string) string {
	if ValidSessionID(v) {
		return v
	}
	return ""
}
