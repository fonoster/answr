package engine

import (
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strings"

	"github.com/fonoster/answr/spec"
)

const toolPrefix = "call_"

// Why a tool has no result.
var (
	errNotOffered = errors.New("the client doesn't offer it in tools")
	errNoResult   = errors.New("the client sent what the caller said next, and no result")
)

// newTag is what the tool call ids of a call have in common. It is short because OpenAI's ids have at most 32 characters, and
// LiveKit sends back a hash of a longer one.
func newTag() string { return strings.ToLower(rand.Text()[:20]) }

// toolID is the id of a tool call for the client. A retry has the same one, and no two calls of any conversation do.
func toolID(tag string, c spec.Call) string { return toolPrefix + tag + "_" + c.Call }

// tagOf is the tag of the conversation that a tool call is from, or "".
func tagOf(id string) string {
	id, ok := strings.CutPrefix(id, toolPrefix)
	tag, _, more := strings.Cut(id, "_")
	if !ok || !more {
		return ""
	}
	return tag
}

// argumentsOf is the JSON in a text that OpenAI's clients read.
func argumentsOf(c spec.Call) (string, error) {
	if c.Arguments == nil {
		return "{}", nil
	}
	data, err := json.Marshal(c.Arguments, json.Deterministic(true))
	return string(data), err
}

type declaredTool struct {
	Type     string `json:"type"`
	Name     string `json:"name"` // in Realtime
	Function struct {
		Name string `json:"name"`
	} `json:"function"` // in Chat Completions
}

// offered are the names of the functions in a list of tools.
func offered(list jsontext.Value) (map[string]bool, bool) {
	var tools []declaredTool
	if len(list) > 0 && json.Unmarshal(list, &tools) != nil {
		return nil, false
	}
	names := map[string]bool{}
	for _, t := range tools {
		if t.Type == "function" {
			names[t.Name+t.Function.Name] = true
		}
	}
	return names, true
}
