// Package jsonpatch applies the JSON Patch operations that conformance cases use: add, remove and replace.
package jsonpatch

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strconv"
)

// Patch is one operation.
type Patch struct {
	Op    string           `json:"op"`
	Path  jsontext.Pointer `json:"path"`
	Value any              `json:"value"`
}

// Apply gives a JSON document with the patches applied in order.
func Apply(data []byte, patches ...Patch) ([]byte, error) {
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	for _, p := range patches {
		var err error
		if doc, err = p.apply(doc, slices.Collect(p.Path.Tokens())); err != nil {
			return nil, fmt.Errorf("%s %s: %w", p.Op, p.Path, err)
		}
	}
	return json.Marshal(doc)
}

func (p Patch) apply(at any, path []string) (any, error) {
	if len(path) == 0 {
		return nil, errors.New("can't patch the whole document")
	}
	key, last := path[0], len(path) == 1
	switch at := at.(type) {
	case map[string]any:
		child, exists := at[key]
		if !exists && (!last || p.Op != "add") {
			return nil, fmt.Errorf("no key %q", key)
		}
		if !last {
			child, err := p.apply(child, path[1:])
			at[key] = child
			return at, err
		}
		switch p.Op {
		case "add", "replace":
			at[key] = p.Value
		case "remove":
			delete(at, key)
		default:
			return nil, fmt.Errorf("unknown op %q", p.Op)
		}
		return at, nil
	case []any:
		if key == "-" && last && p.Op == "add" {
			return append(at, p.Value), nil
		}
		i, err := strconv.Atoi(key)
		if err != nil || i < 0 || i > len(at) || i == len(at) && (!last || p.Op != "add") {
			return nil, fmt.Errorf("no index %q", key)
		}
		if !last {
			at[i], err = p.apply(at[i], path[1:])
			return at, err
		}
		switch p.Op {
		case "add":
			return slices.Insert(at, i, p.Value), nil
		case "replace":
			at[i] = p.Value
			return at, nil
		case "remove":
			return slices.Delete(at, i, i+1), nil
		}
		return nil, fmt.Errorf("unknown op %q", p.Op)
	}
	return nil, fmt.Errorf("nothing under %q", key)
}
