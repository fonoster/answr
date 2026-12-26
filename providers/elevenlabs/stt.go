package elevenlabs

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/coder/websocket"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/internal/speech"
)

const (
	chunkMs = 100 // the shortest that ElevenLabs recommends

	// lagMs is how much later than the words their text can come, since ElevenLabs hears about a second at a time and tells no
	// times for them. Too much only makes the agent ask again. Too little makes a "yes" to the last question answer the next.
	lagMs = 1000

	// silenceMs of silence commit the words. A commit ends a turn, so less than notes.Pause would cut callers off.
	silenceMs = 1500

	// seemsDone is the probability that is enough to tell that the caller may be done. The words then have to look complete too,
	// so it can be low.
	seemsDone = "0.5"
)

// predicts is the model that also tells when the caller is done. The others refuse to be asked.
const predicts = "scribe_v3_live"

// STT is a providers.STT. Many streams can run at once.
type STT struct {
	api                    *speech.Provider
	pingEvery, pongTimeout time.Duration
}

var _ providers.STT = (*STT)(nil)

// NewSTT makes no request. The Model of c isn't used: Listen has it.
func NewSTT(c Config) (*STT, error) {
	api, err := speech.New(name, cmp.Or(c.BaseURL, address), c.Key)
	if err != nil {
		return nil, err
	}
	// ElevenLabs closes a connection after 15 seconds without a message, and a ping isn't one.
	return &STT{api: api, pingEvery: 5 * time.Second, pongTimeout: 5 * time.Second}, nil
}

// CanHear says that a model hears while the caller speaks. The others, such as scribe_v2, only take whole recordings.
func CanHear(model string) bool {
	return strings.HasPrefix(model, "scribe_") && (strings.HasSuffix(model, "_live") || strings.HasSuffix(model, "_realtime"))
}

// Listen opens a stream with a realtime model, such as scribe_v3_live.
func (s *STT) Listen(ctx context.Context, l providers.Listen) (providers.Stream, error) {
	rates := []int{8000, 16000, 22050, 24000, 44100, 48000}
	switch {
	case !CanHear(l.Model):
		return nil, s.api.BadRequest("the model must be a realtime one, such as scribe_v3_live")
	case l.Rate <= 0:
		return nil, s.api.BadRequest("the rate is missing")
	case !slices.Contains(rates, l.Rate):
		return nil, s.api.BadRequest(fmt.Sprintf("it can't hear %d samples per second, only %v", l.Rate, rates))
	}
	query := url.Values{"model_id": {l.Model}, "audio_format": {fmt.Sprintf("pcm_%d", l.Rate)},
		"commit_strategy": {"vad"}, "vad_silence_threshold_secs": {strconv.FormatFloat(silenceMs/1000.0, 'g', -1, 64)}}
	if l.Model == predicts {
		query.Set("commit_strategy", "turn_prediction")
		query.Set("eager_end_of_turn_threshold", seemsDone)
	}
	if language, _, _ := strings.Cut(l.Language, "-"); language != "" { // "es-MX" is "es" here
		query.Set("language_code", language)
	}
	audio := func(pcm []byte, commit bool) speech.Message {
		data, _ := json.Marshal(chunk{"input_audio_chunk", pcm, commit, l.Rate}) // nothing in it can fail
		return speech.Message{Kind: websocket.MessageText, Data: data}
	}
	seg := &segment{language: l.Language, last: -1}
	return s.api.Listen(ctx, speech.Hearing{
		Request: speech.Request{Path: "v1/speech-to-text/realtime", Query: query, KeyHeader: "xi-api-key", RequestIDHeader: "request-id", ReadFailure: readFailure},
		Rate:    l.Rate, ChunkMs: chunkMs, PingEvery: s.pingEvery, PongTimeout: s.pongTimeout,
		Audio:    func(pcm []byte) speech.Message { return audio(pcm, false) },
		Finalize: []speech.Message{audio(nil, true)},
		Silence:  true,
		Receive:  seg.receive,
	})
}

type chunk struct {
	Type   string `json:"message_type"`
	Audio  []byte `json:"audio_base_64"`
	Commit bool   `json:"commit"`
	Rate   int    `json:"sample_rate"`
}

// segment is what the caller has said since the last commit.
type segment struct {
	language string
	said     string // its last text
	open     bool   // it had words, also when ElevenLabs took them back
	ended    bool   // the caller seems to be done
	start    int
	last     int // the start of the segment before
}

type message struct {
	Type      string `json:"message_type"`
	SessionID string `json:"session_id"`
	Text      string `json:"text"`
	Error     string `json:"error"`
}

// receive takes a message of ElevenLabs. A type that it doesn't use, such as a warning, changes nothing.
func (s *segment) receive(data []byte, heardMs int) (_ *providers.Transcript, id string, _ *providers.Error) {
	var m message
	if json.Unmarshal(data, &m) != nil {
		return nil, "", &providers.Error{Kind: providers.KindBadAnswer, Message: "a message isn't what the API promises"}
	}
	final, ended := false, false
	switch m.Type {
	case "partial_transcript":
		ended = s.ended && sameWords(m.Text, s.said) // only new words take it back, and turn_resumed can come after them
	case "eager_end_of_turn":
		ended = true
	case "turn_resumed":
	case "committed_transcript":
		final, ended = true, true
	case "commit_throttled": // the words come with the next commit
		return nil, "", nil
	default:
		if m.Error == "" {
			return nil, m.SessionID, nil
		}
		return nil, "", &providers.Error{Kind: kindOf(m.Type), Message: m.Type + ": " + m.Error}
	}
	text := strings.TrimSpace(m.Text)
	if !strings.ContainsFunc(text, isSpoken) {
		text, ended = "", final
	}
	if text == "" && !s.open {
		return nil, "", nil // silence, and a commit of it
	}
	if !final && text == s.said && ended == s.ended {
		return nil, "", nil
	}
	if !s.open {
		// Every segment needs a later start, or its words would be a correction of those before.
		s.open, s.start = true, max(s.last+1, heardMs-lagMs)
	}
	t := &providers.Transcript{
		Text: text, Final: final, Ended: ended, Language: s.language, StartMs: s.start, EndMs: max(s.start+1, heardMs-lagMs),
	}
	s.said, s.ended = text, ended
	if final {
		*s = segment{language: s.language, last: s.start}
	}
	return t, "", nil
}

func isSpoken(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

// sameWords says that two texts differ at most in case and punctuation.
func sameWords(a, b string) bool {
	words := func(text string) []string {
		return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) })
	}
	return slices.Equal(words(a), words(b))
}

func kindOf(failure string) providers.Kind {
	switch failure {
	case "auth_error":
		return providers.KindAuth
	case "input_error", "invalid_request", "chunk_size_exceeded", "unaccepted_terms":
		return providers.KindBadRequest
	}
	return providers.KindUnavailable // also a type that we don't know
}
