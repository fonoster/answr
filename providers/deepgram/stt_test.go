package deepgram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/secret"
)

const fakeKey = "not-a-real-key"

var english = providers.Listen{Model: "flux-general-en-v1.5", Language: "en", Rate: 8000}

func newSTT(t *testing.T, h http.HandlerFunc) *STT {
	t.Helper()
	t.Setenv("ANSWR_TEST_KEY", fakeKey)
	key, err := secret.Resolve("${ANSWR_TEST_KEY}")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	stt, err := NewSTT(Config{BaseURL: server.URL, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return stt
}

// socket is a server that sends says after the greeting, and then goes on with rest.
func socket(t *testing.T, rest func(ctx context.Context, c *websocket.Conn), says ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.CloseNow()
		hello := `{"type":"Connected","request_id":"r1","sequence_id":0,"model_info":[{"uuid":"u","name":"flux-general-en-v1.5"}]}`
		for _, text := range append([]string{hello}, says...) {
			if c.Write(r.Context(), websocket.MessageText, []byte(text)) != nil {
				break // the client may leave early
			}
		}
		rest(r.Context(), c)
	}
}

// hearing reads until the client leaves, which also answers pings.
func hearing(ctx context.Context, c *websocket.Conn) {
	for {
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
	}
}

func listen(t *testing.T, ctx context.Context, stt *STT) providers.Stream {
	t.Helper()
	s, err := stt.Listen(ctx, english)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func kindOf(err error) providers.Kind {
	if e, ok := errors.AsType[*providers.Error](err); ok {
		return e.Kind
	}
	return ""
}

func turn(event, transcript, words string) string {
	return fmt.Sprintf(`{"type":"TurnInfo","request_id":"r1","sequence_id":1,"event":%q,"turn_index":0,"audio_window_start":0.0,`+
		`"audio_window_end":1.7,"transcript":%q,"words":[%s],"end_of_turn_confidence":0.1}`, event, transcript, words)
}

func TestListenAsks(t *testing.T) {
	for want, l := range map[string]providers.Listen{
		"/v2/listen?eager_eot_threshold=0.5&encoding=linear16&model=flux-general-en-v1.5&sample_rate=8000":                    english,
		"/v2/listen?eager_eot_threshold=0.5&encoding=linear16&language_hint=es-MX&model=flux-general-multi&sample_rate=16000": {Model: "flux-general-multi", Language: "es-MX", Rate: 16000},
	} {
		asked := make(chan string, 1)
		s, err := newSTT(t, func(w http.ResponseWriter, r *http.Request) {
			asked <- r.URL.String() + " " + r.Header.Get("Authorization")
			socket(t, hearing)(w, r)
		}).Listen(t.Context(), l)
		if err != nil {
			t.Fatal(err)
		}
		if got := <-asked; got != want+" Token "+fakeKey {
			t.Errorf("got  %s\nwant %s", got, want)
		}
		s.Close()
	}
}

func TestTranscripts(t *testing.T) {
	const hi, there = `{"word":"Hi","confidence":0.5,"start":0.42,"end":0.56}`, `{"word":"there.","confidence":1,"start":0.6,"end":1.2}`
	word := providers.Word{Text: "Hi", Confidence: 0.5, StartMs: 420, EndMs: 560}
	next := make(chan bool)
	s := listen(t, t.Context(), newSTT(t, socket(t, func(ctx context.Context, c *websocket.Conn) {
		<-next // or the final text would replace the first one before it is received
		for _, text := range []string{
			turn("Update", "Hi", hi), // nothing new
			`{"type":"Warning","request_id":"r1","sequence_id":2,"code":"FORCE_END_TURN_NO_ACTIVE_TURN","description":"No turn."}`,
			`{"type":"SomethingNew"}`,
			turn("EndOfTurn", "Hi there.", hi+","+there),
			strings.Replace(turn("EndOfTurn", "Hola", `{"word":"Hola","confidence":1}`), `"words"`, `"languages":["es","en"],"words"`, 1),
		} {
			c.Write(ctx, websocket.MessageText, []byte(text))
		}
		hearing(ctx, c)
	}, turn("Update", "", ""), turn("StartOfTurn", "Hi", hi))))
	for i, want := range []providers.Transcript{
		{Text: "Hi", Language: "en", Confidence: 0.5, StartMs: 420, EndMs: 560, HeardMs: 1700, Words: []providers.Word{word}},
		{Text: "Hi there.", Final: true, Ended: true, Language: "en", Confidence: 0.75, StartMs: 420, EndMs: 1200, HeardMs: 1700, Words: []providers.Word{
			word, {Text: "there.", Confidence: 1, StartMs: 600, EndMs: 1200},
		}},
		// Without times for the words, those of the window.
		{Text: "Hola", Final: true, Ended: true, Language: "es", Confidence: 1, EndMs: 1700, HeardMs: 1700, Words: []providers.Word{{Text: "Hola", Confidence: 1}}},
	} {
		if got := <-s.Transcripts(); !reflect.DeepEqual(got, want) {
			t.Errorf("got  %+v\nwant %+v", got, want)
		}
		if i == 0 {
			next <- true
		}
	}
}

// TestLostConnection reads only after the connection is gone. No final text is lost, and neither is the last correction.
func TestLostConnection(t *testing.T) {
	s := listen(t, t.Context(), newSTT(t, socket(t, func(context.Context, *websocket.Conn) {},
		turn("EndOfTurn", "Hello.", ""), turn("StartOfTurn", "on", ""), turn("Update", "on fry", ""), turn("Update", "on Friday", ""),
		turn("EndOfTurn", "on Friday.", ""), turn("StartOfTurn", "at", ""), turn("Update", "at nine", ""))))
	for s.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	var finals []string
	last := ""
	for heard := range s.Transcripts() {
		if last = heard.Text; heard.Final {
			finals = append(finals, last)
		}
	}
	if !reflect.DeepEqual(finals, []string{"Hello.", "on Friday."}) || last != "at nine" {
		t.Errorf("got %q, and %q at the end", finals, last)
	}
	if e, ok := errors.AsType[*providers.Error](s.Err()); !ok || e.Kind != providers.KindUnavailable || e.RequestID != "r1" {
		t.Errorf("Err is %v", s.Err())
	}
	if err := s.Write(make([]byte, 2)); err != s.Err() {
		t.Errorf("Write gives %v", err)
	}
}

func TestAudio(t *testing.T) {
	heard := make(chan string, 10)
	s := listen(t, t.Context(), newSTT(t, socket(t, func(ctx context.Context, c *websocket.Conn) {
		for {
			kind, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			if kind == websocket.MessageBinary {
				data = fmt.Appendf(nil, "%d bytes from %d", len(data), data[0])
			}
			heard <- string(data)
		}
	})))
	for i, size := range []int{320, 320, 320, 320, 3000, 10} { // a chunk is 1280
		pcm := make([]byte, size)
		pcm[0] = byte(i + 1)
		if err := s.Write(pcm); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Finalize(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1280 bytes from 1", "1280 bytes from 5", "1280 bytes from 0", "450 bytes from 0", `{"type":"ForceEndTurn"}`} {
		if got := <-heard; got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestErrorMessages(t *testing.T) {
	for said, want := range map[string]providers.Error{
		`{"type":"Error","sequence_id":3,"code":"INTERNAL_SERVER_ERROR","description":"Failed for ` + fakeKey + `."}`: {Kind: providers.KindUnavailable, Message: "INTERNAL_SERVER_ERROR: Failed for [secret]."},
		`{"type":"Error","sequence_id":3,"code":"UNPARSABLE_CLIENT_MESSAGE","description":"Unknown type."}`:           {Kind: providers.KindBadRequest, Message: "UNPARSABLE_CLIENT_MESSAGE: Unknown type."},
		`not JSON`: {Kind: providers.KindBadAnswer, Message: "a message isn't what the API promises"},
	} {
		left := make(chan bool)
		s := listen(t, t.Context(), newSTT(t, socket(t, func(ctx context.Context, c *websocket.Conn) {
			hearing(ctx, c)
			close(left)
		}, said)))
		for range s.Transcripts() {
		}
		want.Provider, want.RequestID = "deepgram", "r1"
		if got, ok := errors.AsType[*providers.Error](s.Err()); !ok || *got != want {
			t.Errorf("got %v, want %v", s.Err(), &want)
		}
		<-left
	}
}

func TestEnds(t *testing.T) {
	for name, c := range map[string]struct {
		end func(s providers.Stream, cancel func())
		err func(error) bool
	}{
		"closed":      {func(s providers.Stream, _ func()) { s.Close(); s.Close() }, func(err error) bool { return err == nil }},
		"canceled":    {func(_ providers.Stream, cancel func()) { cancel() }, func(err error) bool { return err == context.Canceled }},
		"out of time": {func(providers.Stream, func()) {}, func(err error) bool { return kindOf(err) == providers.KindTimeout }},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()
			left := make(chan bool)
			s := listen(t, ctx, newSTT(t, socket(t, func(ctx context.Context, c *websocket.Conn) {
				hearing(ctx, c)
				close(left)
			})))
			c.end(s, cancel)
			if got, ok := <-s.Transcripts(); ok {
				t.Errorf("heard %+v", got)
			}
			if !c.err(s.Err()) {
				t.Errorf("Err is %v", s.Err())
			}
			if s.Write(nil) == nil || s.Finalize() == nil {
				t.Error("an ended stream took audio")
			}
			<-left
		})
	}
}

// TestPing keeps a silent call open, and notices a server that hangs, also while Write waits for it.
func TestPing(t *testing.T) {
	stt := newSTT(t, socket(t, hearing))
	stt.pingEvery = 10 * time.Millisecond
	s := listen(t, t.Context(), stt)
	time.Sleep(100 * time.Millisecond)
	if err := s.Err(); err != nil {
		t.Errorf("a silent stream ended: %v", err)
	}

	stt = newSTT(t, socket(t, func(ctx context.Context, _ *websocket.Conn) { time.Sleep(time.Second) }))
	stt.pingEvery, stt.pongTimeout = 10*time.Millisecond, 100*time.Millisecond
	s = listen(t, t.Context(), stt)
	err := s.Write(make([]byte, 64<<20)) // more than the buffers of a connection
	if kindOf(err) != providers.KindTimeout || s.Err() != err {
		t.Errorf("Write gives %v, Err is %v", err, s.Err())
	}
}

func TestListenFails(t *testing.T) {
	for name, c := range map[string]struct {
		listen providers.Listen
		status int
		body   string
		want   providers.Error
	}{
		"an unknown model": {english, 400, `{"err_code":"Bad Request","err_msg":"No such model.","request_id":"r1"}`,
			providers.Error{Kind: providers.KindBadRequest, Status: 400, RequestID: "r1", Message: "No such model."}},
		"a wrong key": {english, 401, `{"err_code":"INVALID_AUTH","err_msg":"Invalid ` + fakeKey + `.","request_id":"r1"}`,
			providers.Error{Kind: providers.KindAuth, Status: 401, RequestID: "r1"}},
		"not Flux":   {listen: providers.Listen{Model: "nova-3", Rate: 8000}, want: providers.Error{Kind: providers.KindBadRequest, Message: "the model must be a Flux one, such as flux-general-en-v1.5"}},
		"no rate":    {listen: providers.Listen{Model: english.Model}, want: providers.Error{Kind: providers.KindBadRequest, Message: "the rate is missing"}},
		"wrong rate": {listen: providers.Listen{Model: english.Model, Rate: 22050}, want: providers.Error{Kind: providers.KindBadRequest, Message: "it can't hear 22050 samples per second, only [8000 16000 24000 44100 48000]"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := newSTT(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
				io.WriteString(w, c.body)
			}).Listen(t.Context(), c.listen)
			c.want.Provider = "deepgram"
			if got, ok := errors.AsType[*providers.Error](err); !ok || *got != c.want {
				t.Errorf("got %v, want %v", err, &c.want)
			}
		})
	}
}

// TestStartOfATurn has the times that Deepgram gave for "She is six." It moves the start of a word as it hears more.
func TestStartOfATurn(t *testing.T) {
	word := func(start float64) string {
		return fmt.Sprintf(`{"word":"She","confidence":1,"start":%g,"end":%g}`, start, start+0.2)
	}
	next := make(chan bool)
	s := listen(t, t.Context(), newSTT(t, socket(t, func(ctx context.Context, c *websocket.Conn) {
		for _, text := range []string{turn("EndOfTurn", "She is six.", word(0.48)), turn("StartOfTurn", "She", word(3))} {
			<-next
			c.Write(ctx, websocket.MessageText, []byte(text))
		}
		hearing(ctx, c)
	}, turn("StartOfTurn", "She", word(0.4)))))
	for i, want := range []int{400, 400, 3000} {
		if got := <-s.Transcripts(); got.StartMs != want {
			t.Errorf("%q starts at %d, want %d", got.Text, got.StartMs, want)
		}
		if i < 2 {
			next <- true
		}
	}
}

// TestTakenBack has a sound that Deepgram takes back, and then a sentence in the same turn. That is another one only when it
// starts after the sound: "yes" can come back too.
func TestTakenBack(t *testing.T) {
	word := func(text string, start float64) string {
		return fmt.Sprintf(`{"word":%q,"confidence":1,"start":%g,"end":%g}`, text, start, start+0.3)
	}
	for name, c := range map[string]struct {
		said, later string
		at          float64
		want        int
	}{
		"another sentence": {"Uh huh", "Cancel", 2.5, 2500},
		"the same words":   {"yes", "Yes.", 0.48, 400},
	} {
		t.Run(name, func(t *testing.T) {
			next := make(chan bool)
			s := listen(t, t.Context(), newSTT(t, socket(t, func(ctx context.Context, c2 *websocket.Conn) {
				for _, text := range []string{turn("Update", "", ""), turn("Update", c.later, word(c.later, c.at))} {
					<-next
					c2.Write(ctx, websocket.MessageText, []byte(text))
				}
				hearing(ctx, c2)
			}, turn("StartOfTurn", c.said, word(c.said, 0.4)))))
			for i, want := range []int{400, 400, c.want} {
				if got := <-s.Transcripts(); got.StartMs != want {
					t.Errorf("%q starts at %d, want %d", got.Text, got.StartMs, want)
				}
				if i < 2 {
					next <- true
				}
			}
		})
	}
}

// TestSeemsDone has a caller who pauses, and goes on.
func TestSeemsDone(t *testing.T) {
	next := make(chan bool)
	s := listen(t, t.Context(), newSTT(t, socket(t, func(ctx context.Context, c *websocket.Conn) {
		for _, text := range []string{turn("EagerEndOfTurn", "a checkup", ""), turn("TurnResumed", "a checkup on", ""), turn("EndOfTurn", "a checkup on Friday", "")} {
			<-next
			c.Write(ctx, websocket.MessageText, []byte(text))
		}
		hearing(ctx, c)
	}, turn("StartOfTurn", "a checkup", ""))))
	for i, want := range [][2]bool{{false, false}, {true, false}, {false, false}, {true, true}} {
		if got := <-s.Transcripts(); got.Ended != want[0] || got.Final != want[1] {
			t.Errorf("%q: ended %v and final %v, want %v", got.Text, got.Ended, got.Final, want)
		}
		if i < 3 {
			next <- true
		}
	}
}
