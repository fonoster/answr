package core

// Move is something the state machine did between an event and its effects: it looked at a step, or used a handler.
type Move struct {
	Flow    string `json:"flow,omitzero"`
	Step    string `json:"step,omitzero"`
	Why     string `json:"why,omitzero"`     // only for a step
	Handler string `json:"handler,omitzero"` // tool_error, no or off_map
	Time    int    `json:"time,omitzero"`    // which time in a row the handler is used
}

// Why a step ran, or didn't.
const (
	Next    = "next"    // it runs: it is the first one that isn't done
	Changed = "changed" // it runs again: one of the values it was done with is another one now
	Undone  = "undone"  // it has to run again: the yes it got no longer counts
	Filled  = "filled"  // it is skipped: its slot has a value
	Done    = "done"    // it is skipped: it was done with the same values
)

func (t *turn) move(step, why string) {
	t.moves = append(t.moves, Move{Flow: t.state.Task.Flow, Step: step, Why: why})
}

// pass notes the steps before one, which are all done. "" is the end of the flow.
func (t *turn) pass(until string) {
	for _, step := range t.steps() {
		switch {
		case step.ID == until:
			return
		case step.Collect != "":
			t.move(step.ID, Filled)
		default:
			t.move(step.ID, Done)
		}
	}
}
