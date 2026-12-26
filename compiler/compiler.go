// Package compiler turns an agent file into a bundle. An LLM writes the conversation once, before any call.
package compiler

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/fonoster/answr/internal/limit"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/spec"
)

// The files of a bundle, besides its manifest.
const (
	GraphPath    = "graph.json"
	LivePath     = "live.json"
	SpeechPath   = "speech.json"
	ClipsPath    = "speech/index.json"
	ExamplesPath = "nlu/examples.json"
	headPath     = "nlu/head.safetensors"
)

// Source is what a bundle is made of before its classifier is trained.
type Source struct {
	Files    map[string][]byte // graph.json, nlu/examples.json and maybe live.json, speech.json and the recordings
	Examples nlu.Examples

	// ToApprove is what a caller may need and the prompt of the agent lacks. Only its builder can say that it is right.
	ToApprove []Approval

	draft jsontext.Value // what the LLM wrote, for Mend. A source that was read from files has none
}

// Approval is a fact that the agent doesn't say until its prompt has it.
type Approval struct {
	Fact, Why string
	Reply     string // what it says until then
}

// Write asks the LLM for everything that a bundle says and understands.
func Write(ctx context.Context, a *spec.Agent, l *LLM) (*Source, error) {
	// No answer of the LLM could mend these two.
	if _, err := nlu.NewReader(&spec.Graph{Agent: spec.GraphAgent{Language: a.Language}}, nil); err != nil {
		return nil, err
	}
	if _, err := time.LoadLocation(a.Timezone); err != nil {
		return nil, fmt.Errorf("the time zone of the agent: %w", err)
	}
	d, graph, written, err := design(ctx, a, l)
	if err != nil {
		return nil, fmt.Errorf("designing the conversation: %w", err)
	}
	g, err := spec.ParseGraph(graph)
	if err != nil {
		return nil, err
	}
	x, err := phrase(ctx, a, g, l)
	if err != nil {
		return nil, fmt.Errorf("writing the phrasings: %w", err)
	}
	s, err := source(a, graph, written, x)
	if err != nil {
		return nil, err
	}
	s.ToApprove = d.toApprove()
	return s, nil
}

// source puts together what the LLM wrote.
func source(a *spec.Agent, graph []byte, draft jsontext.Value, x nlu.Examples) (*Source, error) {
	data, err := write(x)
	if err != nil {
		return nil, err
	}
	s := &Source{Files: map[string][]byte{GraphPath: graph, ExamplesPath: data}, Examples: x, draft: draft}
	if a.Call.LLM != "" {
		if s.Files[LivePath], err = write(spec.Live{LLM: a.Call.LLM, SystemPrompt: a.SystemPrompt}); err != nil {
			return nil, err
		}
	}
	if a.Call.STT != "" && a.Call.Voice != "" {
		if s.Files[SpeechPath], err = write(spec.Speech{STT: a.Call.STT, Voice: a.Call.Voice}); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Read takes the source of a bundle from its files. It finds every mistake that needs no matching model.
func Read(files map[string][]byte) (*Source, error) {
	g, err := spec.ParseGraph(files[GraphPath])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", GraphPath, err)
	}
	x, err := nlu.ReadExamples(files[ExamplesPath])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ExamplesPath, err)
	}
	for _, intent := range slices.Sorted(maps.Keys(g.Intents)) {
		if _, ok := x[intent]; !ok {
			return nil, fmt.Errorf("%s: no phrasings for the intent %q", ExamplesPath, limit.Short(intent))
		}
	}
	for _, intent := range slices.Sorted(maps.Keys(x)) {
		if _, ok := g.Intents[intent]; !ok && intent != spec.OffMap {
			return nil, fmt.Errorf("%s: the intent %q isn't in %s", ExamplesPath, limit.Short(intent), GraphPath)
		}
	}
	for _, intent := range slices.Sorted(maps.Keys(x)) {
		if len(x[intent].Alone) > 0 && g.Intents[intent].Kind != spec.KindFlow {
			return nil, fmt.Errorf("%s: %q has phrasings in \"alone\", and it isn't a task", ExamplesPath, limit.Short(intent))
		}
	}
	if live, ok := files[LivePath]; ok {
		if _, err := spec.ParseLive(live); err != nil {
			return nil, fmt.Errorf("%s: %w", LivePath, err)
		}
	}
	if speech, ok := files[SpeechPath]; ok {
		if _, err := spec.ParseSpeech(speech); err != nil {
			return nil, fmt.Errorf("%s: %w", SpeechPath, err)
		}
	}
	return &Source{Files: files, Examples: x}, nil
}

