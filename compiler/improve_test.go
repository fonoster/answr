package compiler

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/spec"
)

// kinds is a matching model that knows what our made up sentences are. "parking odd3 ..." sounds like hours to it, and only
// another one with odd3 says that it isn't.
type kinds struct{ asked map[string]bool }

const odds = 8

// meant is what a sentence that code made is.
var meant = map[string]string{}

// code writes a sentence with letters that say nothing, or its words would give its intent away.
func code(meaning string) string {
	text := fmt.Sprintf("%x", sha256.Sum256([]byte(meaning)))[:16]
	meant[text] = meaning
	return text
}

func (kinds) Model() spec.MatchModel {
	return spec.MatchModel{Dimensions: 3 + odds}
}

func (k kinds) Embed(_ context.Context, clean string) ([]float32, error) {
	if k.asked != nil {
		k.asked[clean] = true
	}
	v := make([]float32, 3+odds)
	var n int
	words := strings.Fields(meant[clean])
	if _, err := fmt.Sscanf(words[1], "odd%d", &n); err == nil {
		v[0], v[3+n] = 0.7, float32(math.Sqrt(1-0.7*0.7))
		return v, nil
	}
	v[slices.Index([]string{"hours", "parking", "other"}, words[0])] = 1
	return v, nil
}

func sentences(kind string, n int) (all []string) {
	for i := range n {
		all = append(all, code(fmt.Sprintf("%s number %d", kind, i)))
	}
	return all
}

// weakSource has two intents, and parking is taken for hours in 8 of its sentences.
func weakSource(t *testing.T) *Source {
	t.Helper()
	graph, err := os.ReadFile(dental + "/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	parking := sentences("parking plain", 12)
	for i := range odds {
		parking = append(parking, code(fmt.Sprintf("parking odd%d first", i)))
	}
	x := nlu.Examples{
		"hours":     {Train: sentences("hours plain", 12), Check: []string{code("hours kept for the test")}},
		"parking":   {Train: parking, Check: []string{code("parking kept for the test")}},
		spec.OffMap: {Train: sentences("other plain", 12), Check: []string{code("other kept for the test")}},
	}
	return &Source{Files: map[string][]byte{GraphPath: graph}, Examples: x}
}

// teaches is an answer with sentences for some of the odd ones.
func teaches(odd ...int) string {
	var all []string
	for _, i := range odd {
		for n := range 3 {
			all = append(all, code(fmt.Sprintf("parking odd%d taught %d", i, n)))
		}
	}
	answer, _ := json.Marshal(map[string][]string{"parking": all, "hours": {code("hours plain taught")}, spec.OffMap: {code("other plain taught")}})
	return string(answer)
}

func TestCMP026_WritesMoreForTheWeakIntents(t *testing.T) {
	a := readAgent(t, dental)
	all := []int{0, 1, 2, 3, 4, 5, 6, 7}
	useless := fmt.Sprintf(`{"parking": [%q, %q, %q], "hours": [%q], "off_map": [%q]}`, code("parking plain again"),
		code("parking kept for the test"), code("hours plain number 1"), code("hours plain again"), code("other plain again"))
	for name, c := range map[string]struct {
		answers       []string
		maxCost       float64
		asked, rounds int
		good          bool
		stopped       error
	}{
		"at the target":               {[]string{teaches(all...)}, 0, 1, 1, true, nil},
		"at the target, in two":       {[]string{teaches(0, 1, 2), teaches(all...)}, 0, 2, 2, true, nil},
		"when a round doesn't help":   {[]string{teaches(0, 1, 2), useless}, 0, 2, 1, false, nil},
		"at the limit":                {[]string{teaches(0, 1, 2), teaches(all...)}, 1.3, 1, 1, false, ErrOverLimit},
		"an LLM that is always wrong": {slices.Repeat([]string{`{"parking": []}`}, 5), 0, 5, 0, false, ErrStillWrong},
		"an LLM that fails":           {nil, 0, 1, 0, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			s, ask, dir := weakSource(t), &inOrder{answers: c.answers, used: providers.Usage{InputTokens: 1000, OutputTokens: 9000}}, t.TempDir()
			l := &LLM{Model: "test/one", Ask: ask, Dir: dir}
			if c.maxCost > 0 {
				l.Price, l.MaxCost = Price{Input: 0.01, Output: 20}, c.maxCost
			}
			got, err := Improve(t.Context(), a, l, s, kinds{})
			if err != nil {
				t.Fatal(err)
			}
			if len(ask.asked) != c.asked || got.Rounds != c.rounds || Good(got.Last) != c.good || c.stopped != nil && !errors.Is(got.Stopped, c.stopped) {
				t.Errorf("got %d questions, %d rounds, %+v and then %+v, and %v", len(ask.asked), got.Rounds, got.First, got.Last, got.Stopped)
			}
			if got.First.Total() != got.Last.Total() || got.Rounds > 0 && costOf(got.Last) >= costOf(got.First) || Good(got.First) {
				t.Errorf("it isn't better on the same sentences: %+v and then %+v", got.First, got.Last)
			}
			if got.Rounds == 0 && got.Source != s || len(s.Examples["parking"].Train) != 20 {
				t.Error("nothing helped, and the source changed")
			}
			if text := ask.asked[0].Messages[0].Text; !strings.Contains(text, "parking: 12 of 20 sentences understood") ||
				!strings.Contains(text, code("parking odd0 first")) || !strings.Contains(text, "hours\n") ||
				strings.Contains(text, "Safia Bennett") {
				t.Errorf("asked %s", text[strings.Index(text, "What the small"):])
			}
			if got.Rounds > 0 {
				x, err := nlu.ReadExamples(got.Files[ExamplesPath])
				if err != nil || len(x["parking"].Check) != 1 || len(x["parking"].Train) != len(got.Examples["parking"].Train) {
					t.Errorf("the file has %v, %v", x["parking"], err)
				}
			}
			if c.stopped != nil || c.answers == nil {
				return
			}
			again, err := Improve(t.Context(), a, &LLM{Model: "test/one", Dir: dir}, s, kinds{})
			if err != nil || string(again.Files[ExamplesPath]) != string(got.Files[ExamplesPath]) || again.Stopped != nil {
				t.Errorf("from what is recorded: got %v and %v", again.Stopped, err)
			}
		})
	}
}

