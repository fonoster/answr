package core

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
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

// speak says a line, in other words than before when the graph has them.
func (t *turn) speak(line spec.Say) {
	if texts := t.wordings(line); len(texts) > 1 {
		if t.state.Said == nil {
			t.state.Said = map[string]int{}
		}
		line.Text = slices.MinFunc(texts, func(a, b string) int { return cmp.Compare(t.state.Said[a], t.state.Said[b]) })
		t.state.Said[line.Text]++
	}
	t.speakAsIs(line)
}

func (t *turn) speakAsIs(line spec.Say) {
	t.effects = append(t.effects, line)
	t.state.Reply = append(t.state.Reply, line)
}

// wordings are what a line can be, its `text` first and then the most usual. One with other values than the `text` is left
// out: a yes must never agree to something that wasn't said.
func (t *turn) wordings(line spec.Say) []string {
	texts := []string{line.Text}
	if t.graph.Policy.Variety == 0 {
		return texts
	}
	l := t.graph.Lines[line.Line]
	ways := slices.SortedStableFunc(slices.Values(l.Ways), func(a, b spec.Way) int { return cmp.Compare(b.Weight, a.Weight) })
	for _, way := range ways {
		if !slices.Equal(slotsIn(way.Text), slotsIn(l.Text)) {
			continue
		}
		if text, _ := fillIn(t.graph, way.Text, line.Values); !slices.Contains(texts, text) {
			texts = append(texts, text)
		}
	}
	return texts
}

// render fills in a line with the values of now.
func (t *turn) render(id string) spec.Say {
	text, used := fillIn(t.graph, t.graph.Lines[id].Text, t.state.Task.Slots)
	return spec.Say{Line: id, Values: used, Text: text}
}

func fillIn(g *spec.Graph, text string, values spec.Values) (filled string, used spec.Values) {
	filled = placeholder.ReplaceAllStringFunc(text, func(name string) string {
		slot := name[1 : len(name)-1]
		value, ok := values[slot]
		if !ok {
			return "" // only when the host or a tool left it out
		}
		put(&used, slot, value)
		return spoken(g, slot, value)
	})
	return capitalize(filled), used
}

func (t *turn) spoken(slot string, value any) string { return spoken(t.graph, slot, value) }

func spoken(g *spec.Graph, slot string, value any) string {
	text := fmt.Sprint(value)
	if number, ok := value.(float64); ok {
		text = strconv.FormatFloat(number, 'f', -1, 64)
	}
	if say := g.Entities[g.Slots[slot].Entity].Values[text].Say; say != "" {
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

// Texts gives everything that a line can be once it has its values, for recordings. It gives nothing when a value can be
// anything, such as a name, or when there are more than most.
func Texts(g *spec.Graph, line string, most int) []string {
	return textsOf(g, g.Lines[line].Text, most)
}

func textsOf(g *spec.Graph, line string, most int) []string {
	texts := []string{line}
	for _, slot := range slotsIn(line) {
		values := g.Entities[g.Slots[slot].Entity].Values
		if len(values) == 0 || len(texts)*len(values) > most {
			return nil
		}
		var filled []string
		for _, text := range texts {
			for _, value := range slices.Sorted(maps.Keys(values)) {
				filled = append(filled, strings.ReplaceAll(text, "{"+slot+"}", spoken(g, slot, value)))
			}
		}
		texts = filled
	}
	for i := range texts {
		texts[i] = capitalize(texts[i])
	}
	return texts
}

// OtherTexts gives the other wordings of a line, for recordings. Those of a line with values are as many again as the line
// itself, for each wording, so it gives them only for up to most: the others are spoken live.
func OtherTexts(g *spec.Graph, line string, most int) []string {
	l := g.Lines[line]
	slots := slotsIn(l.Text)
	if g.Policy.Variety == 0 || len(slots) > 0 && (most == 0 || Texts(g, line, most) == nil) {
		return nil
	}
	seen := map[string]bool{}
	for _, text := range Texts(g, line, most) {
		seen[text] = true
	}
	var texts []string
	for _, way := range slices.Concat(l.Ways, l.Closing) {
		if !slices.Equal(slotsIn(way.Text), slots) {
			continue
		}
		for _, text := range textsOf(g, way.Text, most) {
			if !seen[text] {
				seen[text] = true
				texts = append(texts, text)
			}
		}
	}
	return texts
}

// slotsIn are the slots that a text uses, once each and in order.
func slotsIn(text string) []string {
	var slots []string
	for _, match := range placeholder.FindAllStringSubmatch(text, -1) {
		slots = append(slots, match[1])
	}
	slices.Sort(slots)
	return slices.Compact(slots)
}

// OnlyRecorded is the graph without the wordings that have no recording, for a voice that can't say anything else: the caller
// would hear nothing. The `text` of a line always stays.
func OnlyRecorded(g *spec.Graph, recorded func(text string) bool) *spec.Graph {
	const most = 1000
	missing := func(way spec.Way) bool {
		texts := textsOf(g, way.Text, most)
		return texts == nil || slices.ContainsFunc(texts, func(text string) bool { return !recorded(text) })
	}
	lines := maps.Clone(g.Lines)
	for id, line := range lines {
		line.Ways = slices.DeleteFunc(slices.Clone(line.Ways), missing)
		line.Closing = slices.DeleteFunc(slices.Clone(line.Closing), missing)
		lines[id] = line
	}
	only := *g
	only.Lines = lines
	return &only
}
