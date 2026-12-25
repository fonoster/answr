package engine

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"github.com/fonoster/answr/internal/audio"
	"github.com/fonoster/answr/internal/nlutest"
	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/providers/secret"
	"github.com/fonoster/answr/providers/tools"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
	"github.com/fonoster/answr/speech"
)

const (
	greeting = "Thanks for calling Bright Smile Dental. How can I help you?"
	offer    = "Sorry, that time is taken. The closest I have is Friday at ten thirty. Would that work?"
	askName  = "What's your first and last name?"
	confirm  = "So that's a checkup on Friday at ten thirty. The name is Bob Smith. Shall I book it?"
	allSet   = "You're all set for Friday at ten thirty. If you're new here, please come ten minutes early to fill in a form."
	anything = "Is there anything else I can help you with?"
	goodbye  = "Thanks for calling. Have a great day!"

	visit = `{"day":"friday","name":"Bob Smith","service":"checkup","time":"10:30"}`
)

// untilConfirm gets the agent to say the confirm from 15.5 s to 20.6 s. Each character of a reply takes 60 ms.
var untilConfirm = []fake.Heard{
	{AtMs: 4500, Text: "I want a checkup on Friday at nine"},
	{AtMs: 11000, Text: "yeah that works"},
	{AtMs: 15000, Text: "My name is Bob Smith"},
}

