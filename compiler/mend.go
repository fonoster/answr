package compiler

import (
	"context"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fonoster/answr/evals"
	"github.com/fonoster/answr/internal/limit"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

var (
	//go:embed prompts/mend.md
	mendPrompt string
	//go:embed prompts/graph.md
	graphPrompt string
)

// maxMends is how often the LLM may mend an agent whose scripted calls fail.
const maxMends = 2

// Mended is what became of a source.
type Mended struct {
	*Source
	First, Results []evals.Result // of the scripted calls, before and after
	Stopped        error          // why there were no more rounds, though calls still fail. nil after the last one
}

// Mend plays the scripted calls of the agent, and gives those that fail back to the LLM. It keeps a version only when more
// calls pass than before. What the LLM can't do is no error, since s was good enough to be a bundle.
func Mend(ctx context.Context, a *spec.Agent, l *LLM, s *Source, play func(context.Context, *Source) ([]evals.Result, error)) (*Mended, error) {
	results, err := play(ctx, s)
	if err != nil {
		return nil, err
	}
	best := &Mended{Source: s, First: results, Results: results}
	agent, err := about(a)
	if err != nil {
		return nil, err
	}
	tried := ""
	for n := 1; n <= maxMends && Passed(best.Results) < len(best.Results); n++ {
		question, err := best.question(agent)
		if err != nil {
			return nil, err
		}
		var next *Source
		var patch jsontext.Value
		system := mendPrompt + "\n<first_guide>\n" + graphPrompt + "</first_guide>\n\n<second_guide>\n" + phrasePrompt + "</second_guide>\n\n<third_guide>\n" + repliesPrompt + "</third_guide>\n"
		err = l.answer(ctx, fmt.Sprintf("mend.%d", n), system, question+tried, func(answer jsontext.Value) (err error) {
			patch = answer
			next, err = best.patched(a, answer)
			return err
		})
		if ctx.Err() != nil {
			return nil, err
		} else if err != nil {
			best.Stopped = err
			break
		}
		if results, err = play(ctx, next); err != nil {
			return nil, err
		}
		if Passed(results) > Passed(best.Results) {
			best.Source, best.Results, tried = next, results, ""
			continue
		}
		tried = fmt.Sprintf("\nYou tried this before, and it was taken back, because %d calls passed with it, and %d without it:\n%s\nWith it, these failed:\n%s",
			Passed(results), Passed(best.Results), patch, failures(results))
	}
	return best, nil
}

// Passed counts the calls that went well.
func Passed(results []evals.Result) (n int) {
	for _, r := range results {
		if r.Failure == nil {
			n++
		}
	}
	return n
}

func (m *Mended) question(agent string) (string, error) {
	draft := m.draft.Clone()
	if err := draft.Canonicalize(); err != nil {
		return "", err
	}
	said := map[string][]string{}
	for intent, p := range m.Examples {
		said[intent] = p.Train // the LLM never sees the test
	}
	sentences, err := json.Marshal(said, json.Deterministic(true))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s\nThe graph:\n%s\n\nThe sentences:\n%s\n\n%d of %d scripted calls passed. These failed:\n%s",
		agent, draft, sentences, Passed(m.Results), len(m.Results), failures(m.Results)), nil
}

func failures(results []evals.Result) string {
	var b strings.Builder
	for _, r := range results {
		if f := r.Failure; f != nil {
			fmt.Fprintf(&b, "\n<call name=%q>\n%s\n</call>\nAt %q, expected: %s\nGot: %s\n", r.Ref, strings.Join(r.Call, "\n"), f.Heard, f.Expected, f.Got)
		}
	}
	return b.String()
}

