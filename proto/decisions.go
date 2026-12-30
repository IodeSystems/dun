package proto

// Decisions made for the person (docs/product.md F13; docs/asks.md
// "Decided for you"). A decision is a call an agent made that the person
// could have made: one record kind in the host's ask store, beside the
// closed asks. Its sources: a question its asker closed with no answer
// (DecisionAsk), work started on a completed brief (DecisionBrief, F22),
// a deadline's switch to the fallback (DecisionDeadline, F23), and an
// agent's own call (DecisionAgent, dunctl decide). A listing gives them
// apart (PlanListing.Decisions). The person reverses one in one step
// (DecisionReverse): their words reach the deciding session as a work
// item naming the decision (PeerMsg.Reverses), and the record is marked
// reversed.

func init() {
	command[DecisionReverse]("decision_reverse")
}

// The sources of a decision.
const (
	DecisionAsk      = "ask"      // a question its asker closed done with no answer (plansvc DecidedFor)
	DecisionBrief    = "brief"    // work started on a completed brief (F22, harness completeask.go)
	DecisionDeadline = "deadline" // a step switched to its fallback at its deadline (F23, on deadline: alternate)
	DecisionAgent    = "agent"    // the agent's own call (dunctl decide)
)

// Decision is one call made for the person: who decided (Session, and
// Step when it is a step's), what (Question, Choice), why (Why: the
// agent's account), the Evidence it cites (paths, links, ids), when (At,
// RFC 3339), and its Source. Ask is the closed ask's id when Source is
// DecisionAsk. Reversed is set once the person reversed it.
type Decision struct {
	ID       string            `json:"id"`
	Session  string            `json:"session"`
	Step     string            `json:"step,omitempty"`
	Question string            `json:"question"`
	Choice   string            `json:"choice"`
	Why      string            `json:"why,omitempty"`
	Evidence []string          `json:"evidence,omitempty"`
	At       string            `json:"at"`
	Source   string            `json:"source"`
	Ask      string            `json:"ask,omitempty"`
	Reversed *DecisionReversal `json:"reversed,omitempty"`
}

// DecisionReversal is the person's reversal of a decision: By who (the
// principal's name, as the host knows it), At when, Words what they said.
type DecisionReversal struct {
	By    string `json:"by,omitempty"`
	At    string `json:"at"`
	Words string `json:"words"`
}

// DecisionReverse is the person's reversal of decision ID, from a client,
// with their Words (what to do instead, or why). The person's only: the
// host refuses it from inside a session and for a decision of another
// principal's tree, as an approval. Answered with PlanAnswered: the line
// the deciding session was sent.
type DecisionReverse struct {
	ID    string `json:"id"`
	Words string `json:"words"`
}

// DecisionRef names the decision a reversal reverses, on its message
// (PeerMsg.Reverses): the engine reads the message as the person's
// reversal of that call and acts on it.
type DecisionRef struct {
	ID       string `json:"id"`
	Step     string `json:"step,omitempty"`
	Question string `json:"question"`
	Choice   string `json:"choice"`
	Words    string `json:"words"`
}