// The sentences of the test reach neither the training, nor the thresholds, nor a prompt.
func TestCMP027_NothingReadsTheTest(t *testing.T) {
	a := readAgent(t, dental)
	first, err := Write(t.Context(), a, &LLM{Model: a.Build.LLM, Dir: dental + "/recorded"})
	if err != nil {
		t.Fatal(err)
	}
	secret := map[string]bool{}
	for _, p := range first.Examples {
		for _, text := range p.Check {
			secret[text] = true
		}
	}
	if len(secret) < 400 {
		t.Fatalf("only %d sentences are kept", len(secret))
	}

	// A mend that adds some of them, and drops others, changes nothing in the test.
	kept := first.Examples["parking"].Check
	added, _ := json.Marshal(map[string]any{"sentences": map[string]any{
		"address": map[string][]string{"add": {kept[0], "where do I find you people"}}, "parking": map[string][]string{"drop": kept},
	}})
	ask := &inOrder{answers: []string{string(added), string(added)}}
	mended, err := Mend(t.Context(), a, &LLM{Model: "test/one", Ask: ask, Dir: t.TempDir()}, first, (&scripted{passed: []int{1, 2, 3}}).play)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(mended.Examples["parking"].Check, kept) || slices.Contains(mended.Examples["address"].Train, kept[0]) ||
		!slices.Contains(mended.Examples["address"].Train, "where do I find you people") {
		t.Error("the mend reached the test")
	}
	if Passed(mended.Results) != 3 {
		t.Error("nothing was mended")
	}
	// The first question only. The second would have it from the LLM itself.
	_, rest, _ := strings.Cut(ask.asked[0].Messages[0].Text, "\nThe sentences:\n")
	list, _, _ := strings.Cut(rest, "\n")
	var read map[string][]string
	if err := json.Unmarshal([]byte(list), &read); err != nil || len(read) != len(first.Examples) {
		t.Fatalf("the sentences of %d intents, %v", len(read), err)
	}
	for _, texts := range read {
		for _, text := range texts {
			if secret[text] {
				t.Errorf("the LLM read %q", text)
			}
		}
	}

	s, k := weakSource(t), kinds{map[string]bool{}}
	ask = &inOrder{answers: []string{teaches(0, 1, 2), teaches(3, 4, 5, 6, 7)}}
	got, err := Improve(t.Context(), a, &LLM{Model: "test/one", Ask: ask, Dir: t.TempDir()}, s, k)
	if err != nil {
		t.Fatal(err)
	}
	h, err := nlu.Train(t.Context(), k, got.Examples)
	if err != nil {
		t.Fatal(err)
	}
	for text := range k.asked {
		if strings.Contains(meant[text], "kept for the test") {
			t.Errorf("the matching model read %q", meant[text])
		}
	}
	for _, r := range ask.asked {
		for text, meaning := range meant {
			if strings.Contains(meaning, "kept for the test") && strings.Contains(r.Messages[0].Text, text) {
				t.Errorf("the LLM read %q", meaning)
			}
		}
	}
	if tested, err := h.Test(t.Context(), k, got.Examples); err != nil || nlu.ScoreOf(tested) != (nlu.Score{Right: 3}) {
		t.Errorf("the test gives %+v and %v", tested, err)
	}
}

func TestCMP029_TheNamesOfTheTasks(t *testing.T) {
	a := readAgent(t, dental)
	paths, answers := recorded(t, dental)
	last := len(answers) - 1
	if !strings.HasSuffix(paths[last], "phrase.alone.json") {
		t.Fatalf("the last answer is %s", paths[last])
	}
	taken := "is your office on main" // a sentence of address
	answers[last] = fmt.Sprintf(`{"book_visit": ["booking", "Booking!", %q], "move_visit": ["booking"], "cancel_visit": ["cancellation"], "find_opening": ["openings"]}`, taken)
	ask := &inOrder{answers: slices.Insert(answers, last, `{"book_visit": ["booking"]}`)}
	s, err := Write(t.Context(), a, &LLM{Model: "test/one", Ask: ask, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if told := ask.asked[last+1].Messages[0].Text; !strings.Contains(told, `no names for the task "cancel_visit"`) {
		t.Error("the LLM wasn't told what is missing")
	}
	if got := s.Examples["book_visit"].Alone; !slices.Equal(got, []string{"booking"}) || s.Examples["move_visit"].Alone != nil {
		t.Errorf("got %v and %v", got, s.Examples["move_visit"].Alone)
	}
	files := map[string][]byte{GraphPath: s.Files[GraphPath], ExamplesPath: s.Files[ExamplesPath]}
	files[ExamplesPath] = []byte(strings.Replace(string(files[ExamplesPath]), `"hours": {`, `"hours": {"alone": ["the hours of the week"],`, 1))
	if _, err := Read(files); err == nil || !strings.Contains(err.Error(), "isn't a task") {
		t.Errorf("names of an answer: got %v", err)
	}
}
