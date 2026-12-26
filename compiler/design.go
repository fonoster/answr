package compiler

import (
	"context"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/fonoster/answr/internal/limit"
	"github.com/fonoster/answr/spec"
)

// The conversation designer works in four steps, each a question of its own: what the agent has to do, what callers say that
// gets a reply, the replies, and how each value is heard and said. compose makes the draft of a graph from them.
var (
	//go:embed prompts/brief.md
	briefPrompt string
	//go:embed prompts/situations.md
	situationsPrompt string
	//go:embed prompts/replies.md
	repliesPrompt string
	//go:embed prompts/words.md
	wordsPrompt string
)

// The most situations of an agent. With more, a small model hears each one worse, and the live LLM answers what is left out.
const (
	situationsAtLeast = 20
	situationsPerGoal = 10
	liveKinds         = 8
)

// brief is the first answer: what the agent is for.
type brief struct {
	Who     jsontext.Value               `json:"who"`
	Facts   map[string]fact              `json:"facts"`
	Goals   map[string]goal              `json:"goals"`
	Lookups map[string]lookup            `json:"lookups"`
	Returns map[string]map[string]string `json:"returns"` // tool.outcome, field, the fact that it is or ""
	Answers map[string]jsontext.Value    `json:"answers"`
	Gaps    map[string]jsontext.Value    `json:"gaps"`
}

type fact struct {
	What   string         `json:"what"`
	Values jsontext.Value `json:"values,omitzero"`
	About  string         `json:"about"`
	Param  string         `json:"param,omitzero"` // "" is the name of the fact
	From   string         `json:"from,omitzero"`
}

type goal struct {
	Wants    string   `json:"wants"`
	Steps    []string `json:"steps"` // facts and tools that only read
	Ends     string   `json:"ends"`
	ReadBack *bool    `json:"read_back"`
}

type lookup struct {
	Wants string   `json:"wants"`
	Facts []string `json:"facts"`
	Tool  string   `json:"tool"`
}

// What a fact is about.
const (
	aboutCaller = "caller"
	aboutOther  = "other"
	aboutThing  = "thing"
)

// plan is the second answer: what callers say. The goals and the lookups are in it too, under their ids.
type plan struct {
	Situations map[string]situation `json:"situations"`
	ToLive     map[string]string    `json:"to_live"`
}

type situation struct {
	Means    string      `json:"means"`
	From     []string    `json:"from,omitzero"`
	Gives    []string    `json:"gives,omitzero"`
	Clears   []string    `json:"clears,omitzero"`
	Changes  []string    `json:"changes,omitzero"`
	Drops    *spec.Drops `json:"drops,omitzero"`
	Live     bool        `json:"live,omitzero"`
	At       []string    `json:"at,omitzero"`
	RulesOut []string    `json:"rules_out,omitzero"`
}

// replies is the third answer: all that the agent says.
type replies struct {
	Asks       map[string][]asking  `json:"asks"`
	ReadBacks  map[string]readBack  `json:"read_backs"`
	Outcomes   map[string][]told    `json:"outcomes"`
	Situations map[string][]said    `json:"situations"`
	Controls   map[string][]control `json:"controls"`
	Back       map[string]back      `json:"back"`
	Always     map[string]string    `json:"always"`
	Approve    map[string]struct {
		Fact string `json:"fact"`
		Why  string `json:"why"`
	} `json:"approve"`
}

type asking struct {
	spec.Moment `json:",inline"`
	Say         string `json:"say"`
	Again       string `json:"again,omitzero"`
	Invalid     string `json:"invalid,omitzero"`
	Partial     string `json:"partial,omitzero"`
}

type readBack struct {
	Say   string `json:"say"`
	Again string `json:"again"`
	No    string `json:"no"`
}

type back struct {
	Say string `json:"say"`
	No  string `json:"no,omitzero"` // the situation or control that a no means
}

type told struct {
	spec.Moment `json:",inline"`
	Say         string            `json:"say"`
	Ask         string            `json:"ask,omitzero"`
	Again       string            `json:"again,omitzero"`
	Offer       map[string]string `json:"offer,omitzero"` // fact to field
	Clears      []string          `json:"clears,omitzero"`
	Yes         string            `json:"yes,omitzero"` // the goal that Ask offers after a lookup
}

type said struct {
	spec.Moment `json:",inline"`
	Act         string         `json:"act"`
	Say         string         `json:"say"`
	Again       string         `json:"again,omitzero"`
	WayOut      string         `json:"way_out,omitzero"`
	Leaves      string         `json:"leaves,omitzero"`
	Offer       map[string]any `json:"offer,omitzero"`
	Instead     *struct {
		Ask string `json:"ask"`
		Yes string `json:"yes"`
		No  string `json:"no,omitzero"`
	} `json:"instead,omitzero"`
	Next string `json:"next,omitzero"`
}

type control struct {
	spec.Moment `json:",inline"`
	Say         string `json:"say"`
}

// words is the fourth answer: how the values are heard and said.
type words struct {
	Entities map[string]jsontext.Value `json:"entities"`
	Slots    map[string]struct {
		Entity    string   `json:"entity"`
		Sensitive bool     `json:"sensitive,omitzero"`
		Cues      []string `json:"cues,omitzero"`
	} `json:"slots"`
}

