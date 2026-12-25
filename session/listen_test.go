package session_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/nlutest"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

const rate = 8000

// TestListen books over audio, with a recognizer that corrects itself, comes late and hears a pause in a sentence.
// Then it replays the call from its notes.
func TestListen(t *testing.T) {
	embedder := halves{nlutest.Embedder(t)}
	b := bundle(t, embedder)
	fakes, runner := dentalTools(t, b, 0)
	guess := new(false)
	heard := []fake.Heard{
		{AtMs: 500, Text: "I want a check", Final: guess},
		{AtMs: 900, Text: "I want a checkup"},
		{AtMs: 1300, Text: "on Friday at nine"}, // before the turn ends
		{AtMs: 4000, Text: "yeah that", Final: guess},
		{AtMs: 4200, Text: "yeah that works", Final: guess},
		{AtMs: 4900, Text: "Yeah, that works."}, // the turn is over
		{AtMs: 7000, Text: "My name is Bob Smith"},
		{AtMs: 9000, Text: "yep"},
	}
	fakes.STT.Set(fake.Behavior[fake.Heard]{Script: heard})
	stream, err := fakes.STT.Listen(t.Context(), providers.Listen{Language: "en-US", Rate: rate})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	s, _ := start(t, load(t, b, embedder, runner), options)

	var said []string
	var turns []spec.Event
	var again int64
	next := func(now int64) {
		t.Helper()
		var r session.Reply
		if r, again, err = s.Next(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		if len(r.Steps) > 0 {
			said, turns = append(said, r.Text()), append(turns, r.Steps[0].Event)
		}
	}
	const step = 100
	for now := int64(step); now <= 11000; now += step {
		if again > 0 && again <= now {
			next(again)
		}
		if err := stream.Write(make([]byte, 2*rate*step/1000)); err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(heard, func(h fake.Heard) bool { return int64(h.AtMs) == now }) {
			w := <-stream.Transcripts()
			if err := s.Listen(t.Context(), notes.Words{Text: w.Text, Start: int64(w.StartMs)}, now); err != nil {
				t.Fatal(err)
			}
			next(now)
		}
	}
	want := []string{
		"Sorry, that time is taken. The closest I have is Friday at ten thirty. Would that work?",
		"What's your first and last name?",
		"So that's a checkup on Friday at ten thirty. The name is Bob Smith. Shall I book it?",
		"You're all set for Friday at ten thirty. If you're new here, please come ten minutes early to fill in a form. Is there anything else I can help you with?",
	}
	if !slices.Equal(said, want) {
		t.Errorf("got\n%s", strings.Join(said, "\n"))
	}
	if booked := requests(fakes, "book_visit"); booked != 1 {
		t.Errorf("booked %d times", booked)
	}

	written, err := json.Marshal(s.Notes())
	if err != nil {
		t.Fatal(err)
	}
	var read []notes.Note
	if err := json.Unmarshal(written, &read, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	var c notes.Call
	var got []spec.Event
	again = 0
	ask := func(now int64) {
		var h *spec.Heard
		if c, h, again = notes.Next(c, now); h != nil {
			got = append(got, *h)
		}
	}
	for _, n := range read {
		if again > 0 && again <= n.At {
			ask(again)
		}
		c = c.With(n)
		ask(n.At)
	}
	if again > 0 {
		ask(again)
	}
	if !reflect.DeepEqual(got, turns) {
		t.Errorf("the replay got\n%+v\nwant\n%+v", got, turns)
	}
}

// halves takes the first words of a sentence for the whole one.
type halves struct{ nlu.Embedder }

func (h halves) Embed(ctx context.Context, clean string) ([]float32, error) {
	for _, whole := range scenario {
		if whole = nlu.Clean(whole); strings.HasPrefix(whole, clean) {
			clean = whole
		}
	}
	return h.Embedder.Embed(ctx, clean)
}

// TestListenFailed keeps spoken words that could not be read, since nobody sends them again.
func TestListenFailed(t *testing.T) {
	embedder := nlutest.Embedder(t)
	b := bundle(t, embedder)
	_, runner := dentalTools(t, b, 0)
	flaky := &flakyEmbedder{Embedder: embedder}
	s, _ := start(t, load(t, b, flaky, runner), options)
	flaky.fails.Store(true)
	if err := s.Listen(t.Context(), notes.Words{Text: scenario[0]}, 1000); !errors.Is(err, session.ErrReading) || len(s.Notes()) != 1 {
		t.Fatalf("got %v and the notes %+v", err, s.Notes())
	}
	if r, _, err := s.Next(t.Context(), 1500); err != nil || !strings.HasPrefix(r.Text(), "Sorry, that time is taken.") {
		t.Errorf("got %q and %v", r.Text(), err)
	}
}