type patch struct {
	Why   string `json:"why"` // for who reads the recorded answer
	Graph struct {
		Entities  map[string]jsontext.Value `json:"entities"`
		Slots     map[string]jsontext.Value `json:"slots"`
		Fields    map[string]jsontext.Value `json:"fields"`
		Intents   map[string]jsontext.Value `json:"intents"`
		Flows     map[string]jsontext.Value `json:"flows"`
		Lines     map[string]jsontext.Value `json:"lines"`
		Handlers  map[string]jsontext.Value `json:"handlers"`
		Completed jsontext.Value            `json:"completed"`
	} `json:"graph"`
	Sentences map[string]struct {
		Add  []string `json:"add"`
		Drop []string `json:"drop"`
	} `json:"sentences"`
}

// patched is the source with the changes of an answer. s stays as it is.
func (s *Source) patched(a *spec.Agent, answer jsontext.Value) (*Source, error) {
	var p patch
	if err := json.Unmarshal(answer, &p, json.RejectUnknownMembers(true)); err != nil {
		return nil, err
	}
	var draft map[string]jsontext.Value
	if err := json.Unmarshal(s.draft, &draft); err != nil {
		return nil, err
	}
	for section, changes := range map[string]map[string]jsontext.Value{
		"entities": p.Graph.Entities, "slots": p.Graph.Slots, "fields": p.Graph.Fields, "intents": p.Graph.Intents,
		"flows": p.Graph.Flows, "lines": p.Graph.Lines, "handlers": p.Graph.Handlers,
	} {
		if len(changes) == 0 {
			continue
		}
		entries := map[string]jsontext.Value{}
		if old, ok := draft[section]; ok {
			if err := json.Unmarshal(old, &entries); err != nil {
				return nil, err
			}
			if entries == nil { // it was null
				entries = map[string]jsontext.Value{}
			}
		}
		for id, entry := range changes {
			if entry.Kind() == 'n' {
				delete(entries, id)
			} else {
				entries[id] = entry
			}
		}
		data, err := json.Marshal(entries, json.Deterministic(true))
		if err != nil {
			return nil, err
		}
		draft[section] = data
	}
	switch p.Graph.Completed.Kind() {
	case 'n':
		delete(draft, "completed")
	case '{':
		draft["completed"] = p.Graph.Completed
	}
	mended, err := json.Marshal(draft, json.Deterministic(true))
	if err != nil {
		return nil, err
	}
	graph, err := assemble(a, mended)
	if err != nil {
		return nil, err
	}
	g, err := spec.ParseGraph(graph)
	if err != nil {
		return nil, err
	}
	x, err := s.reworded(g, p)
	if err != nil {
		return nil, err
	}
	return source(a, graph, mended, x)
}

// reworded are the sentences of every intent of g. Those of the test stay as they are, and a new intent has none.
func (s *Source) reworded(g *spec.Graph, p patch) (nlu.Examples, error) {
	said, tests := map[string][]string{}, map[string][]string{}
	for _, intent := range append(slices.Collect(maps.Keys(g.Intents)), spec.OffMap) {
		change, old := p.Sentences[intent], s.Examples[intent]
		drop := map[string]bool{}
		for _, text := range change.Drop {
			drop[nlu.Clean(text)] = true
		}
		said[intent] = slices.Concat(slices.DeleteFunc(slices.Clone(old.Train), func(text string) bool { return drop[nlu.Clean(text)] }), change.Add)
		tests[intent] = append([]string{}, old.Check...)
	}
	var problems []error
	for _, intent := range slices.Sorted(maps.Keys(p.Sentences)) {
		if _, ok := said[intent]; !ok {
			problems = append(problems, fmt.Errorf("/sentences: there is no intent %q", limit.Short(intent)))
		}
	}
	if err := errors.Join(problems...); err != nil {
		return nil, err
	}
	usable, err := sift(said, tests)
	if err != nil {
		return nil, err
	}
	x := nlu.Examples{}
	for intent, sentences := range usable {
		x[intent] = nlu.Phrasings{Train: sentences, Check: tests[intent]}
	}
	names := map[string][]string{}
	for intent, p := range s.Examples {
		names[intent] = p.Alone
	}
	named(x, names)
	return x, nil
}
