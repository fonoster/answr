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

func (t *turn) say(line string) { t.speak(t.render(t.caseOf(line))) }

func (t *turn) sayIfAny(line string) {
	if line != "" {
		t.say(line)
	}
}

// speak says a line in one of its wordings.
func (t *turn) speak(line spec.Say) {
	if ways := t.wordings(line); len(ways) > 1 {
		line.Text = t.pick(line.Line, ways)
		t.saidOnce(line.Text)
	}
	t.speakAsIs(line)
}

// pick draws one of the wordings that were said the fewest times. One that is recorded goes first.
func (t *turn) pick(line string, ways []spec.Way) string {
	fewest := t.state.Said[slices.MinFunc(ways, func(a, b spec.Way) int { return cmp.Compare(t.state.Said[a.Text], t.state.Said[b.Text]) }).Text]
	ways = slices.DeleteFunc(slices.Clone(ways), func(w spec.Way) bool { return t.state.Said[w.Text] > fewest })
	if slices.ContainsFunc(ways, t.recorded) {
		ways = slices.DeleteFunc(ways, func(w spec.Way) bool { return !t.recorded(w) })
	}
	total := 0
	for _, w := range ways {
		total += w.Weight
	}
	at := t.draw(line, total)
	return ways[slices.IndexFunc(ways, func(w spec.Way) bool { at -= w.Weight; return at < 0 })].Text
}

func (t *turn) recorded(w spec.Way) bool { return t.graph.Recorded == nil || t.graph.Recorded(w.Text) }

func (t *turn) saidOnce(text string) {
	if t.state.Said == nil {
		t.state.Said = map[string]int{}
	}
	t.state.Said[text]++
}

func (t *turn) speakAsIs(line spec.Say) {
	t.effects = append(t.effects, line)
	t.state.Reply = append(t.state.Reply, line)
}

// wordings are what a line can be, with its `text`. One with other values than the `text` is left out: a yes must never agree
// to something that wasn't said.
func (t *turn) wordings(line spec.Say) []spec.Way {
	l := t.graph.Lines[line.Line]
	if t.graph.Policy.Variety == 0 || len(l.Ways) == 0 {
		return nil
	}
	ways := filled(t.graph, l, l.Ways, line.Values)
	if !slices.ContainsFunc(ways, func(w spec.Way) bool { return w.Text == line.Text }) {
		ways = append([]spec.Way{{Text: line.Text, Weight: slices.MaxFunc(l.Ways, byWeight).Weight}}, ways...)
	}
	return ways
}

func byWeight(a, b spec.Way) int { return cmp.Compare(a.Weight, b.Weight) }

func filled(g *spec.Graph, l spec.Line, ways []spec.Way, values spec.Values) []spec.Way {
	var out []spec.Way
	for _, way := range ways {
		if slices.Equal(slotsIn(way.Text), slotsIn(l.Text)) {
			way.Text, _ = fillIn(g, way.Text, values)
			out = append(out, way)
		}
	}
	return out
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
// itself, for each wording, so it gives the most usual wordings, whole, for up to most texts. The others are spoken live.
func OtherTexts(g *spec.Graph, line string, most int) []string {
	l := g.Lines[line]
	slots := slotsIn(l.Text)
	if g.Policy.Variety == 0 || len(slots) > 0 && most == 0 {
		return nil
	}
	seen := map[string]bool{}
	for _, text := range Texts(g, line, 1000) {
		seen[text] = true
	}
	var texts []string
	usual := func(a, b spec.Way) int { return byWeight(b, a) }
	for _, way := range slices.Concat(slices.SortedStableFunc(slices.Values(l.Ways), usual), slices.SortedStableFunc(slices.Values(l.Closing), usual)) {
		if !slices.Equal(slotsIn(way.Text), slots) {
			continue
		}
		more := slices.DeleteFunc(textsOf(g, way.Text, 1000), func(text string) bool { return seen[text] })
		if len(slots) > 0 && len(texts)+len(more) > most {
			continue
		}
		for _, text := range more {
			seen[text] = true
		}
		texts = append(texts, more...)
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

// OnlyRecorded is the graph without the wordings and cases that have no recording, for a voice that can't say anything else: the caller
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
		line.Cases = slices.DeleteFunc(slices.Clone(line.Cases), func(c spec.Case) bool { return missing(spec.Way{Text: g.Lines[c.Line].Text}) })
		lines[id] = line
	}
	only := *g
	only.Lines = lines
	return &only
}
