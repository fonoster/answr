// Package notes keeps what the components of a call found, and decides from it when the caller is done.
package notes

import (
	"cmp"
	"log/slog"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/fonoster/answr/spec"
)

// Note is what one component found in a call. It has one of Words and Reading.
type Note struct {
	By      string        `json:"by"`          // the component that wrote it: Typed, Speech or Intent
	At      int64         `json:"at,omitzero"` // when it came, in ms on the clock of the host
	Words   *Words        `json:"words,omitzero"`
	Reading *spec.Reading `json:"reading,omitzero"`
	About   int           `json:"about,omitzero"` // how many notes a reading has read. 0 is all before it
}

// The components.
const (
	Typed  = "typed"
	Speech = "speech" // speech to text
	Intent = "intent"
)

// How long the caller is quiet before a spoken turn ends, in ms since the last new word came.
const (
	Pause   = 1000 // when the reading is complete. A recognizer can be silent for half a second while the caller speaks
	Silence = 1500 // when it isn't
)

// Words are what the caller said.
type Words struct {
	Text     string `json:"text"`
	Start    int64  `json:"start,omitzero"`    // of Speech: where its audio starts. Later words with the same start correct these
	Ended    bool   `json:"ended,omitzero"`    // of Speech: the recognizer believes that the caller is done. The words are read again, and end the turn at once if they are complete
	Unsure   bool   `json:"unsure,omitzero"`   // with Ended: the caller can still go on. The recognizer tells later when it is sure
	Deciding bool   `json:"deciding,omitzero"` // of Speech: a yes to what we asked last can book. The caller then gets the time to go on, unless the recognizer is sure
	Final    bool   `json:"final,omitzero"`    // the host knows that the caller is done, as with typed text. The reading is then always complete
	Unheard  bool   `json:"unheard,omitzero"`  // the host knows that the last reply never reached the caller. It changes nothing in the reading
}

// Call has the notes of a call, in the order in which they came. The zero Call has none.
// Its methods change nothing: With gives another Call.
type Call struct {
	notes []Note
	open  int    // where the open turn starts
	heard *Words // the last spoken words that a turn took
	last  string // what the caller said in the last turn
}

// With gives a call that also has n.
func (c Call) With(n Note) Call {
	c.notes = append(slices.Clip(c.notes), clone(n)) // Clip, or two calls that grow from this one would share the new note
	return c
}

// Words are what the caller has said in the open turn. Typed words replace all that came before them, since a host sends
// the sentence again as it grows. Spoken words replace only those they correct.
func (c Call) Words() Words { return c.turn().words }

// Before is what the caller said in the turn before the open one.
func (c Call) Before() string { return c.last }

// Len is how many notes there are.
func (c Call) Len() int { return len(c.notes) }

// Unread says that the open turn has words that no reading is about.
func (c Call) Unread() bool {
	t := c.turn()
	return t.any && t.reading == nil
}

// Complete says that the words of the open turn were read, and are a whole sentence.
func (c Call) Complete() bool {
	t := c.turn()
	return t.reading != nil && t.reading.Complete
}

// Last is when the last note came, or 0.
func (c Call) Last() int64 {
	if len(c.notes) == 0 {
		return 0
	}
	return c.notes[len(c.notes)-1].At
}

// Notes gives a copy of the notes.
func (c Call) Notes() []Note {
	out := slices.Clone(c.notes)
	for i, n := range out {
		out[i] = clone(n)
	}
	return out
}

// LogValue keeps what the caller said out of logs.
func (c Call) LogValue() slog.Value { return slog.GroupValue(slog.Int("notes", len(c.notes))) }

// Next is the turn. When the caller is done it gives what they said, and a Call whose next words open a new turn. It gives
// nil to wait, and then again says when to ask next if no other note comes. 0 is never.
func Next(c Call, now int64) (next Call, h *spec.Heard, again int64) {
	t := c.turn()
	if t.reading == nil {
		return c, nil, 0
	}
	wait := int64(Silence)
	if t.reading.Complete {
		wait = 0
		if t.spoken && !t.words.done() {
			wait = Pause
		}
	}
	if done := t.at + wait; now < done {
		return c, nil, done
	}
	c.open, c.last = len(c.notes), t.words.Text
	if t.last != nil {
		c.heard = t.last
	}
	h = &spec.Heard{Text: t.words.Text, Unheard: t.words.Unheard, Reading: *t.reading}
	h.Reading.Complete = true
	return c, h, 0
}

// turn is the open turn.
type turn struct {
	words   Words
	any     bool // there are words, which typed ones are even without a text
	spoken  bool
	at      int64         // when the last new word came
	reading *spec.Reading // nil when none is about these words
	last    *Words        // the last spoken words, as they came
}

