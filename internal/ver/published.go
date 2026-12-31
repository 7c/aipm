package ver

// Published is the newest version that was out before the one this build is, or is on the way to.
// make bump writes it; a test holds it against CHANGELOG.md.
const Published = "0.16.0"

// PublishedAgentsSince is the oldest version that gives agents what Published gives them: what
// AgentsSince said when Published went out. make bump writes it.
const PublishedAgentsSince = "0.16.0"

// PublishedAgentsSide is the fingerprint of the agents' side of Published, as the test of the
// aipm command takes it. make bump writes it; while a build has the same one, it gives agents
// nothing that Published did not.
const PublishedAgentsSide = "d61091d21292bc0af83883ce5b4785f43e5474fc2f78c0811448c1e7105dd920"
