package deepgram

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/internal/speech"
)

const (
	chunkMs = 80 // what Deepgram strongly recommends for each message

	// seemsDone is how sure Flux must be to tell that the caller may be done. The words then have to look complete too, so it
	// can be low.
	seemsDone = "0.5"
)

// STT is a providers.STT. Many streams can run at once.
type STT struct {
	api                    *speech.Provider
	pingEvery, pongTimeout time.Duration
}

var _ providers.STT = (*STT)(nil)

// NewSTT makes no request.
func NewSTT(c Config) (*STT, error) {
	api, err := speech.New(name, cmp.Or(c.BaseURL, address), c.Key)
	if err != nil {
		return nil, err
	}
	// Deepgram closes a connection after 60 seconds without audio or pings.
	return &STT{api: api, pingEvery: 20 * time.Second, pongTimeout: 10 * time.Second}, nil
}

// CanHear says that a model tells when the caller is done, as the Flux ones do.
func CanHear(model string) bool { return strings.HasPrefix(model, "flux-") }

// Listen opens a stream with a Flux model, such as flux-general-en-v1.5. Only the multilingual ones are told the language.
func (s *STT) Listen(ctx context.Context, l providers.Listen) (providers.Stream, error) {
	rates := []int{8000, 16000, 24000, 44100, 48000}
	switch {
	case !CanHear(l.Model):
		return nil, s.api.BadRequest("the model must be a Flux one, such as flux-general-en-v1.5")
	case l.Rate <= 0:
		return nil, s.api.BadRequest("the rate is missing")
	case !slices.Contains(rates, l.Rate):
		return nil, s.api.BadRequest(fmt.Sprintf("it can't hear %d samples per second, only %v", l.Rate, rates))
	}
	query := url.Values{"model": {l.Model}, "encoding": {"linear16"}, "sample_rate": {strconv.Itoa(l.Rate)},
		"eager_eot_threshold": {seemsDone}}
	if l.Language != "" && strings.HasPrefix(l.Model, "flux-general-multi") {
		query.Set("language_hint", l.Language) // an English model refuses it
	}
	t := &turns{language: l.Language}
	return s.api.Listen(ctx, speech.Hearing{
		Request: speech.Request{
			Path: "v2/listen", Query: query,
			KeyHeader: "Authorization", Scheme: "Token ",
			RequestIDHeader: "dg-request-id", ReadFailure: readFailure,
		},
		Rate: l.Rate, ChunkMs: chunkMs, PingEvery: s.pingEvery, PongTimeout: s.pongTimeout,
		Audio:    func(pcm []byte) speech.Message { return speech.Message{Kind: websocket.MessageBinary, Data: pcm} },
		Finalize: []speech.Message{{Kind: websocket.MessageText, Data: []byte(`{"type":"ForceEndTurn"}`)}},
		Receive:  t.receive,
	})
}

// turns is what the caller has said, for the next message.
type turns struct {
	language string
	said     string // the last text of this turn
	start    *int   // when its first words began
	until    int    // when its last words ended
}

type message struct {
	Type        string   `json:"type"`
	RequestID   string   `json:"request_id"`
	Event       string   `json:"event"`
	WindowStart float64  `json:"audio_window_start"`
	WindowEnd   float64  `json:"audio_window_end"`
	Transcript  string   `json:"transcript"`
	Languages   []string `json:"languages"`
	Words       []struct {
		Word       string   `json:"word"`
		Confidence float64  `json:"confidence"`
		Start      *float64 `json:"start"`
		End        *float64 `json:"end"`
	} `json:"words"`
	Code        string `json:"code"`
	Description string `json:"description"`
}

// receive takes a message of Deepgram. A type that it doesn't use, such as a Warning, changes nothing.
func (s *turns) receive(data []byte, _ int) (_ *providers.Transcript, id string, _ *providers.Error) {
	var m message
	err := json.Unmarshal(data, &m)
	switch {
	case err != nil:
		return nil, m.RequestID, &providers.Error{Kind: providers.KindBadAnswer, Message: "a message isn't what the API promises"}
	case m.Type == "Error":
		kind := providers.KindUnavailable
		if m.Code == "UNPARSABLE_CLIENT_MESSAGE" {
			kind = providers.KindBadRequest
		}
		return nil, m.RequestID, &providers.Error{Kind: kind, Message: m.Code + ": " + m.Description}
	case m.Type != "TurnInfo":
		return nil, m.RequestID, nil
	}
	t := m.heard(s.language)
	if t.Text != "" && (s.start == nil || s.said == "" && t.StartMs >= s.until) {
		start := t.StartMs // of the turn, or after a sound that Deepgram took back
		s.start = &start
	}
	if s.start != nil {
		t.StartMs = *s.start // Deepgram moves it a little with each correction, and another start would be another sentence
	}
	if t.Text != "" {
		s.until = t.EndMs
	}
	if !t.Ended && t.Text == s.said {
		return nil, m.RequestID, nil // Deepgram repeats itself four times a second
	}
	if s.said = t.Text; t.Final {
		s.said, s.start = "", nil
	}
	return &t, m.RequestID, nil
}

// heard is the whole turn so far. Each one replaces the one before it, until one is final.
func (m message) heard(language string) providers.Transcript {
	t := providers.Transcript{
		Text: m.Transcript, Final: m.Event == "EndOfTurn", Ended: m.Event == "EndOfTurn" || m.Event == "EagerEndOfTurn", Language: language,
		StartMs: ms(m.WindowStart), EndMs: ms(m.WindowEnd), HeardMs: ms(m.WindowEnd),
	}
	if len(m.Languages) > 0 {
		t.Language = m.Languages[0] // the one with the most words
	}
	for i, w := range m.Words {
		word := providers.Word{Text: w.Word, Confidence: w.Confidence}
		if w.Start != nil && w.End != nil {
			word.StartMs, word.EndMs = ms(*w.Start), ms(*w.End)
			if i == 0 {
				t.StartMs = word.StartMs // the window starts with the silence before
			}
			if i == len(m.Words)-1 {
				t.EndMs = word.EndMs
			}
		}
		t.Words = append(t.Words, word)
		t.Confidence += w.Confidence / float64(len(m.Words))
	}
	return t
}

func ms(seconds float64) int { return int(math.Round(seconds * 1000)) }
