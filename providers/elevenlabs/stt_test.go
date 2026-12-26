package elevenlabs

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/fonoster/answr/notes"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/secret"
	"github.com/fonoster/answr/spec"
)

const fakeKey = "not-a-real-key"

// started is what ElevenLabs says first.
const started = `{"message_type":"session_started","session_id":"s1","config":{"sample_rate":8000,"audio_format":"pcm_8000","commit_strategy":"vad"}}`

var english = providers.Listen{Model: "scribe_v3_live", Language: "en", Rate: 8000}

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

// socket is a server that greets, and then goes on with rest.
func socket(t *testing.T, rest func(ctx context.Context, c *websocket.Conn)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.CloseNow()
		say(r.Context(), c, started)
		rest(r.Context(), c)
	}
}

func say(ctx context.Context, c *websocket.Conn, messages ...string) {
	for _, text := range messages {
		c.Write(ctx, websocket.MessageText, []byte(text)) // the client may leave early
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

func kind(err error) providers.Kind {
	if e, ok := errors.AsType[*providers.Error](err); ok {
		return e.Kind
	}
	return ""
}

func event(kind, text string) string {
	return fmt.Sprintf(`{"message_type":%q,"text":%q,"turn_probability":0.5}`, kind, text)
}

func partial(text string) string   { return event("partial_transcript", text) }
func committed(text string) string { return event("committed_transcript", text) }

// step is a message of ElevenLabs, once the caller has sent audio up to a time.
type step struct {
	atMs int
	says string
}

// follow gives what comes of each step, or nil for nothing. It waits longer for what want has. A nil want has something for each.
func follow(t *testing.T, steps []step, want []*providers.Transcript) []*providers.Transcript {
	t.Helper()
	next := make(chan string)
	s := listen(t, t.Context(), newSTT(t, socket(t, func(ctx context.Context, c *websocket.Conn) {
		go func() {
			for text := range next {
				say(ctx, c, text)
			}
		}()
		hearing(ctx, c)
	})))
	defer close(next)
	var got []*providers.Transcript
	written := 0
	for i, st := range steps {
		if err := s.Write(make([]byte, (st.atMs-written)*16)); err != nil {
			t.Fatal(err)
		}
		written = st.atMs
		next <- st.says
		patience := 5 * time.Second
		if want != nil && want[i] == nil {
			patience = 100 * time.Millisecond
		}
		select {
		case heard, ok := <-s.Transcripts():
			if !ok {
				t.Fatalf("step %d: it ended with %v", i, s.Err())
			}
			got = append(got, &heard)
		case <-time.After(patience):
			got = append(got, nil)
		}
	}
	return got
}

func TestSTTAsks(t *testing.T) {
	for want, l := range map[string]providers.Listen{
		"?audio_format=pcm_8000&commit_strategy=turn_prediction&eager_end_of_turn_threshold=0.5&language_code=en&model_id=scribe_v3_live&vad_silence_threshold_secs=1.5": english,
		"?audio_format=pcm_24000&commit_strategy=vad&language_code=es&model_id=scribe_v2_realtime&vad_silence_threshold_secs=1.5":                                        {Model: "scribe_v2_realtime", Language: "es-MX", Rate: 24000},
		"?audio_format=pcm_16000&commit_strategy=vad&model_id=scribe_v2_realtime&vad_silence_threshold_secs=1.5":                                                         {Model: "scribe_v2_realtime", Rate: 16000},
	} {
		asked := make(chan string, 1)
		s, err := newSTT(t, func(w http.ResponseWriter, r *http.Request) {
			asked <- r.URL.String() + " " + r.Header.Get("xi-api-key")
			socket(t, hearing)(w, r)
		}).Listen(t.Context(), l)
		if err != nil {
			t.Fatal(err)
		}
		if got := <-asked; got != "/v1/speech-to-text/realtime"+want+" "+fakeKey {
			t.Errorf("got  %s\nwant %s", got, want)
		}
		s.Close()
	}
	if silenceMs < notes.Pause {
		t.Errorf("a commit after %d ms of silence would end a turn before our own pause of %d", silenceMs, notes.Pause)
	}
}

func TestTranscripts(t *testing.T) {
	heard := func(text string, start, end int, final, ended bool) *providers.Transcript {
		return &providers.Transcript{Text: text, Final: final, Ended: ended, Language: "en", StartMs: start, EndMs: end}
	}
	for name, c := range map[string]struct {
		steps []step
		want  []*providers.Transcript
	}{
		"a correction keeps the start": {
			[]step{{2000, partial("Four")}, {3000, partial("Four")}, {3000, partial("For Friday")}, {5000, committed("For Friday.")}, {7000, partial("At nine")}},
			[]*providers.Transcript{heard("Four", 1000, 1001, false, false), nil, heard("For Friday", 1000, 2000, false, false),
				heard("For Friday.", 1000, 4000, true, true), heard("At nine", 6000, 6001, false, false)},
		},
		"a yes at the very start": {
			[]step{{400, partial("Yes")}, {500, committed("Yes.")}, {500, committed("")}, {500, partial("Yes")}, {500, committed("Yes")}, {500, committed("No")}},
			[]*providers.Transcript{heard("Yes", 0, 1, false, false), heard("Yes.", 0, 1, true, true), nil,
				heard("Yes", 1, 2, false, false), heard("Yes", 1, 2, true, true), heard("No", 2, 3, true, true)},
		},
		"a commit counts once": {
			[]step{{3000, committed("Yes.")}, {3000, event("committed_transcript_with_timestamps", "Yes.")}, {4000, committed("")}, {5000, partial("")}},
			[]*providers.Transcript{heard("Yes.", 2000, 2001, true, true), nil, nil, nil},
		},
		"it seems done, and isn't": {
			[]step{{2000, partial("a checkup")}, {2000, event("eager_end_of_turn", "a checkup")}, {2000, event("eager_end_of_turn", "a checkup")},
				{2000, partial("A checkup.")}, {4000, partial("A checkup on")}, {4000, event("turn_resumed", "A checkup on")},
				{5000, event("eager_end_of_turn", "A checkup on Friday")}, {5000, event("turn_resumed", "A checkup on Friday")}, {6000, committed("A checkup on Friday.")}},
			[]*providers.Transcript{heard("a checkup", 1000, 1001, false, false), heard("a checkup", 1000, 1001, false, true), nil,
				heard("A checkup.", 1000, 1001, false, true), heard("A checkup on", 1000, 3000, false, false), nil,
				heard("A checkup on Friday", 1000, 4000, false, true), heard("A checkup on Friday", 1000, 4000, false, false), heard("A checkup on Friday.", 1000, 5000, true, true)},
		},
		"taken back": { // the same yes can come back, so only a commit makes another start
			[]step{{2000, partial("yes")}, {2500, partial("...")}, {3000, partial("Yes.")}, {3500, partial("")}, {4000, committed("")}, {5000, partial("Cancel")}},
			[]*providers.Transcript{heard("yes", 1000, 1001, false, false), heard("", 1000, 1500, false, false), heard("Yes.", 1000, 2000, false, false),
				heard("", 1000, 2500, false, false), heard("", 1000, 3000, true, true), heard("Cancel", 4000, 4001, false, false)},
		},
		"what changes nothing": {
			[]step{{1000, `{"message_type":"warning","warning":"Something."}`}, {1000, `{"message_type":"something_new","text":"Yes."}`},
				{1000, `{"message_type":"commit_throttled","error":"Too soon."}`}, {1000, event("eager_end_of_turn", "")}, {2000, partial("Hi")}},
			[]*providers.Transcript{nil, nil, nil, nil, heard("Hi", 1000, 1001, false, false)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			for i, got := range follow(t, c.steps, c.want) {
				if !reflect.DeepEqual(got, c.want[i]) {
					t.Errorf("%s\ngot  %+v\nwant %+v", c.steps[i].says, got, c.want[i])
				}
			}
		})
	}
}

// TestOneYes has a "yes" whose turn ends before ElevenLabs commits it. Only a second one opens another turn.
func TestOneYes(t *testing.T) {
	var call notes.Call
	turns := 0
	for i, h := range follow(t, []step{
		{2000, partial("Yes")}, {2000, event("eager_end_of_turn", "Yes")}, {3000, partial("Yes.")}, {4000, committed("Yes.")},
		{6000, partial("Yes")}, {6000, committed("Yes.")},
	}, nil) {
		at := int64(i+1) * 5000
		call = call.With(notes.Note{By: notes.Speech, At: at, Words: &notes.Words{
			Text: h.Text, Start: int64(h.StartMs), Ended: h.Ended || h.Final, Unsure: h.Ended && !h.Final,
		}})
		if call.Unread() {
			call = call.With(notes.Note{By: notes.Intent, At: at, Reading: &spec.Reading{Complete: true}})
		}
		next, said, _ := notes.Next(call, at+notes.Silence)
		if call = next; said != nil {
			turns++
		}
	}
	if turns != 2 {
		t.Errorf("two yeses made %d turns", turns)
	}
}

// received passes on what the client sends.
func received(t *testing.T, chunks chan<- chunk) http.HandlerFunc {
	return socket(t, func(ctx context.Context, c *websocket.Conn) {
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			var got chunk
			if err := json.Unmarshal(data, &got, json.RejectUnknownMembers(true)); err != nil {
				t.Error(err)
			}
			chunks <- got
		}
	})
}

func TestAudio(t *testing.T) {
	chunks := make(chan chunk, 10)
	s := listen(t, t.Context(), newSTT(t, received(t, chunks)))
	for i, size := range []int{1000, 1000, 1600, 11} { // a chunk is 1600
		pcm := make([]byte, size)
		pcm[0] = byte(i + 1)
		if err := s.Write(pcm); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // the half sample stays, also the second time
		if err := s.Finalize(); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []struct {
		bytes  int
		first  byte
		commit bool
	}{{1600, 1, false}, {1600, 0, false}, {410, 0, false}, {0, 0, true}, {0, 0, true}} {
		got := <-chunks
		if len(got.Audio) != want.bytes || got.Commit != want.commit || got.Type != "input_audio_chunk" || got.Rate != 8000 ||
			want.bytes > 0 && got.Audio[0] != want.first {
			t.Errorf("message %d: got %+v, want %+v", i, got, want)
		}
	}
}

// TestSilentCaller sends silence only while no audio comes, and doesn't count it.
func TestSilentCaller(t *testing.T) {
	chunks := make(chan chunk, 1000)
	stt := newSTT(t, received(t, chunks))
	stt.pingEvery = 100 * time.Millisecond
	s := listen(t, t.Context(), stt)
	loud := make([]byte, 1600)
	for i := range loud {
		loud[i] = 1
	}
	for range 200 {
		if err := s.Write(loud); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	silent := 0
	for len(chunks) > 0 {
		if c := <-chunks; c.Audio[0] == 0 {
			silent++
		}
	}
	if silent > 1 { // a busy machine can pause for that long
		t.Errorf("%d messages of silence in the audio", silent)
	}
	for range 3 {
		select {
		case c := <-chunks:
			if len(c.Audio) != 1600 || c.Commit {
				t.Errorf("got %+v", c)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a silent stream sends nothing")
		}
	}
	if err := s.Err(); err != nil {
		t.Errorf("a silent stream ended: %v", err)
	}
}

func TestHangs(t *testing.T) {
	stt := newSTT(t, socket(t, func(context.Context, *websocket.Conn) { time.Sleep(time.Second) }))
	stt.pingEvery, stt.pongTimeout = 10*time.Millisecond, 100*time.Millisecond
	s := listen(t, t.Context(), stt)
	err := s.Write(make([]byte, 64<<20))
	for range s.Transcripts() { // until the stream is over, which Write can see first
	}
	if kind(err) != providers.KindTimeout || kind(s.Err()) != providers.KindTimeout {
		t.Errorf("Write gives %v, Err is %v", err, s.Err())
	}
}

// TestLostConnection has a reader who comes after the connection is gone. No committed text is lost, and neither is the last
// correction.
func TestLostConnection(t *testing.T) {
	s := listen(t, t.Context(), newSTT(t, socket(t, func(ctx context.Context, c *websocket.Conn) {
		say(ctx, c, committed("Hello."), partial("on"), partial("on fry"), committed("on Friday."), partial("at"), partial("at nine"))
	})))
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
	if e, ok := errors.AsType[*providers.Error](s.Err()); !ok || e.Kind != providers.KindUnavailable || e.RequestID != "s1" {
		t.Errorf("Err is %v", s.Err())
	}
	if err := s.Write(make([]byte, 2)); err != s.Err() {
		t.Errorf("Write gives %v", err)
	}
}

func TestErrorMessages(t *testing.T) {
	kinds := map[string]providers.Kind{
		"auth_error": providers.KindAuth, "input_error": providers.KindBadRequest, "invalid_request": providers.KindBadRequest,
		"chunk_size_exceeded": providers.KindBadRequest, "unaccepted_terms": providers.KindBadRequest, "": providers.KindBadAnswer,
	}
	for _, name := range []string{"error", "quota_exceeded", "transcriber_error", "rate_limited", "queue_overflow", "resource_exhausted",
		"session_time_limit_exceeded", "insufficient_audio_activity", "something_new"} {
		kinds[name] = providers.KindUnavailable
	}
	for name, want := range kinds {
		said, message := fmt.Sprintf(`{"message_type":%q,"error":"Not for %s."}`, name, fakeKey), name+": Not for [secret]."
		switch name {
		case "":
			said, message = "not JSON", "a message isn't what the API promises"
		case "auth_error":
			message = ""
		}
		s := listen(t, t.Context(), newSTT(t, socket(t, func(ctx context.Context, c *websocket.Conn) {
			say(ctx, c, said)
			hearing(ctx, c)
		})))
		for range s.Transcripts() {
		}
		fail := providers.Error{Provider: "elevenlabs", Kind: want, RequestID: "s1", Message: message}
		if got, ok := errors.AsType[*providers.Error](s.Err()); !ok || *got != fail {
			t.Errorf("got %v, want %v", s.Err(), &fail)
		}
	}
}

func TestEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	stt := newSTT(t, socket(t, hearing))
	closed, canceled := listen(t, t.Context(), stt), listen(t, ctx, stt)
	closed.Close()
	cancel()
	for s, want := range map[providers.Stream]error{closed: nil, canceled: context.Canceled} {
		if got, ok := <-s.Transcripts(); ok {
			t.Errorf("heard %+v", got)
		}
		if s.Err() != want || s.Write(nil) == nil || s.Finalize() == nil {
			t.Errorf("Err is %v, want %v, and it takes no more audio", s.Err(), want)
		}
	}
}

func TestListenFails(t *testing.T) {
	bad := func(message string) providers.Error {
		return providers.Error{Kind: providers.KindBadRequest, Message: message}
	}
	for name, c := range map[string]struct {
		listen providers.Listen
		status int
		body   string
		want   providers.Error
	}{
		"a wrong key": {english, 401, `{"detail":{"status":"invalid_api_key","message":"Invalid ` + fakeKey + `."}}`,
			providers.Error{Kind: providers.KindAuth, Status: 401}},
		"a wrong language": {english, 400, `{"detail":{"message":"No such language for ` + fakeKey + `."}}`,
			providers.Error{Kind: providers.KindBadRequest, Status: 400, Message: "No such language for [secret]."}},
		"an outage":     {english, 503, ``, providers.Error{Kind: providers.KindUnavailable, Status: 503}},
		"a batch model": {listen: providers.Listen{Model: "scribe_v2", Rate: 8000}, want: bad("the model must be a realtime one, such as scribe_v3_live")},
		"no rate":       {listen: providers.Listen{Model: english.Model}, want: bad("the rate is missing")},
		"a wrong rate":  {listen: providers.Listen{Model: english.Model, Rate: 11025}, want: bad("it can't hear 11025 samples per second, only [8000 16000 22050 24000 44100 48000]")},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := newSTT(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
				io.WriteString(w, c.body)
			}).Listen(t.Context(), c.listen)
			c.want.Provider = "elevenlabs"
			if got, ok := errors.AsType[*providers.Error](err); !ok || *got != c.want {
				t.Errorf("got %v, want %v", err, &c.want)
			}
		})
	}
}
