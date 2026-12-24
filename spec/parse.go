// Package spec has the types of both Answr formats and of what goes in and out of the state machine, and checks
// documents against the formats. It does no I/O.
package spec

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ParseAgent reads an agent file, in YAML or JSON. For an invalid one the error is Problems.
func ParseAgent(data []byte) (*Agent, error) {
	data, err := toJSON(data)
	if err != nil {
		return nil, syntaxProblem(err)
	}
	return parse[Agent](data, agentSchema)
}

// ParseGraph reads a graph.json. For an invalid one the error is Problems.
func ParseGraph(data []byte) (*Graph, error) {
	g, err := parse[Graph](data, graphSchema)
	if err != nil {
		return nil, err
	}
	if problems := check(g); len(problems) > 0 {
		return nil, problems
	}
	return g, nil
}

func parse[T any](data []byte, schema string) (*T, error) {
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, syntaxProblem(err)
	}
	if problem, ok := breaksSchema(schema, doc); ok {
		return nil, Problems{problem}
	}
	v := new(T)
	if err := json.Unmarshal(data, v, json.WithUnmarshalers(json.UnmarshalFromFunc(readInt))); err != nil {
		// The schema sets no limit on integers, so one can still be too big for Go.
		problem := Problem{Code: CodeSchema, Message: err.Error()}
		if place, ok := errors.AsType[*json.SemanticError](err); ok {
			problem.Path = string(place.JSONPointer)
		}
		return nil, Problems{problem}
	}
	return v, nil
}

// readInt takes 3.0 as an integer, as JSON Schema does.
func readInt(dec *jsontext.Decoder, i *int) error {
	var f float64
	if err := json.UnmarshalDecode(dec, &f); err != nil {
		return err
	}
	if f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return fmt.Errorf("%v is not an integer Answr can hold", f)
	}
	*i = int(f)
	return nil
}

func syntaxProblem(err error) Problems {
	return Problems{{Code: CodeSyntax, Message: strings.Join(strings.Fields(err.Error()), " ")}}
}

// toJSON turns YAML into JSON with its keys in the same order. JSON comes back as it is.
func toJSON(data []byte) ([]byte, error) {
	if jsontext.Value(data).IsValid() {
		return data, nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err == io.EOF {
		return []byte("null"), nil
	} else if err != nil {
		return nil, err
	}
	if err := dec.Decode(new(yaml.Node)); err == nil {
		return nil, errors.New("more than one YAML document")
	} else if err != io.EOF {
		return nil, err
	}
	keepAsWritten(&doc)
	var v any
	if err := doc.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(inOrder(doc.Content[0], v))
}

// keepAsWritten makes dates, and keys of any type, plain strings.
func keepAsWritten(n *yaml.Node) {
	for i, child := range n.Content {
		isKey := n.Kind == yaml.MappingNode && i%2 == 0
		if child.Kind == yaml.ScalarNode {
			if tag := child.ShortTag(); tag == "!!timestamp" || isKey && tag != "!!merge" {
				child.Tag = "!!str"
			}
		}
		keepAsWritten(child)
	}
}

// inOrder is v, decoded from n, with every object as Ordered. Keys that came from a merge go last.
func inOrder(n *yaml.Node, v any) any {
	for n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	switch v := v.(type) {
	case map[string]any:
		out := Ordered[any]{}
		for i := 0; i < len(n.Content); i += 2 {
			name := n.Content[i].Value
			if value, ok := v[name]; ok {
				out = append(out, Entry[any]{name, inOrder(n.Content[i+1], value)})
				delete(v, name)
			}
		}
		for _, name := range sortedKeys(v) {
			out = append(out, Entry[any]{name, v[name]})
		}
		return out
	case []any:
		out := slices.Clone(v)
		for i := range out {
			out[i] = inOrder(n.Content[i], out[i])
		}
		return out
	}
	return v
}
