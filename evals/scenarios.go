// Package evals proves how an agent converses. For now it runs the scripted calls of its agent file.
package evals

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

// The ways to compare a reply.
const (
	textExact    = "EXACT"
	textContains = "CONTAINS"
	textSimilar  = "SIMILAR"
)

// Result is how one scripted call went.
type Result struct {
	Ref     string
	Failure *Failure // nil when it passed
	Call    []string // as far as it went: what each one said, how it was understood, and the tools
}

// Failure is the first turn that went wrong.
type Failure struct{ Heard, Expected, Got string }

// Scenarios runs each scripted call on its own session, with the first wording of every line. today is the date of the
// calls. An error means that no call was made.
func Scenarios(ctx context.Context, b *spec.Bundle, e nlu.Embedder, t session.Tools, x spec.Evals, today string) ([]Result, error) {
	if err := Check(x); err != nil {
		return nil, err
	}
	g := *b.Graph
	g.Policy.Variety = 0 // so a check doesn't depend on the wording that comes up
	bundle := *b
	bundle.Graph = &g
	tools := &scripted{Tools: t}
	a, err := session.Load(&bundle, e, tools, nil)
	if err != nil {
		return nil, err
	}
	var results []Result
	for i, c := range x.Scenarios {
		var script transcript
		s, _, err := a.Start(ctx, session.Options{
			ID: fmt.Sprintf("eval-%d", i+1), Date: today, Seed: 1, Context: spec.Values(c.Context), Watch: script.step,
		})
		if err != nil {
			return nil, fmt.Errorf("the scenario %q: %w", c.Ref, err)
		}
		failure := play(ctx, &g, s, tools, c.Conversation)
		results = append(results, Result{c.Ref, failure, script.lines})
	}
	return results, nil
}

// Check finds what this package can't run, so that nothing passes only because it wasn't looked at.
func Check(x spec.Evals) error {
	if len(x.Scenarios) == 0 {
		return errors.New("the agent file has no evals.scenarios")
	}
	if x.ToolResults != nil {
		return errors.New("evals.toolResults is not supported yet")
	}
	for _, c := range x.Scenarios {
		for i, turn := range c.Conversation {
			if text := turn.Expected.Text; text != nil && text.Type == textSimilar {
				return fmt.Errorf("the scenario %q, turn %d: %s needs a judge, and is not supported yet", c.Ref, i+1, textSimilar)
			}
		}
	}
	return nil
}

// scripted answers a tool call with the result that the turn gives it, if any.
type scripted struct {
	session.Tools
	turn []spec.EvalTool
}

func (s *scripted) Run(ctx context.Context, id string, c spec.Call) (spec.ToolResult, error) {
	for _, x := range s.turn {
		if x.Result != nil && isCall(c, x) {
			return spec.ToolResult{Call: c.Call, Outcome: x.Result.Outcome, Fields: x.Result.Fields}, nil
		}
	}
	return s.Tools.Run(ctx, id, c)
}

// isCall says that a call is the one that a turn expects.
func isCall(c spec.Call, x spec.EvalTool) bool {
	return c.Tool == x.Tool && (x.Parameters == nil || reflect.DeepEqual(map[string]any(c.Arguments), x.Parameters))
}

// play runs a call until a turn fails.
func play(ctx context.Context, g *spec.Graph, s *session.Session, tools *scripted, turns []spec.EvalTurn) *Failure {
	for _, turn := range turns {
		tools.turn = turn.Expected.Tools
		r, err := s.Hear(ctx, notes.Words{Text: turn.UserInput, Final: true})
		if err != nil {
			got := err.Error()
			if errors.Is(err, session.ErrOver) {
				got = "the call was over"
			}
			return &Failure{turn.UserInput, "a reply", got}
		}
		if expected, got, ok := compare(g, r, turn.Expected); !ok {
			return &Failure{turn.UserInput, expected, got}
		}
	}
	return nil
}

// transcript is a call as text. It has no confidence, which can differ a little between two machines.
type transcript struct {
	lines []string
	calls map[string]spec.Call
}

func (t *transcript) step(step session.Step) {
	switch e := step.Event.(type) {
	case spec.Heard:
		var parts []string
		for _, i := range e.Reading.Intents {
			parts = append(parts, i.ID)
		}
		for _, v := range e.Reading.Values {
			value := v.Value
			if v.Problem != nil {
				value = *v.Problem
			}
			parts = append(parts, fmt.Sprintf("%s=%v", v.Entity, value))
		}
		t.lines = append(t.lines, "Caller: "+e.Text, "  understood as: "+strings.Join(parts, ", "))
	case spec.ToolResult:
		call := t.calls[e.Call]
		t.lines = append(t.lines, "  "+shown(call.Tool, call.Arguments)+" gave "+shown(e.Outcome, e.Fields))
	}
	for _, effect := range step.Effects {
		if call, ok := effect.(spec.Call); ok {
			if t.calls == nil {
				t.calls = map[string]spec.Call{}
			}
			t.calls[call.Call] = call
		}
	}
	if said := (session.Reply{Steps: []session.Step{step}}).Text(); said != "" {
		t.lines = append(t.lines, "Agent: "+said)
	}
}

