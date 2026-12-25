package deepgram

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/internal/speech"
)

const (
	chunkMs    = 80 // what Deepgram strongly recommends for each message
	maxMessage = 1 << 20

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

// Listen opens a stream with a Flux model, such as flux-general-en-v1.5. Only the multilingual ones are told the language.
func (s *STT) Listen(ctx context.Context, l providers.Listen) (providers.Stream, error) {
	rates := []int{8000, 16000, 24000, 44100, 48000}
	switch {
	case !strings.HasPrefix(l.Model, "flux-"):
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
	st := &stream{
		stt: s, language: l.Language, chunk: l.Rate * 2 * chunkMs / 1000,
		wake: make(chan struct{}, 1), dead: make(chan struct{}), transcripts: make(chan providers.Transcript),
	}
	st.ctx, st.cancel = context.WithCancel(ctx)
	var err error
	st.conn, err = s.api.Dial(st.ctx, speech.Request{
		Path: "v2/listen", Query: query,
		KeyHeader: "Authorization", Scheme: "Token ",
		RequestIDHeader: "dg-request-id", ReadFailure: readFailure,
	})
	if err != nil {
		st.cancel()
		return nil, err
	}
	st.conn.SetReadLimit(maxMessage)
	go st.read()
	go st.deliver()
	go st.ping()
	return st, nil
}

type stream struct {
	stt         *STT
	conn        *websocket.Conn
	ctx         context.Context // the life of the stream
	cancel      context.CancelFunc
	language    string
	chunk       int // bytes in a message of audio
	wake        chan struct{}
	dead        chan struct{} // closed when the stream ends
	transcripts chan providers.Transcript

	writing sync.Mutex
	audio   []byte // less than a chunk, for the next message

	mu        sync.Mutex
	requestID string
	said      string // the last text of this turn
	start     *int   // when its first words began
	until     int    // when its last words ended
	queue     []providers.Transcript
	ended     bool
	err       error
}

var errStreamClosed = errors.New("deepgram: the stream is closed")

// Write sends the audio in messages of 80 ms. What is left waits for more, or for Finalize.
func (s *stream) Write(pcm []byte) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	if err := s.over(); err != nil {
		return err
	}
	s.audio = append(s.audio, pcm...)
	sent := 0
	defer func() { s.audio = append(s.audio[:0], s.audio[sent:]...) }()
	for ; len(s.audio)-sent >= s.chunk; sent += s.chunk {
		if err := s.send(websocket.MessageBinary, s.audio[sent:sent+s.chunk]); err != nil {
			return err
		}
	}
	return nil
}

// Finalize ends the caller's turn. A final transcript comes only if words of the turn were heard already.
func (s *stream) Finalize() error {
	s.writing.Lock()
	defer s.writing.Unlock()
	if err := s.over(); err != nil {
		return err
	}
	if len(s.audio) > 0 {
		if err := s.send(websocket.MessageBinary, s.audio); err != nil {
			return err
		}
		s.audio = s.audio[:0]
	}
	return s.send(websocket.MessageText, []byte(`{"type":"ForceEndTurn"}`))
}

func (s *stream) send(kind websocket.MessageType, message []byte) error {
	if err := s.conn.Write(s.ctx, kind, message); err != nil {
		return cmp.Or(s.over(), s.unanswered(err))
	}
	return nil
}

// over is why nothing more can be sent, or nil.
func (s *stream) over() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		return nil
	}
	return cmp.Or(s.err, errStreamClosed)
}

func (s *stream) Transcripts() <-chan providers.Transcript { return s.transcripts }

func (s *stream) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Close sends no CloseStream, which would only ask for the last transcripts, and nobody receives those.
func (s *stream) Close() error {
	s.end(nil)
	s.cancel()
	return nil
}

// end keeps the first reason.
func (s *stream) end(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		s.ended, s.err = true, err
		close(s.dead)
	}
}

func (s *stream) read() {
	defer s.conn.CloseNow()
	for {
		_, data, err := s.conn.Read(s.ctx)
		if err != nil {
			s.end(s.unanswered(err))
			return
		}
		if err := s.receive(data); err != nil {
			s.end(err)
			return
		}
	}
}

func (s *stream) ping() {
	tick := time.NewTicker(s.stt.pingEvery)
	defer tick.Stop()
	for {
		select {
		case <-s.dead:
			return
		case <-tick.C:
		}
		ctx, cancel := context.WithTimeout(s.ctx, s.stt.pongTimeout)
		err := s.conn.Ping(ctx)
		cancel()
		if err != nil {
			s.end(s.unanswered(err))
			s.conn.CloseNow() // so that a Write or a Read that hangs returns
			return
		}
	}
}

func (s *stream) unanswered(err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if errors.Is(err, context.DeadlineExceeded) {
		err = context.DeadlineExceeded // the library's own error for it isn't a timeout to net.Error
	}
	return s.stt.api.Unanswered(s.ctx, err, s.requestID)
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
func (s *stream) receive(data []byte) error {
	var m message
	err := json.Unmarshal(data, &m)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requestID = cmp.Or(s.requestID, s.stt.api.HideKey(m.RequestID))
	fail := &providers.Error{Provider: name, Kind: providers.KindUnavailable, RequestID: s.requestID}
	switch {
	case err != nil:
		fail.Kind, fail.Message = providers.KindBadAnswer, "a message isn't what the API promises"
		return fail
	case m.Type == "Error":
		if m.Code == "UNPARSABLE_CLIENT_MESSAGE" {
			fail.Kind = providers.KindBadRequest
		}
		fail.Message = s.stt.api.HideKey(m.Code + ": " + m.Description)
		return fail
	case m.Type != "TurnInfo" || s.ended:
		return nil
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
		return nil // Deepgram repeats itself four times a second
	}
	if s.said = t.Text; t.Final {
		s.said, s.start = "", nil
	}
	if last := len(s.queue) - 1; last >= 0 && !s.queue[last].Final {
		s.queue[last] = t // it corrects one that nobody received yet
	} else {
		s.queue = append(s.queue, t)
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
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

// deliver sends the transcripts, so that a slow reader never holds up the connection.
func (s *stream) deliver() {
	defer s.cancel()
	defer close(s.transcripts)
	for {
		s.mu.Lock()
		queue, ended := s.queue, s.ended
		s.queue = nil
		s.mu.Unlock()
		for _, t := range queue {
			select {
			case s.transcripts <- t:
			case <-s.ctx.Done():
				s.end(s.unanswered(s.ctx.Err()))
				return
			}
		}
		if ended {
			return
		}
		select {
		case <-s.wake:
		case <-s.dead:
		case <-s.ctx.Done():
			s.end(s.unanswered(s.ctx.Err()))
			return
		}
	}
}
