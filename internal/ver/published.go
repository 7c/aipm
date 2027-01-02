package ver

// Published is the newest version that was out before the one this build is, or is on the way to.
// make bump writes it; a test holds it against CHANGELOG.md.
const Published = "0.18.0"

// PublishedAgentsSince is the oldest version that gives agents what Published gives them: what
// AgentsSince said when Published went out. make bump writes it.
const PublishedAgentsSince = "0.18.0"

// PublishedAgentsSide is the fingerprint of the agents' side of Published, as the test of the
// aipm command takes it. make bump writes it; while a build has the same one, it gives agents
// nothing that Published did not.
const PublishedAgentsSide = "20274b843537eb1a7b0a21ea595b4b6cbd94880de3eee7af83493a4ac4b8f414"
