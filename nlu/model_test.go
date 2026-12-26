package nlu

import (
	"bytes"
	"cmp"
	"encoding/json/v2"
	"math"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/fonoster/answr/nlu/internal/modeltest"
	"github.com/fonoster/answr/nlu/lang"
	"github.com/fonoster/answr/nlu/onnx"
	"github.com/fonoster/answr/spec"
)

// These tests run the real model, only with ANSWR_MODEL_TESTS=1.

const (
	confidenceTolerance = 0.01
	similarityTolerance = 0.005
)

func openModel(t *testing.T) *onnx.Embedder {
	t.Helper()
	model, tokenizer, library := modeltest.Files(t)
	e, err := onnx.Open(onnx.Config{Model: model, Tokenizer: tokenizer, Library: library})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	})
	return e
}

// addedSince are the phrasings that came after the reference was made. It is only for training on the same phrasings.
var addedSince = []string{
	"ok can i book it then",
	"i'll take it",
	"do you have an opening on tuesday",
	"do you have an opening tuesday morning",
	"i need to see a dentist",
	"okay i'll take that one",
	"i need to postpone my appointment",
	"i'd like to push back my visit",
	"can i put off my cleaning",
	"why was my appointment canceled",
	"is there a cancellation fee",
	"who canceled my visit",
	"do you charge people who cancel",
	"can i bring my dog",
	"my dad can't make it on monday he needs his appointment cancelled",
	"my mom has a visit tomorrow and she needs to cancel",
	"my mom has a checkup on monday and needs a different day",
	"my dad needs his cleaning moved to thursday",
	"cancel that",
	"no cancel that",
	"actually cancel that",
}

func referenceExamples(t *testing.T) Examples {
	x := dentalExamples(t)
	added := func(text string) bool { return slices.Contains(addedSince, text) }
	for intent, p := range x {
		x[intent] = Phrasings{Train: slices.DeleteFunc(p.Train, added), Check: slices.DeleteFunc(p.Check, added)}
	}
	return x
}

// The reference is of a classifier that had only the vectors of the model, so this one is without the features of the words.
func TestModelMatchesTheReference(t *testing.T) {
	const maxOtherIntents = 3
	e, x, want, second := openModel(t), referenceExamples(t), readReference(t), readSecond(t)

	var h *Head
	var first []byte
	for range 2 {
		var err error
		if h, _, err = learn(t.Context(), e, x, 0); err != nil {
			t.Fatal(err)
		}
		data, err := h.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = data
		} else if !bytes.Equal(data, first) {
			t.Error("training again gives other bytes")
		}
	}
	type difference struct {
		text                   string
		confidence, similarity float64
	}
	var differences []difference
	otherIntents := 0
	for i, row := range want.Rows {
		clean := Clean(row.Text)
		if clean != row.Clean {
			t.Errorf("Clean(%q)\n got %q\nwant %q", row.Text, clean, row.Clean)
		}
		v, err := embed(t.Context(), e, clean)
		if err != nil {
			t.Fatal(err)
		}
		got := h.best(v, nil)
		if got.intent != row.Intent {
			t.Logf("%q: got %s with %.5f, want %s with %.5f", row.Text, got.intent, got.confidence, row.Intent, row.Confidence)
			switch agree(got.intent, candidate{row.Intent, row.Confidence}, second[i]) {
			case tied:
				t.Logf("  its second intent is %.5f behind", row.Confidence-second[i].Confidence)
			case unsure:
				otherIntents++
			default:
				t.Error("another intent, and the reference is sure")
			}
			continue
		}
		differences = append(differences, difference{row.Text,
			math.Abs(got.confidence - row.Confidence), math.Abs(got.similarity - row.Similarity)})
	}
	if otherIntents > maxOtherIntents {
		t.Errorf("%d unsure rows have another intent, and the limit is %d", otherIntents, maxOtherIntents)
	}
	t.Logf("%d of %d rows have another intent", len(want.Rows)-len(differences), len(want.Rows))

	for _, c := range []struct {
		name      string
		of        func(difference) float64
		tolerance float64
	}{
		{"confidence", func(d difference) float64 { return d.confidence }, confidenceTolerance},
		{"similarity", func(d difference) float64 { return d.similarity }, similarityTolerance},
	} {
		slices.SortFunc(differences, func(a, b difference) int { return cmp.Compare(c.of(b), c.of(a)) })
		t.Logf("the largest differences in %s:", c.name)
		for _, d := range differences[:10] {
			t.Logf("  %.5f %q", c.of(d), d.text)
		}
		if largest := c.of(differences[0]); largest > c.tolerance {
			t.Errorf("%s differs by %.5f, and the limit is %v", c.name, largest, c.tolerance)
		}
	}
}

