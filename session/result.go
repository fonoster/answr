package session

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"

	"github.com/fonoster/answr/spec"
)

// ReadResult turns what the client says that a tool answered into the event for the state machine. The outcome is "error" when
// it isn't what the agent declares, and err says why, without quoting it.
func ReadResult(g *spec.Graph, c spec.Call, output string) (spec.ToolResult, error) {
	outcome, fields, err := read(g.Tools[c.Tool].Outcomes, []byte(output))
	if err != nil {
		return NoResult(c, err)
	}
	return spec.ToolResult{Call: c.Call, Outcome: outcome, Fields: fields}, nil
}

// NoResult is the event for a call that has no result.
func NoResult(c spec.Call, why error) (spec.ToolResult, error) {
	return spec.ToolResult{Call: c.Call, Outcome: spec.OutcomeError}, fmt.Errorf("tool %q: %w", c.Tool, why)
}

func read(outcomes spec.Ordered[spec.Outcome], data []byte) (string, map[string]any, error) {
	var body any
	if json.Unmarshal(data, &body, json.WithUnmarshalers(json.UnmarshalFromFunc(readNumber))) != nil {
		return "", nil, errors.New("the result isn't JSON")
	}
	members, _ := body.(map[string]any)
	for _, o := range outcomes {
		if o.Value.When != nil && fits(*o.Value.When, body) {
			fields, err := pick(members, o.Value.Fields)
			return named(o.Name, fields, err)
		}
	}
	name, _ := members["outcome"].(string)
	if name == spec.OutcomeError {
		return "", nil, errors.New("the client says that it failed")
	}
	if o, ok := outcomes.Get(name); ok {
		from, _ := members["fields"].(map[string]any)
		fields, err := pick(from, o.Fields)
		return named(name, fields, err)
	}
	return "", nil, errors.New("no outcome fits the result")
}

// maxExact is the largest whole number that a float64 can't mix up with its neighbor.
const maxExact = 1<<53 - 1

// inexact stands for a number past maxExact. An id would have become another one.
type inexact struct{}

func readNumber(d *jsontext.Decoder, v *any) error {
	if d.PeekKind() != '0' {
		return errors.ErrUnsupported
	}
	var number float64
	if err := json.UnmarshalDecode(d, &number); err != nil {
		return err
	}
	*v = number
	if number > maxExact || number < -maxExact {
		*v = inexact{}
	}
	return nil
}

func named(outcome string, fields map[string]any, err error) (string, map[string]any, error) {
	if err != nil {
		return "", nil, fmt.Errorf("outcome %q: %w", outcome, err)
	}
	return outcome, fields, nil
}

func fits(w spec.When, body any) bool {
	for pointer, want := range w.Match {
		if got, ok := find(body, jsontext.Pointer(pointer)); !ok || !reflect.DeepEqual(got, want) {
			return false
		}
	}
	return true
}

func find(at any, pointer jsontext.Pointer) (any, bool) {
	for token := range pointer.Tokens() {
		switch parent := at.(type) {
		case map[string]any:
			child, ok := parent[token]
			if !ok {
				return nil, false
			}
			at = child
		case []any:
			i, err := strconv.Atoi(token)
			if err != nil || i < 0 || i >= len(parent) || strconv.Itoa(i) != token { // "01" is not an index
				return nil, false
			}
			at = parent[i]
		default:
			return nil, false
		}
	}
	return at, true
}

// pick takes the declared fields. It fails when one is missing, has another shape or a value outside its enum, since a reply would need it.
func pick(from map[string]any, declared map[string]spec.Field) (map[string]any, error) {
	if len(declared) == 0 {
		return nil, nil
	}
	out := map[string]any{}
	for _, name := range slices.Sorted(maps.Keys(declared)) {
		each := declared[name].Each
		if each == nil {
			if !isValue(from[name]) {
				if from[name] == (inexact{}) {
					return nil, fmt.Errorf("the field %q is a number too large to keep exact. Send it as a string", name)
				}
				return nil, fmt.Errorf("the field %q is missing or isn't a string, number or boolean", name)
			}
			if !declared[name].Allows(from[name]) {
				return nil, fmt.Errorf("the field %q has a value outside its enum", name)
			}
			out[name] = from[name]
			continue
		}
		list, ok := from[name].([]any)
		if !ok {
			return nil, fmt.Errorf("the field %q is missing or isn't a list", name)
		}
		items := make([]any, len(list))
		for i, item := range list {
			members, _ := item.(map[string]any)
			kept := map[string]any{}
			for key, field := range each {
				if !isValue(members[key]) {
					if members[key] == (inexact{}) {
						return nil, fmt.Errorf("an item of the field %q has a number too large to keep exact. Send it as a string", name)
					}
					return nil, fmt.Errorf("an item of the field %q lacks a declared key, or it isn't a string, number or boolean", name)
				}
				if !field.Allows(members[key]) {
					return nil, fmt.Errorf("an item of the field %q has a value outside its enum", name)
				}
				kept[key] = members[key]
			}
			items[i] = kept
		}
		out[name] = items
	}
	return out, nil
}

func isValue(v any) bool {
	switch v.(type) {
	case string, float64, bool:
		return true
	}
	return false
}
