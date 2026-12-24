package sessionlog

// AgentRow is what code that cannot import the agent declarations knows about one declared
// agent. The rows are generated from the agent declarations into agentrows_gen.go, which
// holds the public agents, and agentrows_private_gen.go, which sets every agent and is left
// out of a build with the rescue_public tag. A test fails when either file differs from what
// the declarations give, so the declarations stay the one place these facts are written.
type AgentRow struct {
	// ID is the agent id.
	ID string
	// Name is the agent's full product name, as messages to a person give it (its declared
	// adapter label), or "" when it has none.
	Name string
	// Public says Conduit names the agent as supported on public surfaces (declared as
	// Declaration.Public). A screen meant to be posted names no other agent.
	Public bool
	// Rescue says the free rescue command covers the agent (declared as Declaration.Rescue).
	Rescue bool
	// Binary is the agent's command name (declared as Update.Binary), or "" when it declares
	// none.
	Binary string
	// HandoverEnv is the variable that carries inline config allowing the handover folder
	// (declared as Interactive.HandoverEnv), or "".
	HandoverEnv string
	// HandoverLabel is the name the handover uses for the agent, or "" when it uses the id.
	HandoverLabel string
	// HandoverTokens is the limit, in estimated tokens, for the handover file the agent
	// reads, or 0 when the agent declares none.
	HandoverTokens int
	// LimitText is how the agent words a limit failure, or nil when its text is never read
	// as a limit.
	LimitText *LimitText
	// RefFormat is the shape of the agent's session ids, or RefFormatNone.
	RefFormat RefFormat
}

// AgentRows returns a copy of every generated row, in declaration order. The phrase lists
// inside a LimitText are shared and must not be changed.
func AgentRows() []AgentRow { return append([]AgentRow(nil), agentRows...) }

// AgentRowByID returns the generated row for an agent id. ok is false for an id with no
// declaration.
func AgentRowByID(id string) (AgentRow, bool) {
	for _, r := range agentRows {
		if r.ID == id {
			return r, true
		}
	}
	return AgentRow{}, false
}
