package core

import (
	"fmt"
	"regexp"
	"strconv"
	"unicode"

	"github.com/fonoster/answr/spec"
)

var placeholder = regexp.MustCompile(`\{([^{}]*)\}`)

func (t *turn) say(line string) { t.speak(t.render(line)) }

func (t *turn) sayIfAny(line string) {
	if line != "" {
		t.say(line)
	}
}

func (t *turn) speak(line spec.Say) {
	t.effects = append(t.effects, line)
	t.state.Reply = append(t.state.Reply, line)
}

// render fills in a line with the values of now.
func (t *turn) render(id string) spec.Say {
	line := t.graph.Lines[id]
	var used spec.Values
	text := placeholder.ReplaceAllStringFunc(line.Text, func(name string) string {
		slot := name[1 : len(name)-1]
		value, ok := t.state.Task.Slots[slot]
		if !ok {
			return "" // only when the host or a tool left it out
		}
		put(&used, slot, value)
		return t.spoken(slot, value)
	})
	return spec.Say{Line: id, Values: used, Text: capitalize(text)}
}

func (t *turn) spoken(slot string, value any) string {
	text := fmt.Sprint(value)
	if number, ok := value.(float64); ok {
		text = strconv.FormatFloat(number, 'f', -1, 64)
	}
	if say := t.graph.Entities[t.graph.Slots[slot].Entity].Values[text].Say; say != "" {
		return say
	}
	return text
}

// capitalize puts the first letter in upper case, also after a sign such as "¿". A text that starts with a digit stays.
func capitalize(text string) string {
	for i, r := range text {
		if unicode.IsLetter(r) {
			return text[:i] + string(unicode.ToUpper(r)) + text[i+len(string(r)):]
		}
		if unicode.IsDigit(r) {
			break
		}
	}
	return text
}

func slotsIn(line spec.Line) []string {
	var slots []string
	for _, match := range placeholder.FindAllStringSubmatch(line.Text, -1) {
		slots = append(slots, match[1])
	}
	return slots
}