// design asks for the four answers. It gives the graph, and the draft that it is made of.
func design(ctx context.Context, a *spec.Agent, l *LLM) (d *designer, graph []byte, written jsontext.Value, err error) {
	agent, err := about(a)
	if err != nil {
		return nil, nil, nil, err
	}
	d = &designer{agent: a}
	if err := l.answer(ctx, "brief", briefPrompt, agent, func(answer jsontext.Value) error {
		return read(answer, &d.brief, d.checkBrief)
	}); err != nil {
		return nil, nil, nil, fmt.Errorf("the brief: %w", err)
	}

	whole, err := shown(d.brief)
	if err != nil {
		return nil, nil, nil, err
	}
	question := agent + "\nThe brief:\n" + whole
	system := strings.Replace(situationsPrompt, "{LIMIT}", strconv.Itoa(d.most()), 1)
	if err := l.answer(ctx, "situations", system, question, func(answer jsontext.Value) error {
		return read(answer, &d.plan, d.checkPlan)
	}); err != nil {
		return nil, nil, nil, fmt.Errorf("the situations: %w", err)
	}

	short := d.brief
	short.Answers, short.Gaps = nil, nil
	if whole, err = shown(short); err != nil {
		return nil, nil, nil, err
	}
	question = agent + "\nThe brief:\n" + whole
	if err := l.answer(ctx, "words", wordsPrompt, question, func(answer jsontext.Value) error {
		return read(answer, &d.words, d.checkWords)
	}); err != nil {
		return nil, nil, nil, fmt.Errorf("the words: %w", err)
	}

	list, err := shown(d.plan.Situations)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := l.answer(ctx, "replies", repliesPrompt, question+"\nThe situations:\n"+list, func(answer jsontext.Value) (err error) {
		if err := read(answer, &d.replies, d.checkReplies); err != nil {
			return err
		}
		if written, err = d.compose(); err != nil {
			return err
		}
		graph, err = assemble(a, written)
		return d.placed(err)
	}); err != nil {
		return nil, nil, nil, fmt.Errorf("the replies: %w", err)
	}
	return d, graph, written, nil
}

func shown(v any) (string, error) {
	data, err := json.Marshal(v, json.Deterministic(true))
	return string(data) + "\n", err
}

// read takes an answer that has only the keys of its type.
func read[T any](answer jsontext.Value, to *T, check func() spec.Problems) error {
	var v T
	if err := json.Unmarshal(answer, &v, json.RejectUnknownMembers(true)); err != nil {
		return spec.Problems{{Code: spec.CodeSchema, Message: err.Error()}}
	}
	*to = v
	if problems := check(); len(problems) > 0 {
		return problems
	}
	return nil
}

// designer has the answers so far.
type designer struct {
	agent   *spec.Agent
	brief   brief
	plan    plan
	words   words
	replies replies

	from map[string]string // a line of the draft to the reply that it is, for who mends it
}

func (d *designer) toApprove() (all []Approval) {
	for _, id := range keys(d.replies.Approve) {
		says := d.replies.Situations[id]
		all = append(all, Approval{d.replies.Approve[id].Fact, d.replies.Approve[id].Why, says[len(says)-1].Say})
	}
	return all
}

func (d *designer) most() int { return situationsAtLeast + situationsPerGoal*len(d.brief.Goals) }

func (d *designer) tool(name string) *spec.AgentTool {
	i := slices.IndexFunc(d.agent.Tools, func(t spec.AgentTool) bool { return t.Name == name })
	if i < 0 {
		return nil
	}
	return &d.agent.Tools[i]
}

// facts are those of a goal or a lookup, in their order.
func (d *designer) facts(task string) []string {
	if look, ok := d.brief.Lookups[task]; ok {
		return look.Facts
	}
	return slices.DeleteFunc(slices.Clone(d.brief.Goals[task].Steps), func(step string) bool { _, ok := d.brief.Facts[step]; return !ok })
}

func (d *designer) parameter(id string) string {
	if p := d.brief.Facts[id].Param; p != "" {
		return p
	}
	return id
}

// given is the fact of a task that a parameter takes, or "".
func (d *designer) given(facts []string, parameter string) string {
	for _, id := range facts {
		if d.parameter(id) == parameter {
			return id
		}
	}
	return ""
}

func (d *designer) isTask(id string) bool {
	_, goal := d.brief.Goals[id]
	_, look := d.brief.Lookups[id]
	return goal || look
}

// fields are the fields that a <tool>.<outcome> gives. ok is false when there is no such outcome.
func (d *designer) fields(name string) (fields map[string]spec.Schema, ok bool) {
	tool, outcome, _ := strings.Cut(name, ".")
	t := d.tool(tool)
	if t == nil {
		return nil, false
	}
	o, ok := t.Outcomes.Get(outcome)
	return o.Fields, ok
}

// outcomes are all the <tool>.<outcome>, in the order of the agent file.
func (d *designer) outcomes() (names []string) {
	for _, t := range d.agent.Tools {
		for _, o := range t.Outcomes {
			names = append(names, t.Name+"."+o.Name)
		}
	}
	return names
}

// list collects what is wrong with an answer.
type list spec.Problems

func (l *list) add(path, format string, args ...any) {
	*l = append(*l, spec.Problem{Code: spec.CodeSchema, Path: path, Message: fmt.Sprintf(format, args...)})
}

func at(parts ...string) string {
	var path strings.Builder
	for _, part := range parts {
		path.WriteString("/" + limit.Short(part))
	}
	return path.String()
}

func keys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func has[V any](m map[string]V, key string) bool { _, ok := m[key]; return ok }