// compare checks each key that is there. Two things fail a turn whatever its keys: a tool that ended in error, and a write
// that isn't listed.
func compare(g *spec.Graph, r session.Reply, x spec.EvalExpected) (expected, got string, ok bool) {
	if err := toolError(r); err != nil {
		return "every tool answers", err.Error(), false
	}
	if x.Text != nil && !says(r.Text(), *x.Text) {
		verb := "contains"
		if x.Text.Type == textExact {
			verb = "is"
		}
		got = r.Text()
		if got == "" {
			got = "no reply"
		}
		return fmt.Sprintf("text %s %q", verb, x.Text.Response), got, false
	}
	if made := calls(r); !callsFit(g, made, x.Tools) {
		var want, did []string
		for _, tool := range x.Tools {
			want = append(want, shown(tool.Tool, tool.Parameters))
		}
		for _, call := range made {
			did = append(did, shown(call.Tool, call.Arguments))
		}
		return "tools " + list(want, "no write"), "tools " + list(did, "none"), false
	}
	if x.OffMap != nil && leftMap(r) != *x.OffMap {
		return fmt.Sprintf("offMap %t", *x.OffMap), fmt.Sprintf("offMap %t", !*x.OffMap), false
	}
	if x.Ended != nil && ended(r) != *x.Ended {
		return fmt.Sprintf("ended %t", *x.Ended), fmt.Sprintf("ended %t", !*x.Ended), false
	}
	return "", "", true
}

func says(reply string, x spec.EvalText) bool {
	if x.Type == textExact {
		return strings.TrimSpace(reply) == strings.TrimSpace(x.Response)
	}
	return strings.Contains(strings.ToLower(reply), strings.ToLower(x.Response))
}

// toolError is why the first call that never got an outcome failed. One that failed and was sent again may still get one.
func toolError(r session.Reply) error {
	for _, call := range calls(r) {
		var last error
		for _, step := range r.Steps {
			result, ok := step.Event.(spec.ToolResult)
			if !ok || result.Call != call.Call {
				continue
			}
			last = nil
			if result.Outcome == spec.OutcomeError {
				last = cmp.Or(step.Err, fmt.Errorf("tool %q: %s", call.Tool, spec.OutcomeError))
			}
		}
		if last != nil {
			return last
		}
	}
	return nil
}

// calls are the tool calls of a turn. One that was sent again has the same id, and counts once.
func calls(r session.Reply) []spec.Call {
	var out []spec.Call
	for _, step := range r.Steps {
		for _, effect := range step.Effects {
			call, ok := effect.(spec.Call)
			if ok && !slices.ContainsFunc(out, func(c spec.Call) bool { return c.Call == call.Call }) {
				out = append(out, call)
			}
		}
	}
	return out
}

// callsFit says that every expected call was made, in that order, and that no other one was a write.
func callsFit(g *spec.Graph, made []spec.Call, want []spec.EvalTool) bool {
	for _, call := range made {
		switch {
		case len(want) > 0 && isCall(call, want[0]):
			want = want[1:]
		case g.Tools[call.Tool].Effect == spec.EffectWrite:
			return false
		}
	}
	return len(want) == 0
}

func leftMap(r session.Reply) bool {
	for _, step := range r.Steps {
		if h, ok := step.Event.(spec.Heard); ok &&
			slices.ContainsFunc(h.Reading.Intents, func(i spec.IntentReading) bool { return i.ID == spec.OffMap }) {
			return true
		}
		for _, effect := range step.Effects {
			if _, ok := effect.(spec.AskLive); ok {
				return true
			}
		}
	}
	return false
}

func ended(r session.Reply) bool {
	return slices.ContainsFunc(r.Steps, func(s session.Step) bool {
		return slices.ContainsFunc(s.Effects, func(e spec.Effect) bool { _, ok := e.(spec.End); return ok })
	})
}

func shown(tool string, arguments map[string]any) string {
	if arguments == nil {
		return tool
	}
	data, _ := json.Marshal(arguments, json.Deterministic(true)) // they came from JSON
	return tool + " " + string(data)
}

func list(calls []string, none string) string {
	if len(calls) == 0 {
		return none
	}
	return strings.Join(calls, ", ")
}
