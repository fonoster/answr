package compiler

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/spec"
)

const dental = "../examples/dental"

func readAgent(t *testing.T, dir string) *spec.Agent {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "agent.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := spec.ParseAgent(data)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// inOrder gives its answers one after the other.
type inOrder struct {
	answers []string
	asked   []providers.Request
	used    providers.Usage // of each answer. {10, 1} when there is none
}

func (l *inOrder) Complete(_ context.Context, r providers.Request) (providers.Completion, error) {
	l.asked = append(l.asked, r)
	if len(l.answers) == 0 {
		return providers.Completion{}, errors.New("no answer is left")
	}
	text := l.answers[0]
	l.answers = l.answers[1:]
	return providers.Completion{Text: text, Usage: cmp.Or(l.used, providers.Usage{InputTokens: 10, OutputTokens: 1})}, nil
}

// recorded are the answers of an agent, in the order in which they are asked for.
func recorded(t *testing.T, dir string) (paths, answers []string) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "recorded", "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no recorded answers in %s: %v", dir, err)
	}
	// Mend asks for its own, and Write never does.
	paths = slices.DeleteFunc(paths, func(path string) bool { return strings.HasPrefix(filepath.Base(path), "mend.") })
	slices.SortFunc(paths, func(a, b string) int { return cmp.Compare(order(a), order(b)) })
	for _, path := range paths {
		r, err := readRecord(path)
		if err != nil {
			t.Fatal(err)
		}
		answers = append(answers, string(r.Answer))
	}
	return paths, answers
}

// order puts the draft before its design. The names of the others are in order.
func order(path string) string { return strings.Replace(filepath.Base(path), "design", "drafu", 1) }