func TestModelConcurrent(t *testing.T) {
	e, x := openModel(t), dentalExamples(t)
	// A few phrasings are enough here, and training on all of them is slow with the race detector.
	for intent, p := range x {
		x[intent] = Phrasings{Train: p.Train[:min(3, len(p.Train))]}
	}
	h, err := Train(t.Context(), e, x)
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewMatcher(h, e)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string // some of each language
	for i, row := range readReference(t).Rows {
		if i%4 == 0 {
			texts = append(texts, row.Text)
		}
	}
	want := make([]Match, len(texts))
	for i, text := range texts {
		if want[i], err = m.Match(t.Context(), text); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for n := range texts {
				i := (n + g*len(texts)/8) % len(texts) // each one starts at another sentence
				got, err := m.Match(t.Context(), texts[i])
				if err != nil {
					t.Error(err)
				} else if got != want[i] {
					t.Errorf("%q: got %+v, want %+v", texts[i], got, want[i])
				}
			}
		})
	}
	wg.Wait()
}

// Four of the 76 sentences were recorded with another classifier, and are read in another way now. Their calls still go well:
// TestModelCompile plays them.
func TestModelDental(t *testing.T) { checkDental(t, dentalMatcher(t), 2) }

// A name that is heard only because it was asked for needs the matcher. This measures how many names that loses, and how
// many other replies still pass for names.
func TestModelNames(t *testing.T) {
	const maxLost = 5 // of 100 names. With more, callers would be asked again and again
	data, err := os.ReadFile("testdata/names.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Names   []string `json:"names"`
		Replies []string `json:"replies"`
	}
	if err := json.Unmarshal(data, &file, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	phrasings := map[string]bool{}
	for _, p := range dentalExamples(t) {
		for _, text := range slices.Concat(p.Train, p.Check) {
			phrasings[Clean(text)] = true
		}
	}
	g, err := readGraph(dentalGraph)
	if err != nil {
		t.Fatal(err)
	}
	m := dentalMatcher(t)
	r, err := NewReader(g, m)
	if err != nil {
		t.Fatal(err)
	}
	turn := spec.Turn{Date: "2026-12-21", Flow: "book_visit", Waiting: spec.WaitingSlot, Slot: "name"}
	// heard counts the texts where Hear finds a name, and lists those whose name counts and those whose name doesn't.
	heard := func(texts []string) (found int, counts, dropped []string) {
		for _, text := range texts {
			if phrasings[Clean(text)] {
				t.Errorf("%q is a phrasing", text)
			}
			if _, ok := r.lang.Hear(text, g.Entities["person_name"], lang.Hint{Expected: true, Things: r.things}); !ok {
				continue
			}
			found++
			got, err := r.Read(t.Context(), typed(text, true), turn)
			if err != nil {
				t.Fatal(err)
			}
			if slices.ContainsFunc(got.Values, func(v spec.ValueReading) bool { return v.Entity == "person_name" }) {
				counts = append(counts, text)
			} else {
				dropped = append(dropped, text)
			}
		}
		return found, counts, dropped
	}
	found, _, lost := heard(file.Names)
	t.Logf("%d names, Hear finds %d, and the matcher loses %d: %q", len(file.Names), found, len(lost), lost)
	if len(lost)*100 > maxLost*found {
		t.Errorf("more than %d in 100 names are lost", maxLost)
	}
	found, taken, _ := heard(file.Replies)
	t.Logf("%d other replies, Hear finds a name in %d, and %d still count: %q", len(file.Replies), found, len(taken), taken)
}

func dentalMatcher(t *testing.T) *Matcher {
	t.Helper()
	e := openModel(t)
	h, err := Train(t.Context(), e, dentalExamples(t))
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewMatcher(h, e)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Callers who only name what they want start it. The same words in the middle of another task don't lose that task.
func TestModelNamesOfTasks(t *testing.T) {
	e := Remember(openModel(t))
	for agent, c := range map[string]struct {
		open     string            // the task
		starts   map[string]string // with nothing open, by sentence
		stays    []string          // with the task open
		switches map[string]string // to the task, by the one that is open
	}{
		"dental": {"cancel_visit",
			map[string]string{"Booking.": "book_visit", "Um, booking.": "book_visit", "Appointment.": "book_visit", "An appointment, please.": "book_visit",
				"To book.": "book_visit", "Cancel.": "cancel_visit", "Cancel my visit.": "cancel_visit", "Who canceled my appointment?": "", "Reschedule.": "move_visit", "Openings?": "find_opening", "Mr. Booker.": ""},
			[]string{"Booking.", "Appointment.", "My appointment.", "What appointment?", "The appointment.", "Mr. Booker."},
			map[string]string{"book_visit": "Cancel."}},
		"orders": {"cancel_order",
			map[string]string{"Return.": "start_return", "Tracking.": "order_status", "Cancel.": "cancel_order", "My order.": "order_status"},
			[]string{"My order.", "The order.", "What order?"},
			map[string]string{"start_return": "Cancel."}},
		"hotel": {"cancel_reservation",
			map[string]string{"Reserva.": "book_room", "Reservación.": "book_room", "Una reserva, por favor.": "book_room", "Cancelar.": "cancel_reservation"},
			[]string{"Reserva.", "La reserva.", "Habitación.", "Mi reserva.", "¿Qué reserva?"},
			map[string]string{"book_room": "Cancelar."}},
	} {
		t.Run(agent, func(t *testing.T) {
			data, err := os.ReadFile("../examples/" + agent + "/nlu/examples.json")
			if err != nil {
				t.Fatal(err)
			}
			x, err := ReadExamples(data)
			if err != nil {
				t.Fatal(err)
			}
			g, err := readGraph("../examples/" + agent + "/graph.json")
			if err != nil {
				t.Fatal(err)
			}
			h, learned, err := Learn(t.Context(), e, x)
			if err != nil {
				t.Fatal(err)
			}
			tested, err := h.Test(t.Context(), e, x)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("thresholds %v and %v. Learned: %+v. Tested: %+v", h.minConfidence, h.minSimilarity, ScoreOf(learned), ScoreOf(tested))
			m, err := NewMatcher(h, e)
			if err != nil {
				t.Fatal(err)
			}
			r, err := NewReader(g, m)
			if err != nil {
				t.Fatal(err)
			}
			task := func(text string, turn spec.Turn) string {
				turn.Date = "2026-12-21"
				got, err := r.Read(t.Context(), typed(text, true), turn)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("%q, with %q open: %+v", text, turn.Flow, got.Intents)
				for _, i := range got.Intents {
					if g.Intents[i.ID].Kind == spec.KindFlow {
						return i.ID
					}
				}
				return ""
			}
			for text, want := range c.starts {
				if got := task(text, spec.Turn{}); got != want {
					t.Errorf("%q starts %q, not %q", text, got, want)
				}
			}
			for _, text := range c.stays {
				for _, turn := range []spec.Turn{{Flow: c.open, Waiting: spec.WaitingSlot, Slot: "name"}, {Flow: c.open, Waiting: spec.WaitingConfirm}} {
					if got := task(text, turn); got != "" && got != c.open {
						t.Errorf("%q switches from %s to %s", text, c.open, got)
					}
				}
			}
			for open, says := range c.switches {
				if got := task(says, spec.Turn{Flow: open, Waiting: spec.WaitingConfirm}); got != c.open {
					t.Errorf("%q, in the middle of %s, is %q", says, open, got)
				}
			}
		})
	}
}