// TestRealtime holds whole calls over the WebSocket, on a clock that jumps ahead when nothing happens. It checks what the
// caller heard and what was booked.
func TestRealtime(t *testing.T) {
	after := func(more ...fake.Heard) []fake.Heard { return append(slices.Clone(untilConfirm), more...) }
	guess := new(false)
	toConfirm := []string{greeting, offer, askName, confirm}
	for name, c := range map[string]struct {
		says   []fake.Heard
		delay  int // of the recognizer, in ms
		voice  int // delay of the voice, in ms
		format string
		heard  []string
		booked []string
	}{
		"a booking": {
			says:   after(fake.Heard{AtMs: 21000, Text: "yep"}, fake.Heard{AtMs: 32000, Text: "bye"}),
			heard:  append(slices.Clone(toConfirm), allSet, anything, goodbye),
			booked: []string{visit},
		},
		"over G.711": {
			says:   after(fake.Heard{AtMs: 21000, Text: "yep"}, fake.Heard{AtMs: 32000, Text: "bye"}),
			format: formatPCMU,
			heard:  append(slices.Clone(toConfirm), allSet, anything, goodbye),
			booked: []string{visit},
		},
		"a correction in the middle of a sentence": {
			says: []fake.Heard{
				{AtMs: 4000, Text: "I want a check", Final: guess},
				{AtMs: 4300, Text: "I want a checkup on Monday", Final: guess},
				{AtMs: 4600, Text: "I want a checkup on Friday at", Final: guess},
				{AtMs: 5900, Text: "I want a checkup on Friday at nine"}, // more than a pause later
				{AtMs: 14000, Text: "bye"},
			},
			heard: []string{greeting, offer, goodbye},
		},
		"yes, wait, no": {
			says: after(
				fake.Heard{AtMs: 21000, Text: "yes", Final: guess}, fake.Heard{AtMs: 21400, Text: "yes wait no"},
				fake.Heard{AtMs: 30000, Text: "bye"}),
			heard: append(slices.Clone(toConfirm), "No problem. What day, time or service would you like instead?", goodbye),
		},
		"a late correction of a yes answers nothing": {
			says: []fake.Heard{
				untilConfirm[0],
				{AtMs: 11000, Text: "yeah that works", Final: guess},
				{AtMs: 13000, Text: "Yeah, that works."}, // while the agent asks for the name
				untilConfirm[2],
				{AtMs: 21000, Text: "yep", Final: guess},
				{AtMs: 21900, Text: "Yep."},
				{AtMs: 32000, Text: "bye"},
			},
			heard:  append(slices.Clone(toConfirm), allSet, anything, goodbye),
			booked: []string{visit},
		},
		"silence ends a sentence that isn't complete": {
			says:  []fake.Heard{{AtMs: 4000, Text: "I want a checkup on"}, {AtMs: 9000, Text: "bye"}},
			heard: []string{greeting, "What day works for you?", goodbye},
		},
		"a yes over a question that wasn't heard books nothing": {
			says: after(
				fake.Heard{AtMs: 16500, Text: "yep"}, // 1 s into the confirm, which then plays again until 22.1 s
				fake.Heard{AtMs: 23000, Text: "yep"}, fake.Heard{AtMs: 34000, Text: "bye"}),
			heard:  []string{greeting, offer, askName, "So that's a |", confirm, allSet, anything, goodbye},
			booked: []string{visit},
		},
		"a yes over the last words of a question books": {
			says:   after(fake.Heard{AtMs: 20300, Text: "yep"}, fake.Heard{AtMs: 31000, Text: "bye"}),
			heard:  []string{greeting, offer, askName, strings.TrimSuffix(confirm, " it?") + " |", allSet, anything, goodbye},
			booked: []string{visit},
		},
		"a yes that comes late was said before the question": {
			// The confirm plays from 29.5 s to 34.6 s. The yes was said 1 s into it, and comes when it is over.
			says: []fake.Heard{
				untilConfirm[0], {AtMs: 16000, Text: "yeah that works"}, {AtMs: 24000, Text: "My name is Bob Smith"},
				{AtMs: 30500, Text: "yep"}, {AtMs: 42000, Text: "bye"},
			},
			delay: 5000,
			heard: append(slices.Clone(toConfirm), confirm, goodbye),
		},
		"the caller goes on before the reply has a sound": {
			says:  []fake.Heard{{AtMs: 5000, Text: "I want a checkup on Friday at nine"}, {AtMs: 6000, Text: "bye"}},
			voice: 700, // it would begin at 6.2 s, before the bye has its answer
			heard: []string{greeting, goodbye},
		},
	} {
		t.Run(name, func(t *testing.T) {
			agent, fakes := listeningAgent(t)
			fakes.STT.Set(fake.Behavior[fake.Heard]{DelayMs: c.delay, Script: c.says})
			fakes.TTS.Set(fake.Behavior[struct{}]{DelayMs: c.voice})
			synctest.Test(t, func(t *testing.T) {
				var log strings.Builder
				line := connect(t, serveSpeech(t, agent, fakes, nil, &log))
				p := line.call(t, cmp.Or(c.format, formatPCM))
				if status := p.wait(t); status != websocket.StatusNormalClosure {
					t.Errorf("the connection closed with %v", status)
				}
				if got := p.heard(); !slices.Equal(got, c.heard) {
					t.Errorf("the caller heard\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.heard, "\n"))
				}
				if got := visits(fakes); !slices.Equal(got, c.booked) {
					t.Errorf("booked %v, want %v", got, c.booked)
				}
				if last := p.last("answr.turn"); last["status"] != "ended" || last["recorded"] != false {
					t.Errorf("the last turn is %v", last)
				}
				if log.Len() > 0 {
					t.Errorf("the log has %s", &log)
				}
			})
		})
	}
}

type realtimeCase struct {
	ID      string         `json:"id"`
	Title   string         `json:"title"`
	Format  string         `json:"format"`
	Graph   string         `json:"graph"`
	Date    string         `json:"date"`
	Matches matches        `json:"matches"`
	Tools   jsontext.Value `json:"tools"`
	Hears   []fake.Heard   `json:"hears"`
	Steps   []struct {
		Send    jsontext.Value `json:"send"`
		AudioMs int            `json:"audio_ms"`
		Says    string         `json:"says"`
		Error   *caseError     `json:"error"`
	} `json:"steps"`
}

func runRealtimeCase(t *testing.T, id string, data []byte) {
	var c realtimeCase
	if err := json.Unmarshal(data, &c, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	if c.ID != id || len(c.Steps) == 0 || c.Date != "2026-12-21" { // the day of serveSpeech
		t.Fatalf("%s: a wrong id, no steps, or another date", c.ID)
	}
	g := readGraph(t, filepath.Join(cases, c.Graph))
	g.Policy.Variety = 0
	fakes, runner := fakeTools(t, g, c.Tools)
	reader, err := nlu.NewReader(g, c.Matches)
	if err != nil {
		t.Fatal(err)
	}
	warmUp(t, fakes)
	fakes.STT.Set(fake.Behavior[fake.Heard]{Script: c.Hears})
	synctest.Test(t, func(t *testing.T) {
		p := connect(t, serveSpeech(t, session.New(g, reader, runner), fakes, nil, nil)).dial(t)
		for i, step := range c.Steps {
			replies, errors := len(p.heard()), p.count("error")
			if (step.Send == nil) == (step.AudioMs == 0) {
				t.Fatalf("step %d has either send or audio_ms", i)
			}
			if step.Send != nil {
				p.send(t, string(step.Send))
			}
			for range step.AudioMs / 100 {
				p.send(t, `{"type":"input_audio_buffer.append","audio":"`+base64.StdEncoding.EncodeToString(make([]byte, 100*p.bytes))+`"}`)
				time.Sleep(100 * time.Millisecond)
			}
			time.Sleep(3999 * time.Millisecond) // for the reply to play. Never at 20 s: a ping and an event at once block net.Pipe
			if got := strings.Join(p.heard()[replies:], " "); got != step.Says {
				t.Errorf("step %d: the agent said %q, want %q", i, got, step.Says)
			}
			if step.Error == nil {
				if p.count("error") != errors {
					t.Errorf("step %d: got %v", i, p.last("error"))
				}
				continue
			}
			failed, _ := p.last("error")["error"].(event)
			if p.count("error") != errors+1 || failed["code"] != step.Error.Code || failed["param"] != step.Error.Param {
				t.Errorf("step %d: got %v, want %+v", i, failed, *step.Error)
			}
		}
	})
}

// TestRealtimeDropped loses the connection before and during a booking, and then hangs up from the server.
func TestRealtimeDropped(t *testing.T) {
	for name, c := range map[string]struct {
		during bool
		booked []string
	}{"before the yes": {false, nil}, "during the booking": {true, []string{visit}}} {
		t.Run(name, func(t *testing.T) {
			agent, fakes := listeningAgent(t)
			slow(t, fakes, 100)
			fakes.STT.Set(fake.Behavior[fake.Heard]{Script: append(slices.Clone(untilConfirm), fake.Heard{AtMs: 21000, Text: "yep"})})
			synctest.Test(t, func(t *testing.T) {
				e := serveSpeech(t, agent, fakes, nil, nil)
				p := connect(t, e).call(t, formatPCM)
				if c.during {
					for bookings(fakes) == 0 { // the clock stands still while a tool runs
						runtime.Gosched()
						time.Sleep(time.Millisecond)
					}
				} else {
					time.Sleep(20 * time.Second)
				}
				p.conn.CloseNow()
				time.Sleep(time.Minute)
				if open := openCalls(e); open != 0 {
					t.Errorf("%d calls are still open", open)
				}
				if got := visits(fakes); !slices.Equal(got, c.booked) {
					t.Errorf("booked %v, want %v", got, c.booked)
				}
			})
		})
	}

	agent, fakes := listeningAgent(t)
	synctest.Test(t, func(t *testing.T) {
		e := serveSpeech(t, agent, fakes, nil, nil)
		p := connect(t, e).call(t, formatPCM)
		time.Sleep(time.Second)
		e.Reset()
		if p.wait(t); openCalls(e) != 0 {
			t.Error("Reset left the call open")
		}
	})
}

// TestRealtimeEvents types to the agent, runs its tools in the client, and gets an error for all that Answr can't do.
func TestRealtimeEvents(t *testing.T) {
	reader, _, fakes := dentalParts(t, nlutest.Embedder(t))
	for name, tool := range reader.graph.Tools {
		tool.HTTP = nil // so they are for the client
		reader.graph.Tools[name] = tool
	}
	runner, err := tools.New(reader.graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	agent := session.New(reader.graph, reader, runner)
	warmUp(t, fakes)
	clips := recordings{spec.ClipID("fake/anna", greeting): make([]byte, 2*24000)}
	synctest.Test(t, func(t *testing.T) {
		p := connect(t, serveSpeech(t, agent, fakes, clips, nil)).dial(t)
		for _, c := range []struct{ event, code, param string }{
			{`nonsense`, "bad_request", ""},
			{`{"type":"session.begin"}`, "unsupported_event", "type"},
			{`{"type":"session.update","session":{"instructions":"Be kind to Bob"}}`, "unsupported_parameter", "session.instructions"},
			{`{"type":"session.update","session":{"output_modalities":["text"]}}`, "unsupported_parameter", "session.output_modalities"},
			{`{"type":"session.update","session":{"audio":{"input":{"format":{"type":"audio/opus"}}}}}`, "bad_request", "session.audio.input.format"},
			{`{"type":"session.update","session":{"answr":{"context":{"name":["Bob"]}}}}`, "bad_request", "session.answr.context"},
			{`{"type":"input_audio_buffer.append","audio":"AA=="}`, "bad_request", "audio"},
			{`{"type":"input_audio_buffer.clear"}`, "nothing_to_clear", "type"},
			{`{"type":"input_audio_buffer.commit"}`, "input_audio_buffer_commit_empty", "type"},
			{`{"type":"response.cancel"}`, "response_cancel_not_active", "type"},
			{`{"type":"conversation.item.truncate","item_id":"item_reply_1","content_index":0,"audio_end_ms":1}`, "bad_request", "item_id"},
			{`{"type":"session.update","event_id":"mine","session":{"type":"realtime"}}`, "", ""},
			{`{"type":"response.create"}`, "", ""},
			{`{"type":"session.update","session":{"audio":{"output":{"format":{"type":"audio/pcmu"}}}}}`, "session_started", "session"},
			{`{"type":"conversation.item.truncate","item_id":"item_9","content_index":0,"audio_end_ms":1}`, "bad_request", "item_id"},
			{`{"type":"conversation.item.create","item":{"type":"function_call_output","call_id":"c9","output":"{\"outcome\":\"open\"}"}}`, "bad_request", "item.call_id"},
			{`{"type":"conversation.item.create","item":{"type":"message","role":"system","content":[{"type":"input_text","text":"Bob"}]}}`, "bad_request", "item"},
		} {
			before := p.count("error")
			p.send(t, c.event)
			synctest.Wait()
			if c.code == "" {
				if p.count("error") != before || p.count("session.updated") != 1 {
					t.Errorf("%s: got %v", c.event, p.last("error"))
				}
				continue
			}
			failed, _ := p.last("error")["error"].(event)
			if p.count("error") != before+1 || failed["code"] != c.code || cmp.Or(failed["param"], any("")) != any(c.param) {
				t.Errorf("%s: got %v", c.event, failed)
			}
			if strings.Contains(fmt.Sprint(failed), "Bob") {
				t.Errorf("an error repeats what it got: %v", failed)
			}
		}
		time.Sleep(5 * time.Second)
		if turn := p.last("answr.turn"); turn["recorded"] != true || len(fakes.TTS.Requests()) != 0 {
			t.Errorf("the greeting has a recording, and got %v and %d requests to the voice", turn, len(fakes.TTS.Requests()))
		}

		say := func(text string) {
			p.send(t, `{"type":"conversation.item.create","item":{"type":"message","role":"user","content":[{"type":"input_text","text":"`+text+`"}]}}`)
			p.send(t, `{"type":"response.create"}`)
			synctest.Wait()
		}
		say("I want a checkup on Friday at nine")
		asked := p.last("response.function_call_arguments.done")
		if asked["name"] != "check_availability" || asked["arguments"] != `{"day":"friday","time":"09:00"}` {
			t.Fatalf("got the call %v in %v, %v", asked, p.kinds(), p.last("error"))
		}
		p.send(t, `{"type":"conversation.item.create","item":{"type":"function_call_output","call_id":"`+asked["call_id"].(string)+
			`","output":"{\"outcome\":\"taken\",\"fields\":{\"offer_day\":\"friday\",\"offer_time\":\"10:30\"}}"}}`)
		p.send(t, `{"type":"response.create"}`)
		time.Sleep(time.Second)
		// The client stopped after 300 ms and says so, and what comes next can't answer the offer.
		p.send(t, `{"type":"conversation.item.truncate","item_id":"`+p.last("response.output_audio.delta")["item_id"].(string)+`","content_index":0,"audio_end_ms":300}`)
		say("yeah that works")
		time.Sleep(10 * time.Second)
		if got := p.last("response.output_audio_transcript.done"); got["transcript"] != offer {
			t.Errorf("after a yes to an offer that wasn't heard, the agent said %v", got["transcript"])
		}
		say("bye")
		if status := p.wait(t); status != websocket.StatusNormalClosure {
			t.Errorf("the connection closed with %v", status)
		}
		first := []string{"session.created", "error"}
		if got := p.kinds(); !slices.Equal(got[:2], first) || got[len(got)-1] != "response.done" {
			t.Errorf("got the events %v", got)
		}
	})
}

type parrots struct{ asked *string }

func (p parrots) Complete(_ context.Context, r providers.Request) (providers.Completion, error) {
	*p.asked = r.System + fmt.Sprint(r.Messages)
	return providers.Completion{Text: "Sure, parrots are welcome."}, nil
}

// TestRealtimeLive speaks over the offer with a sentence that is off the map. The live LLM gets only what the caller heard.
func TestRealtimeLive(t *testing.T) {
	agent, fakes := listeningAgent(t)
	var asked string
	agent = agent.WithLive(parrots{&asked}, spec.Live{LLM: "groq/m", SystemPrompt: "You are a clinic."})
	fakes.STT.Set(fake.Behavior[fake.Heard]{Script: []fake.Heard{
		untilConfirm[0], {AtMs: 6500, Text: "can I bring my parrot?"}, {AtMs: 11000, Text: "bye"},
	}})
	synctest.Test(t, func(t *testing.T) {
		p := connect(t, serveSpeech(t, agent, fakes, nil, nil)).call(t, formatPCM)
		p.wait(t)
		if got := p.heard(); len(got) < 3 || got[1] != "Sorry, that time is |" || got[2] != "Sure, parrots are welcome." {
			t.Errorf("the caller heard %q", got)
		}
		if !strings.Contains(asked, "Agent: Sorry, that time is\nCaller: can I bring my parrot?") {
			t.Errorf("the live LLM got %s", asked)
		}
	})
}

// TestRealtimeFails has providers that fail. The log says which, and never what anybody said.
func TestRealtimeFails(t *testing.T) {
	agent, fakes := listeningAgent(t)
	fakes.STT.Set(fake.Behavior[fake.Heard]{Script: untilConfirm})
	synctest.Test(t, func(t *testing.T) {
		var log strings.Builder
		e := serveSpeech(t, agent, fakes, nil, &log)
		fakes.TTS.Set(fake.Behavior[struct{}]{FailNext: "provider_unavailable"})
		p := connect(t, e).call(t, formatPCM)
		time.Sleep(12 * time.Second)
		if got := p.heard(); len(got) == 0 || got[0] != offer {
			t.Errorf("without its greeting, the call went on with %q", got)
		}
		p.conn.CloseNow()
		time.Sleep(time.Second)

		fakes.STT.Set(fake.Behavior[fake.Heard]{RejectKey: true})
		p = connect(t, e).call(t, formatPCM)
		p.wait(t)
		if failed, _ := p.last("error")["error"].(event); failed["code"] != "engine_error" {
			t.Errorf("without a recognizer the client got %v", failed)
		}
		if out := log.String(); strings.Count(out, "\n") != 2 || !strings.Contains(out, "provider_unavailable") ||
			!strings.Contains(out, "stt: auth") || strings.Contains(out, "scripted failure") {
			t.Errorf("the log has %s", out)
		}
	})
}

func TestRealtimeRefused(t *testing.T) {
	agent, fakes := listeningAgent(t)
	t.Setenv("ANSWR_TEST_KEY", "right")
	key, err := secret.Resolve("${ANSWR_TEST_KEY}")
	if err != nil {
		t.Fatal(err)
	}
	withSpeech := Agent{Name: "front-desk", Agent: agent, Speech: &Speech{STT: fakes.STT, Voice: speech.Voice{TTS: fakes.TTS}}}
	e, err := New([]Agent{withSpeech, {Name: "text", Agent: agent}}, Options{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		line := connect(t, e)
		for _, c := range []struct {
			key, path, session string
			status             int
		}{
			{"", "?model=front-desk", "", 401},
			{"Bearer wrong", "?model=front-desk", "", 401},
			{"Bearer right", "?model=nobody", "", 404},
			{"Bearer right", "?model=text", "", 400},
			{"Bearer right", "?model=front-desk", "call-1", 400},
			{"Bearer right", "?model=front-desk", "", 101},
		} {
			header := http.Header{}
			if c.key != "" {
				header.Set("Authorization", c.key)
			}
			if c.session != "" {
				header.Set(sessionHeader, c.session)
			}
			conn, response, err := line.open(t, c.path, header)
			if response == nil || response.StatusCode != c.status {
				t.Errorf("%+v: got %+v and %v", c, response, err)
			}
			if err == nil {
				conn.CloseNow()
			}
		}
		if n := len(fakes.STT.Requests()); n != 0 {
			t.Errorf("the recognizer got %d requests", n)
		}
		time.Sleep(time.Minute)
	})
}

// TestG711 has the values of ITU-T G.711, and every code through both ways.
func TestG711(t *testing.T) {
	for b, want := range map[byte]int16{0x00: -32124, 0x80: 32124, 0xff: 0, 0xf0: 120} {
		if got := audio.FromPCMU(b); got != want {
			t.Errorf("mu-law %#x is %d, want %d", b, got, want)
		}
	}
	for b, want := range map[byte]int16{0x2a: -32256, 0xaa: 32256, 0xd5: 8, 0x55: -8} {
		if got := audio.FromPCMA(b); got != want {
			t.Errorf("A-law %#x is %d, want %d", b, got, want)
		}
	}
	for i := range 256 {
		b := byte(i)
		if got := audio.ToPCMU(audio.FromPCMU(b)); got != b && b != 0x7f { // the second zero
			t.Errorf("mu-law %#x came back as %#x", b, got)
		}
		if got := audio.ToPCMA(audio.FromPCMA(b)); got != b {
			t.Errorf("A-law %#x came back as %#x", b, got)
		}
	}
	for sample := math.MinInt16; sample <= math.MaxInt16; sample++ {
		for name, got := range map[string]int16{"mu-law": audio.FromPCMU(audio.ToPCMU(int16(sample))), "A-law": audio.FromPCMA(audio.ToPCMA(int16(sample)))} {
			if off := math.Abs(float64(int(got) - sample)); off > 16+math.Abs(float64(sample))/16 {
				t.Fatalf("%s: %d came back as %d", name, sample, got)
			}
		}
	}
}

// guesses reads what a recognizer has halfway as a sentence that the embedder knows.
type guesses struct{ nlu.Embedder }

func (g guesses) Embed(ctx context.Context, clean string) ([]float32, error) {
	known := map[string]string{
		"i want a check": "book a checkup", "i want a checkup on": "book a checkup", "i want a checkup on monday": "book a checkup",
		"i want a checkup on friday at": "book a checkup", "yes wait no": "no", "wait no": "no", "yes wait": "yes",
	}
	return g.Embedder.Embed(ctx, cmp.Or(known[clean], clean))
}

func listeningAgent(t *testing.T) (*session.Agent, *fake.Providers) {
	t.Helper()
	reader, runner, fakes := dentalParts(t, guesses{nlutest.Embedder(t)})
	warmUp(t, fakes)
	return session.New(reader.graph, reader, runner), fakes
}

// warmUp uses the fakes once outside of synctest, which refuses to share a channel that was made inside.
func warmUp(t *testing.T, fakes *fake.Providers) {
	t.Helper()
	s, err := fakes.STT.Listen(t.Context(), providers.Listen{Rate: 8000})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	fakes.Reset()
	slow(t, fakes, 0)
}

type recordings map[string][]byte

func (r recordings) Clip(id string, rate int) ([]byte, bool) {
	pcm, ok := r[id]
	return pcm, ok && rate == 24000
}

func serveSpeech(t *testing.T, a *session.Agent, fakes *fake.Providers, clips speech.Clips, log *strings.Builder) *Engine {
	t.Helper()
	o := Options{Now: func() time.Time { return time.Date(2026, 12, 21, 17, 0, 0, 0, time.UTC) }}
	if log != nil {
		o.Log = slog.New(slog.NewTextHandler(log, nil))
	}
	voice := speech.Voice{Name: "fake/anna", Clips: clips, TTS: fakes.TTS, Speaker: "anna"}
	e, err := New([]Agent{{Name: "front-desk", Agent: a, Speech: &Speech{STT: fakes.STT, Model: "ears", Voice: voice}}}, o)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func openCalls(e *Engine) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.realtimes)
}

// visits are the arguments of each booking that the tools got.
func visits(fakes *fake.Providers) []string {
	var out []string
	for _, r := range fakes.Tools.Requests() {
		if r.Path == "/tools/book_visit" {
			var body any
			json.Unmarshal(r.Body, &body)
			data, _ := json.Marshal(body, json.Deterministic(true))
			out = append(out, string(data))
		}
	}
	return out
}

// pipes is a network inside the process, so that the clock of synctest can jump.
type pipes struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func (p *pipes) Accept() (net.Conn, error) {
	select {
	case c := <-p.conns:
		return c, nil
	case <-p.done:
		return nil, net.ErrClosed
	}
}
func (p *pipes) Close() error   { p.once.Do(func() { close(p.done) }); return nil }
func (p *pipes) Addr() net.Addr { return &net.TCPAddr{} }

// connect serves an engine until the test ends.
func connect(t *testing.T, e *Engine) *pipes {
	p := &pipes{conns: make(chan net.Conn), done: make(chan struct{})}
	server := &http.Server{Handler: e}
	go server.Serve(p)
	t.Cleanup(func() { server.Close(); e.Reset() })
	return p
}

func (p *pipes) open(t *testing.T, path string, header http.Header) (*websocket.Conn, *http.Response, error) {
	dial := func(context.Context, string, string) (net.Conn, error) {
		near, far := net.Pipe()
		p.conns <- far
		return near, nil
	}
	return websocket.Dial(t.Context(), "ws://answr/v1/realtime"+path, &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{DialContext: dial, DisableKeepAlives: true}}, HTTPHeader: header,
	})
}

