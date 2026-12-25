package spec

import (
	"slices"
	"strconv"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// The library keeps an error of about 1.5 KB for everything wrong in a document, and a small file can have a million bad
// items. Only one place is reported, so three of its keywords are replaced by ours, which check the same and keep only the
// item with the deepest place. The published schemas have the standard ones.
const (
	itemsKeyword  = "answr-items"
	valuesKeyword = "answr-additionalProperties"
	namesKeyword  = "answr-propertyNames"
)

// keepOne renames the keywords of a schema that apply to any number of items, keys or names.
func keepOne(schema any) {
	s, ok := schema.(map[string]any)
	if !ok {
		return // true or false
	}
	for key, value := range s {
		switch key {
		case "properties", "$defs":
			for _, child := range value.(map[string]any) {
				keepOne(child)
			}
		case "allOf", "anyOf", "oneOf":
			for _, child := range value.([]any) {
				keepOne(child)
			}
		case "items", "additionalProperties", "propertyNames", "not", "if", "then", "else":
			keepOne(value)
		}
	}
	for standard, ours := range map[string]string{
		"items": itemsKeyword, "additionalProperties": valuesKeyword, "propertyNames": namesKeyword,
	} {
		if child, ok := s[standard].(map[string]any); ok {
			delete(s, standard)
			s[ours] = child
		}
	}
}

// lists are our keywords in one schema. Those it doesn't have are nil.
type lists struct {
	items, values, names *jsonschema.Schema
	properties           map[string]any // values is not for these
}

func compileLists(ctx *jsonschema.CompilerContext, schema map[string]any) (jsonschema.SchemaExt, error) {
	var l lists
	for keyword, to := range map[string]**jsonschema.Schema{itemsKeyword: &l.items, valuesKeyword: &l.values, namesKeyword: &l.names} {
		if _, ok := schema[keyword]; ok {
			*to = ctx.Enqueue([]string{keyword})
		}
	}
	if l.items == nil && l.values == nil && l.names == nil {
		return nil, nil
	}
	l.properties, _ = schema["properties"].(map[string]any)
	return l, nil
}

func (l lists) Validate(ctx *jsonschema.ValidatorContext, v any) {
	var worst worstItem
	switch v := v.(type) {
	case []any:
		if l.items != nil {
			for i, item := range v {
				worst.add(ctx.Validate(l.items, item, []string{strconv.Itoa(i)}))
			}
		}
	case map[string]any:
		if l.values != nil {
			for name, value := range v {
				if _, ok := l.properties[name]; !ok {
					worst.add(ctx.Validate(l.values, value, []string{name}))
				}
			}
		}
		if l.names != nil {
			l.addWorstName(ctx, v)
		}
	}
	worst.addTo(ctx)
}

// addWorstName adds an error for the bad name whose message sorts first. The place of all of them is the object.
func (l lists) addWorstName(ctx *jsonschema.ValidatorContext, obj map[string]any) {
	worst, message := "", ""
	for name := range obj {
		if m := badName(name); (message == "" || m < message) && l.names.Validate(name) != nil {
			worst, message = name, m
		}
	}
	if message != "" {
		ctx.AddError(&kind.PropertyNames{Property: worst})
	}
}

// worstItem is the error of the item with the place to report, out of all the items of a list or object. Without the others,
// misfitKeys counts fewer keys for a step. That could only matter if two alternatives of a oneOf said different things about
// one place in the same list, and none do.
type worstItem struct {
	err   *jsonschema.ValidationError
	place []string
}

func (w *worstItem) add(err error) {
	if err == nil {
		return
	}
	e := err.(*jsonschema.ValidationError)
	if place := deepest(e); w.err == nil || comparePlaces(place, w.place) < 0 {
		w.err, w.place = e, place
	}
}

func (w *worstItem) addTo(ctx *jsonschema.ValidatorContext) {
	if w.err != nil {
		ctx.AddErr(w.err)
	}
}

// deepest is the place of e that breaksSchema would report.
func deepest(e *jsonschema.ValidationError) []string {
	if len(e.Causes) == 0 {
		return e.InstanceLocation
	}
	places := make([][]string, len(e.Causes))
	for i, cause := range e.Causes {
		places[i] = deepest(cause)
	}
	return slices.MinFunc(places, comparePlaces)
}
