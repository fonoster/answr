package speech

import (
	"strings"
	"unicode/utf8"

	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

const (
	// msPerCharacter guesses how long a sentence is while its sound still comes.
	msPerCharacter = 60
	// A caller who says "yes" over the last words of a question has heard it: "Would that work?"
	lastWords = 3
)

// utterance is one reply as sound, and when its parts play. The client gets the sound faster than it plays, so what was heard
// comes from the clock.
type utterance struct {
	id        int
	sentences []sentence
	parts     []part
	sent      bool  // there is no more sound to send
	stopped   bool  // the caller spoke over it, or the client canceled it
	stop      int64 // when
	cut       int64 // how much the client says it played, in ms. -1 when it didn't say
	spare     bool  // it took the place of a reply whose voice failed
	after     int64 // when what came before it has played
}

type sentence struct {
	text  string
	retry bool
	ms    int64
	whole bool // ms is all of it
}

// part is sound with no gap.
type part struct{ from, to int64 }

func sentencesOf(steps []session.Step) []sentence {
	var out []sentence
	for _, step := range steps {
		for _, effect := range step.Effects {
			if say, ok := effect.(spec.Say); ok {
				out = append(out, sentence{text: say.Text, retry: step.IsRetry()})
			}
		}
	}
	return out
}

func (u *utterance) add(sentence int, ms, now int64) {
	u.sentences[sentence].ms += ms
	if n := len(u.parts); n > 0 && u.parts[n-1].to >= now {
		u.parts[n-1].to += ms
		return
	}
	from := max(now, u.after)
	u.parts = append(u.parts, part{from, from + ms})
}

// played is how much had played at a time, in ms.
func (u *utterance) played(at int64) int64 {
	if u.stopped {
		at = min(at, u.stop)
	}
	var ms int64
	for _, p := range u.parts {
		ms += max(0, min(at, p.to)-p.from)
	}
	if u.cut >= 0 {
		ms = min(ms, u.cut)
	}
	return ms
}

// end is when the last of its sound stopped, or 0 without any.
func (u *utterance) end() int64 {
	switch {
	case u.stopped:
		return u.stop
	case len(u.parts) == 0:
		return 0
	}
	return u.parts[len(u.parts)-1].to
}

// playing says that some of it is still to be heard.
func (u *utterance) playing(now int64) bool {
	return !u.stopped && (!u.sent || now < u.end())
}

// words are those of each sentence that had played at a time.
func (u *utterance) words(at int64) [][]string {
	left := u.played(at)
	out := make([][]string, len(u.sentences))
	for i, s := range u.sentences {
		all, ms := strings.Fields(s.text), s.ms
		if !s.whole {
			ms = max(ms+1, int64(utf8.RuneCountInString(s.text))*msPerCharacter)
		}
		if left < ms {
			out[i] = all[:int64(len(all))*left/ms]
			break
		}
		out[i], left = all, left-ms
	}
	return out
}

// text is what had played at a time.
func (u *utterance) text(at int64) string {
	var all []string
	for _, words := range u.words(at) {
		all = append(all, words...)
	}
	return strings.Join(all, " ")
}

// heard says that the caller had heard enough at a time to answer: the last sentence, all but its last words. That is where the
// question is. After a voice that failed, the question is still not heard.
func (u *utterance) heard(at int64) bool {
	if u.spare {
		return false
	}
	words := u.words(at)
	for i := len(u.sentences) - 1; i >= 0; i-- {
		if !u.sentences[i].retry {
			return len(words[i]) >= max(1, len(strings.Fields(u.sentences[i].text))-lastWords)
		}
	}
	return true
}
