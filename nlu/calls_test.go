package nlu

import (
	"encoding/json/v2"
	"os"
	"slices"
	"testing"

	"github.com/fonoster/answr/spec"
)

// firstCall is a sentence of testdata/first-calls.json, which has only sentences that are read right. The "held" half was
// written by someone who writes no phrasings, and nobody read it before it was run. Both halves are read by now, so they
// guard what works, and don't measure new phrasings.
type firstCall struct {
	Text string `json:"text"`
	Kind string `json:"kind"`
	At   string `json:"at"` // "start", or what the agent just asked
	Half string `json:"half"`
}

const (
	notYes  = "not_yes"
	nothing = "nothing" // not a yes either, and it starts no task and doesn't end the call
)

// The intents that are right for each kind. At "Is there anything else?", a no, thanks and a goodbye all end the call.
var firstCallIntents = map[string][]string{
	"start_book":   {"book_visit"},
	"start_move":   {"move_visit"},
	"start_cancel": {"cancel_visit"},
	"yes_confirm":  {affirm},
	"yes_offer":    {affirm},
	"done":         {deny, thanks, goodbye},
	"goodbye":      {goodbye},
	"stop":         {stopTask},
	notYes:         nil,
	nothing:        nil,
}

func readFirstCalls(t *testing.T) []firstCall {
	t.Helper()
	data, err := os.ReadFile("testdata/first-calls.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []firstCall
	if err := json.Unmarshal(data, &rows, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if _, ok := firstCallIntents[row.Kind]; !ok || row.Half != "tuned" && row.Half != "held" {
			t.Fatalf("unknown kind or half: %+v", row)
		}
	}
	return rows
}

// dentalConfirms are the turns where a yes books, moves or cancels.
func dentalConfirms() []spec.Turn {
	turn := func(flow string, slots spec.Values) spec.Turn {
		return spec.Turn{Date: "2026-12-21", Flow: flow, Waiting: spec.WaitingConfirm, Slots: slots}
	}
	return []spec.Turn{
		turn("book_visit", spec.Values{"service": "cleaning", "day": "thursday", "time": "10:00", "name": "Ana Perez"}),
		turn("move_visit", spec.Values{"day": "friday", "time": "14:00", "name": "Maria Lopez"}),
		turn("cancel_visit", spec.Values{"name": "John Carter"}),
	}
}

// turn is the view of the call when the row is said, with the values of an offer.
func (c firstCall) turn(t *testing.T) (turn spec.Turn, offered []any) {
	t.Helper()
	switch c.At {
	case "start":
		return spec.Turn{Date: "2026-12-21"}, nil
	case "Is there anything else I can help you with?":
		return spec.Turn{Date: "2026-12-21", Waiting: spec.WaitingCompleted}, nil
	case "Shall I book it?":
		return dentalConfirms()[0], nil
	case "Shall I move your visit to Friday at two?":
		return dentalConfirms()[1], nil
	case "Shall I cancel it?":
		return dentalConfirms()[2], nil
	case "Ten is taken. I have eleven thirty that morning. Would that work?":
		return dentalOffer("tuesday", "10:00"), []any{"tuesday", "11:30"}
	case "Tuesday at three is taken. I have Wednesday at four. Would that work for you?":
		return dentalOffer("tuesday", "15:00"), []any{"wednesday", "16:00"}
	}
	t.Fatalf("%q: don't know the question %q", c.Text, c.At)
	return spec.Turn{}, nil
}

func dentalOffer(day, time string) spec.Turn {
	return spec.Turn{Date: "2026-12-21", Flow: "book_visit", Waiting: spec.WaitingOffer,
		Slots: spec.Values{"service": "checkup", "day": day, "time": time}}
}

// understood says that a reading has an intent of the row's kind. Naming what was offered is a yes to the state machine too.
func (c firstCall) understood(r spec.Reading, offered []any) bool {
	return has(r.Intents, firstCallIntents[c.Kind]...) ||
		len(offered) > 0 && len(r.Values) > 0 && !slices.ContainsFunc(r.Values, func(v spec.ValueReading) bool {
			return v.Problem != nil || !slices.Contains(offered, v.Value)
		}) && only(r.Intents, inform)
}

func dentalReader(t *testing.T) *Reader {
	t.Helper()
	g, err := readGraph(dentalGraph)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(g, dentalMatcher(t))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestModelNLU124_FirstCalls(t *testing.T) {
	// What the matcher misses goes to the live LLM. One held sentence is since the phrasings for "postpone" and for near misses.
	// The other two are since the thresholds come from cross-validation, which gave a higher one, and since the features of the
	// words. A phrasing made for them would leave nothing to measure with.
	most := map[string]int{"tuned": 1, "held": 2}
	r := dentalReader(t)
	right, all := map[string]int{}, map[string]int{}
	for _, row := range readFirstCalls(t) {
		if row.Kind == notYes || row.Kind == nothing {
			continue
		}
		turn, offered := row.turn(t)
		got, err := r.Read(t.Context(), typed(row.Text, true), turn)
		if err != nil {
			t.Fatal(err)
		}
		all[row.Half]++
		if row.understood(got, offered) {
			right[row.Half]++
			continue
		}
		t.Logf("%s, %s, %q: got %+v", row.Half, row.Kind, row.Text, got.Intents)
	}
	for _, half := range []string{"tuned", "held"} {
		t.Logf("%s: %d of %d understood", half, right[half], all[half])
		if misses := all[half] - right[half]; misses > most[half] {
			t.Errorf("%d %s sentences aren't understood", misses, half)
		}
		if all[half] == 0 {
			t.Errorf("no %s sentences to read", half)
		}
	}
}

func TestModelNLU125_NotAYes(t *testing.T) {
	r := dentalReader(t)
	rows := 0
	for _, row := range readFirstCalls(t) {
		turns := dentalConfirms()
		switch row.Kind {
		case notYes:
		case nothing:
			turn, _ := row.turn(t)
			turns = []spec.Turn{turn}
		default:
			continue
		}
		rows++
		for _, turn := range turns {
			got, err := r.Read(t.Context(), typed(row.Text, true), turn)
			if err != nil {
				t.Fatal(err)
			}
			if has(got.Intents, affirm) && !r.fresh(turn, got.Values) { // "yes, book it for 3" asks for another time
				t.Errorf("%s, %q is a yes at %s %s", row.Half, row.Text, turn.Waiting, turn.Flow)
			}
			if row.Kind == nothing && has(got.Intents, startsOrEnds(turn)...) {
				t.Errorf("%s, %q starts a task or ends the call at %s %s: %+v", row.Half, row.Text, turn.Waiting, turn.Flow, got.Intents)
			}
		}
	}
	t.Logf("%d sentences that aren't a yes", rows)
	if rows == 0 {
		t.Error("no sentences to read")
	}
}

// startsOrEnds are the intents that start another task at a turn, or end the call.
func startsOrEnds(turn spec.Turn) []string {
	ids := []string{goodbye}
	if turn.Waiting == spec.WaitingCompleted {
		ids = append(ids, firstCallIntents["done"]...)
	}
	for _, flow := range []string{"book_visit", "move_visit", "cancel_visit", "find_opening"} {
		if flow != turn.Flow {
			ids = append(ids, flow)
		}
	}
	return ids
}