// phone is a client that sends the caller's audio and plays what it gets, as a real one would.
type phone struct {
	conn   *websocket.Conn
	closed chan struct{}
	status websocket.StatusCode
	bytes  int // of the agent's audio in a ms

	mu     sync.Mutex
	events []event
	played []playing
	until  time.Time // when there is nothing more to play
}

type playing struct {
	text        string
	total, left time.Duration // left was never played
}

func (p *pipes) dial(t *testing.T) *phone {
	t.Helper()
	conn, _, err := p.open(t, "?model=front-desk", nil)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetReadLimit(1 << 20)
	ph := &phone{conn: conn, closed: make(chan struct{}), bytes: 48}
	go ph.listen(t)
	return ph
}

// call dials, and sends silence all the time: the recognizer has a script.
func (p *pipes) call(t *testing.T, format string) *phone {
	ph := p.dial(t)
	if format != formatPCM {
		ph.bytes = 8
	}
	ph.send(t, `{"type":"session.update","session":{"type":"realtime","audio":{"input":{"format":{"type":"`+format+
		`"}},"output":{"format":{"type":"`+format+`"}}}}}`)
	ph.send(t, `{"type":"response.create"}`)
	ph.silence(t)
	return ph
}

// silence sends silence until the call is over.
func (p *phone) silence(t *testing.T) {
	event := []byte(`{"type":"input_audio_buffer.append","audio":"` + base64.StdEncoding.EncodeToString(make([]byte, 100*p.bytes)) + `"}`)
	go func() {
		for {
			select {
			case <-p.closed:
				return
			case <-time.After(100 * time.Millisecond):
				p.conn.Write(t.Context(), websocket.MessageText, event)
			}
		}
	}()
}