func (c Call) turn() turn {
	var t turn
	var parts []Words
	changed := 0 // the note with the last change
	for i, n := range c.notes[c.open:] {
		switch {
		case n.Words != nil && n.By == Speech:
			w := *n.Words
			if c.heard != nil && w.Start <= c.heard.Start {
				if w.Start < c.heard.Start {
					continue
				}
				w.Text = rest(w.Text, c.heard.Text)
			}
			if t.last == nil || n.Words.Start >= t.last.Start {
				t.last = n.Words
			}
			if j := slices.IndexFunc(parts, func(p Words) bool { return p.Start == w.Start }); j >= 0 {
				parts[j] = w
			} else {
				parts = append(parts, w)
			}
			said := joined(parts)
			if said.Text != t.words.Text || said.Ended && !t.words.Ended {
				if !SameWords(said.Text, t.words.Text) {
					t.at = n.At
				}
				t.reading, changed = nil, c.open+i+1
			}
			t.words, t.spoken = said, true
		case n.Words != nil:
			parts = nil
			t.words, t.spoken, t.at, t.reading, changed = *n.Words, false, n.At, nil, c.open+i+1
		case n.Reading != nil && changed > 0 && (n.About == 0 || n.About >= changed):
			t.reading = n.Reading
		}
	}
	t.any = changed > 0 && !(t.spoken && t.words.Text == "") // a recognizer can take back what it heard
	if !t.any {
		t.reading = nil
	}
	return t
}

// done says that the turn needs no pause after these words.
func (w Words) done() bool { return w.Ended && !(w.Unsure && w.Deciding) }

func joined(parts []Words) Words {
	var out Words
	var texts []string
	for _, p := range parts {
		if text := strings.TrimSpace(p.Text); text != "" {
			texts = append(texts, text)
			out.Unheard, out.Deciding = out.Unheard || p.Unheard, out.Deciding || p.Deciding
			out.Ended, out.Unsure = p.Ended, p.Unsure
		}
	}
	out.Text = strings.Join(texts, " ")
	return out
}

// rest is what a recognizer added after words that a turn took already, although it corrected some of them: "at nine" when
// "Four Friday" became "For Friday at nine". It is "" for a mere correction: those words had their answer, and a "yes" can't
// count twice. So it is also "" when no word is left of those that were taken, since nobody knows then where the new ones start.
func rest(text, taken string) string {
	now, before := strings.Fields(text), strings.Fields(taken)
	if len(before) == 0 {
		return strings.TrimSpace(text)
	}
	end, left := lastAlike(now, before)
	if end == 0 {
		return ""
	}
	return strings.Join(now[min(end+left, len(now)):], " ")
}

// lastAlike puts the words that were taken next to those of now, in order, where most of them are the same. It gives where the
// last one of them ends, and how many were taken after it.
func lastAlike(now, before []string) (end, left int) {
	type match struct{ score, end, left int }
	better := func(a, b match) bool { // on a tie, the one that leaves more words of now
		return cmp.Or(cmp.Compare(a.score, b.score), cmp.Compare(b.end, a.end), cmp.Compare(b.left, a.left)) > 0
	}
	row := make([]match, len(now)+1) // by how many words of now
	for _, word := range before {
		last := match{} // for one word of now less, and without this word
		for i := range row {
			without := row[i]
			best := without
			if best.score > 0 {
				best.left++
			}
			if i > 0 {
				if s := alike(now[i-1], word); s > 0 && better(match{last.score + s, i, 0}, best) {
					best = match{last.score + s, i, 0}
				}
				if better(row[i-1], best) {
					best = row[i-1]
				}
			}
			row[i], last = best, without
		}
	}
	best := row[len(now)]
	return best.end, best.left
}

// alike says how much two words are the same: a recognizer corrects "Four" to "For", and "check" to "checkup".
func alike(a, b string) int {
	a, b = plain(a), plain(b)
	const start = 2
	x, y := []rune(a), []rune(b)
	switch {
	case a == b:
		return 3
	case len(x) >= start && len(y) >= start && slices.Equal(x[:start], y[:start]):
		return 2
	}
	return 0
}

// plain is a word in lower case without punctuation and accents. A recognizer can correct "si" to "Sí".
func plain(word string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, norm.NFD.String(strings.ToLower(bare(word))))
}

// SameWords says that two texts differ at most in case and punctuation.
func SameWords(a, b string) bool {
	return slices.EqualFunc(strings.Fields(a), strings.Fields(b), func(a, b string) bool { return strings.EqualFold(bare(a), bare(b)) })
}

// bare is a word without its punctuation, which recognizers add late.
func bare(word string) string { return strings.TrimFunc(word, unicode.IsPunct) }

func clone(n Note) Note {
	n.Words, n.Reading = copied(n.Words), copied(n.Reading)
	if r := n.Reading; r != nil {
		r.Intents, r.Values = slices.Clone(r.Intents), slices.Clone(r.Values)
		for i, v := range r.Values {
			r.Values[i].Slot, r.Values[i].Problem = copied(v.Slot), copied(v.Problem)
		}
	}
	return n
}

func copied[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
