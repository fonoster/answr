package evals

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"

	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

// Tools runs the tools of a call.
type Tools = func(context.Context, spec.Call) (spec.ToolResult, error)

// Pretend gives tools that answer from evals.toolResults. The first result whose parameters the call has, answers, whatever its
// other arguments. An error says which result can't be one of this graph.
func Pretend(g *spec.Graph, results []spec.EvalTool) (Tools, error) {
	for i, r := range results {
		at := fmt.Sprintf("evals.toolResults, number %d", i+1)
		if _, ok := g.Tools[r.Tool]; !ok {
			return nil, fmt.Errorf("%s: the agent has no tool %q", at, r.Tool)
		}
		if r.Result.Outcome == spec.OutcomeError {
			continue
		}
		if _, err := pretend(g, spec.Call{Tool: r.Tool}, *r.Result); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
	}
	return func(_ context.Context, c spec.Call) (spec.ToolResult, error) {
		for _, r := range results {
			if r.Tool == c.Tool && has(c.Arguments, r.Parameters) {
				return pretend(g, c, *r.Result)
			}
		}
		return session.NoResult(c, errors.New("evals.toolResults has no result for these arguments"))
	}, nil
}

// pretend reads a result as if a client had sent it.
func pretend(g *spec.Graph, c spec.Call, r spec.EvalResult) (spec.ToolResult, error) {
	output, err := json.Marshal(r)
	if err != nil {
		return session.NoResult(c, err)
	}
	return session.ReadResult(g, c, string(output))
}

func has(arguments spec.Values, parameters map[string]any) bool {
	for name, want := range parameters {
		if got, ok := arguments[name]; !ok || !reflect.DeepEqual(got, want) {
			return false
		}
	}
	return true
}
