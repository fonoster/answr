package compiler

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/spec"
)

// When all that is recorded is wrong, a paid run asks from the start, and one without --paid names the files.
func TestCMP017_AsksAgainWhenAllThatIsRecordedIsWrong(t *testing.T) {
	a, dir := readAgent(t, dental), t.TempDir()
	_, answers := recorded(t, dental)
	wrong := slices.Repeat([]string{strings.Replace(answers[0], `"common.give_up":`, `"common.gave_up":`, 1)}, 1+maxRepairs)
	compile := func(max float64, answers ...string) (int, error) {
		l := &LLM{Model: "test/one", Dir: dir, Price: Price{Output: 10}, MaxCost: max}
		ask := &inOrder{answers: answers}
		if answers != nil {
			l.Ask = ask
		}
		_, err := Write(t.Context(), a, l)
		return len(ask.asked), err
	}
	if n, err := compile(50, wrong...); !errors.Is(err, ErrStillWrong) || n != 5 {
		t.Fatalf("the first run: %v after %d questions", err, n)
	}
	_, err := compile(0)
	if !errors.Is(err, ErrStillWrong) || !strings.Contains(err.Error(), "delete these files of "+dir+": draft.json, draft.repair.1.json, ") ||
		!strings.Contains(err.Error(), "draft.repair.4.json") {
		t.Errorf("without --paid: got %v", err)
	}
	if n, err := compile(0.01, wrong...); !errors.Is(err, ErrOverLimit) || n != 0 {
		t.Errorf("over the limit: %v after %d questions", err, n)
	}
	if n, err := compile(50, wrong...); !errors.Is(err, ErrStillWrong) || n != 5 {
		t.Errorf("wrong again: %v after %d questions", err, n)
	}
	if n, err := compile(50, answers...); err != nil || n != len(answers) {
		t.Errorf("right at last: %v after %d questions", err, n)
	}
	if _, err := compile(0); err != nil {
		t.Errorf("from what was recorded: %v", err)
	}
}

func TestCMP018_HalfAFileIsNotThere(t *testing.T) {
	a, dir := readAgent(t, dental), t.TempDir()
	_, answers := recorded(t, dental)
	good, err := Write(t.Context(), a, &LLM{Model: "test/one", Ask: &inOrder{answers: answers}, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	draft := filepath.Join(dir, "draft.json")
	data, err := os.ReadFile(draft)
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{0, len(data) / 2} {
		if err := os.WriteFile(draft, data[:size], 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Write(t.Context(), a, &LLM{Model: "test/one", Dir: dir}); !errors.Is(err, ErrNotRecorded) || !strings.Contains(err.Error(), "half a file") {
			t.Errorf("%d bytes, without --paid: got %v", size, err)
		}
		ask := &inOrder{answers: answers[:1]}
		got, err := Write(t.Context(), a, &LLM{Model: "test/one", Ask: ask, Dir: dir})
		if err != nil || len(ask.asked) != 1 || !reflect.DeepEqual(got, good) {
			t.Errorf("%d bytes: %v after %d questions", size, err, len(ask.asked))
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".answr-*")); len(left) > 0 {
		t.Errorf("it left %v", left)
	}
}

func TestCMP019_NothingIsAskedThatCannotBeKept(t *testing.T) {
	a := readAgent(t, dental)
	_, answers := recorded(t, dental)
	blocked := filepath.Join(t.TempDir(), "recorded") // a file, where the directory should be
	if err := os.WriteFile(blocked, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ask := &inOrder{answers: answers}
	if _, err := Write(t.Context(), a, &LLM{Model: "test/one", Ask: ask, Dir: filepath.Join(blocked, "x")}); err == nil || len(ask.asked) != 0 {
		t.Errorf("an answer: got %v after %d questions", err, len(ask.asked))
	}
	graph, err := os.ReadFile(filepath.Join(dental, "graph.json"))
	if err != nil {
		t.Fatal(err)
	}
	voice := new(sound)
	v := &Voice{Name: "deepgram/aura-2-thalia-en", TTS: voice, Dir: filepath.Join(blocked, "x"), Price: 30, MaxCost: 5}
	if err := v.Record(t.Context(), &Source{Files: map[string][]byte{GraphPath: graph}}); err == nil || len(voice.texts) != 0 {
		t.Errorf("a recording: got %v after %d texts", err, len(voice.texts))
	}
}

// The graph has the values that the agent file allows, also inside a list, whatever the LLM wrote. The graph that we keep by
// hand has the same ones.
func TestCMP020_TheEnumsOfAnswersComeFromTheAgentFile(t *testing.T) {
	a := readAgent(t, dental)
	tools, problems := toolsOf(a, map[string]map[string]map[string]spec.Field{
		"first_opening": {"found": {"first_time": {Slot: "time", Enum: []any{"noon"}}}},
	})
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	data, err := os.ReadFile(filepath.Join(dental, "graph.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := spec.ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		for _, o := range tool.Value.Outcomes {
			kept, _ := g.Tools[tool.Name].Outcomes.Get(o.Name)
			if !reflect.DeepEqual(kept.Fields, o.Value.Fields) {
				t.Errorf("%s %s: graph.json has %v, and the agent file gives %v", tool.Name, o.Name, kept.Fields, o.Value.Fields)
			}
		}
	}

	var list spec.Schema
	if err := json.Unmarshal([]byte(`{"type": "array", "items": {"type": "object", "properties": {
		"day": {"enum": ["monday", null, 2]}, "time": {"type": "string"}}}}`), &list); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(withEnums(sameName("times", list), list), json.Deterministic(true))
	if want := `{"each":{"day":{"slot":"day","enum":["monday",2]},"time":"time"}}`; err != nil || string(got) != want {
		t.Errorf("got %s, %v", got, err)
	}
}
