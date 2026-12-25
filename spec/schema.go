package spec

import (
	"bytes"
	"cmp"
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"github.com/fonoster/answr/internal/limit"
)

const (
	schemaBase     = "https://github.com/fonoster/answr/spec/0.1/"
	agentSchema    = schemaBase + "agent.schema.json"
	graphSchema    = schemaBase + "answr.schema.json"
	manifestSchema = schemaBase + "manifest.schema.json"
	liveSchema     = schemaBase + "live.schema.json"
	speechSchema   = schemaBase + "speech.schema.json"
	clipsSchema    = schemaBase + "recordings.schema.json"
	serverSchema   = schemaBase + "server.schema.json"
)

//go:embed agent.schema.json
var agentSchemaJSON []byte

//go:embed answr.schema.json
var graphSchemaJSON []byte

//go:embed manifest.schema.json
var manifestSchemaJSON []byte

//go:embed live.schema.json
var liveSchemaJSON []byte

//go:embed speech.schema.json
var speechSchemaJSON []byte

//go:embed recordings.schema.json
var clipsSchemaJSON []byte

//go:embed server.schema.json
var serverSchemaJSON []byte

var schemas = sync.OnceValue(func() map[string]*jsonschema.Schema {
	c := jsonschema.NewCompiler()
	c.RegisterVocabulary(&jsonschema.Vocabulary{URL: schemaBase + "lists", Compile: compileLists})
	c.AssertVocabs()
	files := map[string][]byte{
		agentSchema: agentSchemaJSON, graphSchema: graphSchemaJSON, manifestSchema: manifestSchemaJSON, liveSchema: liveSchemaJSON,
		speechSchema: speechSchemaJSON, clipsSchema: clipsSchemaJSON, serverSchema: serverSchemaJSON,
	}
	for url, data := range files {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			panic(err)
		}
		keepOne(doc)
		if err := c.AddResource(url, doc); err != nil {
			panic(err)
		}
	}
	compiled := map[string]*jsonschema.Schema{}
	for url := range files {
		compiled[url] = c.MustCompile(url)
	}
	return compiled
})

// breaksSchema gives the deepest place where doc breaks a schema.
func breaksSchema(schema string, doc any) (Problem, bool) {
	err := schemas()[schema].Validate(doc)
	if err == nil {
		return Problem{}, false
	}
	invalid, ok := err.(*jsonschema.ValidationError)
	if !ok {
		return Problem{Code: CodeSchema, Message: err.Error()}, true
	}
	worst := slices.MinFunc(leaves(invalid, 0), func(a, b leaf) int {
		return cmp.Or(
			comparePlaces(a.location, b.location),
			cmp.Compare(a.misfit, b.misfit),
			strings.Compare(a.message, b.message),
		)
	})
	return Problem{Code: CodeSchema, Path: pointer(worst.location...), Message: worst.message}, true
}

type leaf struct {
	location []string // not as a pointer: many leaves can be under one long key
	misfit   int      // how far the oneOf alternative it comes from is from fitting
	message  string
}

// comparePlaces puts the deepest place first, and then sorts by pointer.
func comparePlaces(a, b []string) int {
	return cmp.Or(cmp.Compare(len(b), len(a)), comparePointers(a, b))
}

// comparePointers compares two locations of the same depth as strings.Compare does their pointers.
func comparePointers(a, b []string) int {
	for i := range min(len(a), len(b)) {
		if a[i] == b[i] {
			continue
		}
		same := 0
		for same < min(len(a[i]), len(b[i])) && a[i][same] == b[i][same] {
			same++
		}
		last := i == len(a)-1
		return strings.Compare(pointerAt(a[i], same, last), pointerAt(b[i], same, last))
	}
	return 0
}

// pointerAt is what a pointer has for the byte i of a token, or after its end.
func pointerAt(token string, i int, last bool) string {
	switch {
	case i == len(token) && last:
		return ""
	case i == len(token):
		return "/"
	case token[i] == '~':
		return "~0"
	case token[i] == '/':
		return "~1"
	}
	return token[i : i+1]
}

func leaves(e *jsonschema.ValidationError, misfit int) []leaf {
	switch k := e.ErrorKind.(type) {
	case *kind.PropertyNames:
		return []leaf{newLeaf(e, misfit, badName(k.Property))}
	case *kind.AdditionalProperties:
		slices.Sort(k.Properties)
		for i, name := range k.Properties {
			k.Properties[i] = limit.Short(name)
		}
	case *kind.Pattern:
		k.Got = limit.Short(k.Got)
	case *kind.OneOf:
		var all []leaf
		for _, cause := range e.Causes {
			all = append(all, leaves(cause, misfitKeys(cause))...)
		}
		if len(all) > 0 {
			return all
		}
	}
	if len(e.Causes) == 0 {
		alone := *e
		alone.InstanceLocation = nil
		return []leaf{newLeaf(e, misfit, strings.TrimPrefix(alone.Error(), "at '': "))}
	}
	var all []leaf
	for _, cause := range e.Causes {
		all = append(all, leaves(cause, misfit)...)
	}
	return all
}

func badName(name string) string { return fmt.Sprintf("bad name %q", limit.Short(name)) }

func newLeaf(e *jsonschema.ValidationError, misfit int, message string) leaf {
	return leaf{e.InstanceLocation, misfit, message}
}

// misfitKeys counts the keys that are missing or not allowed. A step fails every alternative of its oneOf, and the one
// with the fewest is the one its author meant, so its message is the useful one.
func misfitKeys(e *jsonschema.ValidationError) int {
	n := 0
	switch k := e.ErrorKind.(type) {
	case *kind.Required:
		n = len(k.Missing)
	case *kind.AdditionalProperties:
		n = len(k.Properties)
	}
	for _, cause := range e.Causes {
		n += misfitKeys(cause)
	}
	return n
}
