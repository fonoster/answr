// Package spec has the types of both Answr formats and of what goes in and out of the state machine, and checks
// documents against the formats. It opens no file: a bundle comes as bytes or as an fs.FS.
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
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ParseAgent reads an agent file, in YAML or JSON. For an invalid one the error is Problems.
func ParseAgent(data []byte) (*Agent, error) {
	data, err := toJSON(data)
	if err != nil {
		return nil, syntaxProblem(err)
	}
	a, err := parse[Agent](data, agentSchema)
	adviseVoice(err, "/call/voice")
	adviseLive(err, "/call/llm")
	if err != nil {
		return nil, err
	}
	var problems Problems
	for i, tool := range a.Tools {
		if tool.HTTP != nil && hasLogin(tool.HTTP.URL) {
			problems = append(problems, Problem{Code: CodeBadSecret, Path: pointer("tools", strconv.Itoa(i), "http", "url"), Message: loginAdvice})
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return a, nil
}

// The advice doesn't repeat the URL.
const loginAdvice = "a url can't have a user or a password. Put them in a header, as a secret://name"

// hasLogin finds a user or a password in a URL, also in one that net/url can't read.
func hasLogin(url string) bool {
	_, rest, _ := strings.Cut(url, "//")
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		rest = rest[:end]
	}
	return strings.Contains(rest, "@")
}

func adviseVoice(err error, path string) { advisePath(err, path, voiceAdvice) }

func adviseLive(err error, path string) { advisePath(err, path, liveAdvice) }

func advisePath(err error, path, advice string) {
	problems, _ := errors.AsType[Problems](err)
	for i := range problems {
		if problems[i].Path == path {
			problems[i].Message = advice
		}
	}
}

const voiceAdvice = "write provider/voice, such as deepgram/aura-2-thalia-en. ElevenLabs needs its model too: " +
	"elevenlabs/<model>/<voice id>, such as elevenlabs/eleven_flash_v2_5/<voice id>"

const liveAdvice = "write provider/model, such as groq/openai/gpt-oss-20b. Anthropic only compiles: it can't answer during a call"

// ParseGraph reads a graph.json. For an invalid one the error is Problems, or wraps the first 100 of them when there are
// more.
func ParseGraph(data []byte) (*Graph, error) {
	g, err := parse[Graph](data, graphSchema)
	if err != nil {
		return nil, err
	}
	problems, more := check(g)
	if more {
		return nil, fmt.Errorf("%w\nThere are more problems. Only the first %d are shown", problems, maxProblems)
	}
	if len(problems) > 0 {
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
			problem.Path = pointer(slices.Collect(place.JSONPointer.Tokens())...)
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
	return Problems{{Code: CodeSyntax, Message: strings.Join(strings.Fields(shortNames(err).Error()), " ")}}
}

// shortNames cuts the names in an error of the JSON library, which has the whole of a repeated one.
func shortNames(err error) error {
	syntax, ok := errors.AsType[*jsontext.SyntacticError](err)
	if !ok {
		return err
	}
	cut := *syntax
	cut.JSONPointer = jsontext.Pointer(pointer(slices.Collect(syntax.JSONPointer.Tokens())...))
	return &cut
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
	// Decoding refuses anchors that contain themselves or expand without end, so ordered can follow them.
	if err := doc.Decode(new(any)); err != nil {
		return nil, err
	}
	v, err := ordered(doc.Content[0])
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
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

// ordered is the value of n, with every object as Ordered.
func ordered(n *yaml.Node) (any, error) {
	switch n = target(n); n.Kind {
	case yaml.MappingNode:
		keys, err := mappingKeys(n)
		if err != nil {
			return nil, err
		}
		out := Ordered[any]{}
		for _, key := range keys {
			value, err := ordered(key.Value)
			if err != nil {
				return nil, err
			}
			out = append(out, Entry[any]{key.Name, value})
		}
		return out, nil
	case yaml.SequenceNode:
		out := []any{}
		for _, item := range n.Content {
			value, err := ordered(item)
			if err != nil {
				return nil, err
			}
			out = append(out, value)
		}
		return out, nil
	}
	var v any
	err := n.Decode(&v)
	return v, err
}

// mappingKeys lists the keys of a mapping as it reads from the top, with merged keys where their merge is. A key of the
// mapping itself replaces the value of a merged one, and the first of several merges wins.
func mappingKeys(n *yaml.Node) (Ordered[*yaml.Node], error) {
	var keys Ordered[*yaml.Node]
	at, own := map[string]int{}, set{}
	put := func(name string, value *yaml.Node, replace bool) {
		if i, ok := at[name]; !ok {
			at[name] = len(keys)
			keys = append(keys, Entry[*yaml.Node]{name, value})
		} else if replace {
			keys[i].Value = value
		}
	}
	for i := 0; i < len(n.Content); i += 2 {
		if key := n.Content[i]; key.Kind != yaml.ScalarNode || key.ShortTag() != "!!merge" {
			key = target(key)
			if key.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("line %d: a key is not a string", n.Content[i].Line)
			}
			if own[key.Value] {
				return nil, fmt.Errorf("line %d: the key %q is repeated", n.Content[i].Line, key.Value)
			}
			own[key.Value] = true
			put(key.Value, n.Content[i+1], true)
			continue
		}
		merged := target(n.Content[i+1])
		sources := []*yaml.Node{merged}
		if merged.Kind == yaml.SequenceNode {
			sources = merged.Content
		}
		for _, source := range sources {
			inherited, err := mappingKeys(target(source))
			if err != nil {
				return nil, err
			}
			for _, key := range inherited {
				put(key.Name, key.Value, false)
			}
		}
	}
	return keys, nil
}

func target(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}