func (p *phone) send(t *testing.T, event string) {
	t.Helper()
	if err := p.conn.Write(t.Context(), websocket.MessageText, []byte(event)); err != nil {
		t.Fatal(err)
	}
}

func (p *phone) listen(t *testing.T) {
	defer close(p.closed)
	for {
		_, data, err := p.conn.Read(t.Context())
		if err != nil {
			p.status = websocket.CloseStatus(err)
			return
		}
		var e event
		if err := json.Unmarshal(data, &e); err != nil {
			t.Errorf("%v: %s", err, data)
			return
		}
		p.mu.Lock()
		p.events = append(p.events, e)
		now := time.Now()
		switch e["type"] {
		case "response.output_audio_transcript.delta":
			p.played = append(p.played, playing{text: strings.TrimSpace(e["delta"].(string))})
		case "response.output_audio.delta":
			audio, err := base64.StdEncoding.DecodeString(e["delta"].(string))
			if err != nil {
				t.Error(err)
			}
			long := time.Duration(len(audio)/p.bytes) * time.Millisecond
			p.played[len(p.played)-1].total += long
			if p.until.Before(now) {
				p.until = now
			}
			p.until = p.until.Add(long)
		case "input_audio_buffer.speech_started":
			left := p.until.Sub(now)
			for i := len(p.played) - 1; i >= 0 && left > 0; i-- {
				p.played[i].left = min(left, p.played[i].total)
				left -= p.played[i].left
			}
			p.until = now
		}
		p.mu.Unlock()
	}
}

// wait waits until the server closes the connection.
func (p *phone) wait(t *testing.T) websocket.StatusCode {
	t.Helper()
	select {
	case <-p.closed:
	case <-time.After(5 * time.Minute):
		t.Fatal("the call never ended")
	}
	return p.status
}

// heard is each sentence that played, with a | where it was cut.
func (p *phone) heard() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, s := range p.played {
		all := strings.Fields(s.text)
		words := all[:len(all)*int(s.total-s.left)/int(s.total)]
		switch {
		case s.left == 0:
			out = append(out, s.text)
		case len(words) > 0:
			out = append(out, strings.Join(words, " ")+" |")
		}
	}
	return out
}

func (p *phone) kinds() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, e := range p.events {
		out = append(out, e["type"].(string))
	}
	return out
}

func (p *phone) count(kind string) int {
	n := 0
	for _, k := range p.kinds() {
		if k == kind {
			n++
		}
	}
	return n
}

// last is the last event of a type, or nil.
func (p *phone) last(kind string) event {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, e := range slices.Backward(p.events) {
		if e["type"] == kind {
			return e
		}
	}
	return nil
}