// With ANSWR_REKEY=1 the answers of every agent are kept and count for the prompts as they are now. It is for the answers
// that we wrote or edited by hand: what a real LLM would say to a changed prompt has to be asked.
func TestCMP001_RecordedAnswers(t *testing.T) {
	agents, err := filepath.Glob("../examples/*/recorded")
	if err != nil || len(agents) == 0 {
		t.Fatalf("no agents: %v", err)
	}
	for _, path := range agents {
		dir := filepath.Dir(path)
		t.Run(filepath.Base(dir), func(t *testing.T) {
			a := readAgent(t, dir)
			if os.Getenv("ANSWR_REKEY") == "1" {
				paths, answers := recorded(t, dir)
				l := &LLM{Model: a.Build.LLM, Ask: &inOrder{answers: answers}, Dir: t.TempDir()}
				if _, err := Write(t.Context(), a, l); err != nil {
					t.Fatal(err)
				}
				for _, path := range paths {
					data, err := os.ReadFile(filepath.Join(l.Dir, filepath.Base(path)))
					if err != nil {
						t.Fatalf("an answer that nothing asks for: %v", err)
					}
					if err := os.WriteFile(path, data, 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			s, err := Write(t.Context(), a, &LLM{Model: a.Build.LLM, Dir: path})
			if err != nil {
				t.Fatalf("%v\nAfter a change to a prompt: ANSWR_REKEY=1 go test -run TestCMP001 ./compiler", err)
			}
			if _, err := Read(s.Files); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestCMP002_AsksOnlyForWhatChanged(t *testing.T) {
	a := readAgent(t, dental)
	_, answers := recorded(t, dental)
	ask := &inOrder{answers: answers}
	l := &LLM{Model: "test/one", Ask: ask, Dir: t.TempDir()}
	first, err := Write(t.Context(), a, l)
	if err != nil || l.Asked != len(answers) || l.Used != (providers.Usage{InputTokens: 10 * l.Asked, OutputTokens: l.Asked}) {
		t.Fatalf("got %+v and %v", l, err)
	}
	for _, r := range ask.asked {
		if all := r.System + r.Messages[0].Text; !strings.Contains(all, "Bright Smile") || strings.Contains(all, "Safia Bennett") {
			t.Errorf("a prompt without the agent, or with its evals: %s", all)
		}
	}
	a.Evals = spec.Evals{}
	again, err := Write(t.Context(), a, &LLM{Model: "test/one", Dir: l.Dir})
	if err != nil || string(again.Files[GraphPath]) != string(first.Files[GraphPath]) {
		t.Errorf("the same agent: %v", err)
	}
	if _, err := Write(t.Context(), a, &LLM{Model: "test/two", Dir: l.Dir}); !errors.Is(err, ErrNotRecorded) {
		t.Errorf("another model: got %v", err)
	}
	a.SystemPrompt += "Closed on Friday."
	if _, err := Write(t.Context(), a, &LLM{Model: "test/one", Dir: l.Dir}); !errors.Is(err, ErrNotRecorded) {
		t.Errorf("another prompt: got %v", err)
	}
}

// A wrong answer goes back to the LLM with what is wrong, and a right one after it gives the usual bundle.
func TestCMP003_RepairsAWrongAnswer(t *testing.T) {
	a := readAgent(t, dental)
	_, answers := recorded(t, dental)
	draft, hours := answers[0], answers[2]
	good, err := Write(t.Context(), a, &LLM{Model: a.Build.LLM, Dir: filepath.Join(dental, "recorded")})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name         string
		step         int // which answer is wrong
		from, to     string
		want, isLeft string // what the LLM is told
	}{
		{"no JSON", 0, draft, "I can't do that.", "isn't one JSON object", "I can't do that."},
		{"cut off", 0, draft, draft[:len(draft)/2], "isn't one JSON object", "weekday"},
		{"a key nobody knows", 0, `"entities"`, `"notes": 1, "entities"`, "notes", ""},
		{"a key of the wrong type", 0, `"minWords": 2`, `"minWords": "two"`, "/entities/person_name/minWords", ""},
		{"a line that isn't there", 0, `"common.give_up":`, `"common.gave_up":`, `there is no line "common.give_up"`, ""},
		{"an outcome without a reply", 0, `"full": {`, `"fool": {`, `the outcome "full" of check_availability has no branch`, ""},
		{"a value too early", 0, "Sure! Would you", "For {time}, would you", "{time}, which isn't known here", ""},
		{"a field that no tool gives", 0, `"first_time": "time"`, `"last_time": "time"`, "/fields/first_opening/found/last_time", ""},
		{"a field without a slot", 0, `"first_time": "time"`, ``, `there is no slot "first_time"`, ""},
		{"an intent of the program", 0, `"parking": {`, `"repeat": {`, "/intents/repeat", ""},
		{"a line of the agent file", 0, `"common.give_up":`, `"greeting":`, "/lines/greeting", ""},
		{"a type nobody can hear", 0, `"type": "person_name"`, `"type": "phone"`, `can't hear the type "phone"`, ""},
		{"a value the tool doesn't take", 0, `"friday": {`, `"sunday": {`, `can be "sunday", and check_availability doesn't take it`, ""},
		{"a value that is missing", 0, `"friday": {`, `"sunday": {`, `takes "friday"`, ""},
		{"no sentences for an intent", 2, `"address": [`, `"adress": [`, `0 sentences for the intent "address"`, ""},
		{"sentences that aren't a list", 2, hours, `{"address": "where are you"}`, "address", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			wrong := strings.Replace(answers[c.step], c.from, c.to, 1)
			if wrong == answers[c.step] {
				t.Fatal("nothing to replace")
			}
			ask := &inOrder{answers: slices.Insert(slices.Clone(answers), c.step, wrong)}
			l := &LLM{Model: "test/one", Ask: ask, Dir: t.TempDir()}
			got, err := Write(t.Context(), a, l)
			if err != nil {
				t.Fatal(err)
			}
			if told := ask.asked[c.step+1].Messages[0].Text; !strings.Contains(told, c.want) || !strings.Contains(told, c.isLeft) {
				t.Errorf("the LLM wasn't told %q: ...%s", c.want, told[max(0, len(told)-600):])
			}
			if !reflect.DeepEqual(got, good) {
				t.Error("the repaired source isn't the good one")
			}
			// The wrong answer and its repair are recorded too.
			if again, err := Write(t.Context(), a, &LLM{Model: "test/one", Dir: l.Dir}); err != nil || !reflect.DeepEqual(again, good) {
				t.Errorf("from what was recorded: %v", err)
			}
			// An LLM that never gets it right is stopped.
			ask = &inOrder{answers: append(slices.Clone(answers[:c.step]), slices.Repeat([]string{wrong}, 9)...)}
			got, err = Write(t.Context(), a, &LLM{Model: "test/one", Ask: ask, Dir: t.TempDir()})
			if got != nil || !errors.Is(err, ErrStillWrong) || len(ask.asked) != c.step+1+maxRepairs {
				t.Errorf("got %v after %d questions", err, len(ask.asked))
			}
		})
	}
}

func TestCMP007_WhatTheAgentFileAsksFor(t *testing.T) {
	_, answers := recorded(t, dental)
	for _, c := range []struct {
		name   string
		change func(*spec.Agent)
		want   string
		asked  int
	}{
		{"a tool nobody calls", func(a *spec.Agent) {
			a.Tools = append(a.Tools, spec.AgentTool{Name: "send_text", Description: "Send a text.", Effect: spec.EffectWrite,
				Parameters: spec.Schema{"type": "object"}, Outcomes: spec.Ordered[spec.AgentOutcome]{{Name: "sent"}}})
		}, `no flow calls the tool "send_text"`, 1 + maxRepairs},
		{"a language nobody can hear", func(a *spec.Agent) { a.Language = "fr-FR" }, "fr-FR", 0},
		{"a time zone that isn't one", func(a *spec.Agent) { a.Timezone = "Mars/Base" }, "time zone", 0},
	} {
		a := readAgent(t, dental)
		c.change(a)
		ask := &inOrder{answers: slices.Repeat(answers[:1], 9)}
		_, err := Write(t.Context(), a, &LLM{Model: "test/one", Ask: ask, Dir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), c.want) || len(ask.asked) != c.asked {
			t.Errorf("%s: got %v after %d questions", c.name, err, len(ask.asked))
		}
	}
}

// Whatever one thing an answer leaves out, the graph is refused or still complete. It never stops the compiler.
func TestCMP006_AnythingCanBeMissing(t *testing.T) {
	a := readAgent(t, dental)
	_, answers := recorded(t, dental)
	refused, kept := 0, map[string]bool{}
	var leaveOut func(at string, node any, whole func() any)
	leaveOut = func(at string, node any, whole func() any) {
		try := func(path string) {
			data, err := json.Marshal(whole(), json.Deterministic(true))
			if err != nil {
				t.Fatal(err)
			}
			graph, err := assemble(a, data)
			if err != nil {
				refused++
				return
			}
			if _, err := spec.ParseGraph(graph); err != nil {
				t.Errorf("without %s: %v", path, err)
			}
			kept[path] = true
		}
		switch node := node.(type) {
		case map[string]any:
			for _, key := range slices.Sorted(maps.Keys(node)) {
				value := node[key]
				delete(node, key)
				try(at + "/" + key)
				node[key] = value
				leaveOut(at+"/"+key, value, whole)
			}
		case []any:
			for i, value := range node {
				node[i] = nil
				try(fmt.Sprint(at, "/", i))
				node[i] = value
				leaveOut(fmt.Sprint(at, "/", i), value, whole)
			}
		}
	}
	var doc any
	if err := json.Unmarshal([]byte(answers[0]), &doc); err != nil {
		t.Fatal(err)
	}
	leaveOut("", doc, func() any { return doc })
	for path := range kept {
		if strings.HasPrefix(path, "/lines/") || strings.Count(path, "/") == 1 || strings.HasSuffix(path, "/then") || strings.HasSuffix(path, "/ask") {
			t.Errorf("without %s the graph can't be complete, and it was taken", path)
		}
	}
	if refused < 300 {
		t.Errorf("only %d were refused, and %d taken", refused, len(kept))
	}
}

func TestCMP004_Phrasings(t *testing.T) {
	said := map[string][]string{
		"a": {"one", "One!", "both", "two", "three", "four", "five", "?"},
		"b": {"six", "seven", "eight", "nine", "ten", "both"},
	}
	x, err := examples(said)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(x, json.Deterministic(true))
	if want := `{"a":{"train":["one","two","three","four"],"check":["five"]},"b":{"train":["six","seven","eight","nine"],"check":["ten"]}}`; string(got) != want {
		t.Errorf("got %s", got)
	}
	said["b"] = said["b"][1:]
	if _, err := examples(said); err == nil || !strings.Contains(err.Error(), `4 sentences for the intent "b"`) {
		t.Errorf("got %v", err)
	}
}

func TestObjectIn(t *testing.T) {
	for text, want := range map[string]string{
		"```json\n{\"a\": 1}\n```": `{"a": 1}`, `{"a":{}}`: `{"a":{}}`, "sorry": "", `{"a":`: "", "}{": "", `{"a":}`: "",
	} {
		if got := string(objectIn(text)); got != want {
			t.Errorf("%q: got %q", text, got)
		}
	}
}

// The recorded draft is from before common.all_right. This test adds the line itself.
func TestCMP029_HowOftenMoreHelpIsOffered(t *testing.T) {
	a := readAgent(t, "../examples/dental")
	r, err := readRecord("../examples/dental/recorded/draft.json")
	if err != nil {
		t.Fatal(err)
	}
	completed := func(answer []byte) spec.Completed {
		t.Helper()
		graph, err := assemble(a, answer)
		if err != nil {
			t.Fatal(err)
		}
		g, err := spec.ParseGraph(graph)
		if err != nil {
			t.Fatal(err)
		}
		return g.Completed
	}
	if c := completed(r.Answer); c.After != nil || c.Unasked != nil {
		t.Errorf("a draft without the line: got %+v", c)
	}
	answer, err := jsonpatch.Apply(r.Answer, jsonpatch.Patch{Op: "add", Path: "/lines/common.all_right", Value: map[string]any{
		"text": "Okay.", "ways": []map[string]any{{"text": "All right.", "weight": 1}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if c := completed(answer); c.After == nil || *c.After != (spec.After{Task: 50, Silence: 100}) || c.Times != 1 || c.Unasked["deny"].Then != spec.ThenLive {
		t.Errorf("got %+v", c)
	}
}