// Packed is a bundle, with how well its classifier understands.
type Packed struct {
	Bundle  []byte
	Learned []nlu.Result // of the phrasings that it was trained on, each by a classifier that didn't have it
	Tested  []nlu.Result // of those that nothing has read before
}

// Pack trains the classifier and makes the bundle.
func (s *Source) Pack(ctx context.Context, e nlu.Embedder) ([]byte, error) {
	data, _, _, err := s.pack(ctx, e)
	return data, err
}

// Finish is Pack for the last time: it also scores the test.
func (s *Source) Finish(ctx context.Context, e nlu.Embedder) (*Packed, error) {
	data, h, learned, err := s.pack(ctx, e)
	if err != nil {
		return nil, err
	}
	tested, err := h.Test(ctx, e, s.Examples)
	if err != nil {
		return nil, err
	}
	return &Packed{data, learned, tested}, nil
}

func (s *Source) pack(ctx context.Context, e nlu.Embedder) ([]byte, *nlu.Head, []nlu.Result, error) {
	h, learned, err := nlu.Learn(ctx, e, s.Examples)
	if err != nil {
		return nil, nil, nil, err
	}
	head, err := h.Bytes()
	if err != nil {
		return nil, nil, nil, err
	}
	files := maps.Clone(s.Files)
	files[headPath] = head
	data, err := spec.WriteBundle(files, e.Model())
	return data, h, learned, err
}

// about is what every prompt says about the agent. The evals stay out, or the compiler would write to the test. Only Mend
// tells of those that fail.
func about(a *spec.Agent) (string, error) {
	type outcome struct {
		Description string                 `json:"description,omitzero"`
		Fields      map[string]spec.Schema `json:"fields,omitzero"`
	}
	type tool struct {
		Name        string                `json:"name"`
		Description string                `json:"description"`
		Effect      string                `json:"effect"`
		Parameters  spec.Schema           `json:"parameters"`
		Outcomes    spec.Ordered[outcome] `json:"outcomes"`
	}
	tools := []tool{}
	for _, t := range a.Tools {
		out := tool{t.Name, t.Description, t.Effect, t.Parameters, spec.Ordered[outcome]{}}
		for _, o := range t.Outcomes {
			out.Outcomes = append(out.Outcomes, spec.Entry[outcome]{Name: o.Name, Value: outcome{o.Value.Description, o.Value.Fields}})
		}
		tools = append(tools, out)
	}
	rest, err := json.Marshal(struct {
		Language string                 `json:"language"`
		Opens    string                 `json:"firstMessage"`
		Closes   string                 `json:"goodbyeMessage"`
		Context  map[string]spec.Schema `json:"context,omitzero"`
		Tools    []tool                 `json:"tools"`
	}{a.Language, a.FirstMessage, a.GoodbyeMessage, a.Context, tools}, json.Deterministic(true))
	if err != nil {
		return "", err
	}
	return "The prompt of the agent:\n<prompt>\n" + a.SystemPrompt + "\n</prompt>\n\nThe agent and its tools:\n" + string(rest) + "\n", nil
}

func write(v any) ([]byte, error) {
	data, err := json.Marshal(v, json.Deterministic(true), jsontext.WithIndent("  "))
	return append(data, '\n'), err
}
