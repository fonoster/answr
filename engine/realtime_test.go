package engine

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net"
	"net/http"
	"path/filepath"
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
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
	"github.com/fonoster/answr/speech"
)

const (
	greeting = "Thanks for calling Bright Smile Dental. How can I help you?"
	offer    = "Sorry, that time is taken. The closest I have is Friday at ten thirty. Would that work?"
	askName  = "What's your first and last name?"
	confirm  = "So that's a checkup on Friday at ten thirty. Shall I book it?"
	allSet   = "You're all set for Friday at ten thirty. If you're new here, please come ten minutes early to fill in a form."
	anything = "Is there anything else I can help you with?"
	goodbye  = "Thanks for calling. Have a great day!"
	sorry    = "Sorry, I can't reach our system right now."

	visit = `{"day":"friday","name":"Bob Smith","service":"checkup","time":"10:30"}`
)

// untilConfirm gets the agent to say the confirm from 15 s to 18.7 s. Each character of a reply takes 60 ms.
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
				fake.Heard{AtMs: 16000, Text: "yep"}, // 1 s into the confirm, which then plays again until 20.2 s
				fake.Heard{AtMs: 23000, Text: "yep"}, fake.Heard{AtMs: 34000, Text: "bye"}),
			heard:  []string{greeting, offer, askName, "So that's a |", confirm, allSet, anything, goodbye},
			booked: []string{visit},
		},
		"a yes over the last words of a question books": {
			says:   after(fake.Heard{AtMs: 18400, Text: "yep"}, fake.Heard{AtMs: 31000, Text: "bye"}),
			heard:  []string{greeting, offer, askName, strings.TrimSuffix(confirm, " it?") + " |", allSet, anything, goodbye},
			booked: []string{visit},
		},
		"a yes that comes late was said before the question": {
			// The confirm plays from 29 s to 32.7 s. The yes was said 1 s into it, and comes when it is over.
			says: []fake.Heard{
				untilConfirm[0], {AtMs: 16000, Text: "yeah that works"}, {AtMs: 24000, Text: "My name is Bob Smith"},
				{AtMs: 30000, Text: "yep"}, {AtMs: 42000, Text: "bye"},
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
				line := connect(t, serveSpeech(t, agent, fakes, nil, &log), fakes.tools)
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
				if c.delay == 0 && log.Len() > 0 {
					t.Errorf("the log has %s", &log)
				}
			})
		})
	}
}

type realtimeCase struct {
	ID      string          `json:"id"`
	Title   string          `json:"title"`
	Format  string          `json:"format"`
	Graph   string          `json:"graph"`
	Date    string          `json:"date"`
	Matches matches         `json:"matches"`
	Tools   []spec.EvalTool `json:"tools"`
	Hears   []fake.Heard    `json:"hears"`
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
	fakes := newFakes(t, g, c.Tools)
	reader, err := nlu.NewReader(g, c.Matches)
	if err != nil {
		t.Fatal(err)
	}
	warmUp(t, fakes)
	fakes.STT.Set(fake.Behavior[fake.Heard]{Script: c.Hears})
	synctest.Test(t, func(t *testing.T) {
		p := connect(t, serveSpeech(t, session.New(g, reader), fakes, nil, nil), fakes.tools).dial(t)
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

// TestENG051_Silence has a caller who says nothing. The greeting plays until 3.54 s.
func TestENG051_Silence(t *testing.T) {
	const there, again = "Are you still there?", "Shall I book the checkup on Friday at ten thirty?" // the first plays for 1.2 s
	guess := new(false)
	for name, c := range map[string]struct {
		says   []fake.Heard
		at     map[int][]string // what was heard by then, in ms
		booked []string
	}{
		"nobody speaks": {
			at: map[int][]string{13500: {greeting}, 13600: {greeting, there}, 24700: {greeting, there}, 24800: {greeting, there, goodbye}},
		},
		"not while the caller speaks": {
			says: []fake.Heard{
				{AtMs: 13000, Text: "I want", Final: guess}, {AtMs: 14400, Text: "I want a checkup", Final: guess},
				{AtMs: 15800, Text: "I want a checkup on Friday at nine"}, {AtMs: 24000, Text: "bye"},
			},
			at: map[int][]string{23000: {greeting, offer}, 25000: {greeting, offer, goodbye}},
		},
		"a yes after it books once": {
			says: append(slices.Clone(untilConfirm), fake.Heard{AtMs: 38500, Text: "yep"}, fake.Heard{AtMs: 50000, Text: "bye"}),
			at: map[int][]string{
				28500: {greeting, offer, askName, confirm},
				31000: {greeting, offer, askName, confirm, there, again},
				51000: {greeting, offer, askName, confirm, there, again, allSet, anything, goodbye},
			},
			booked: []string{visit},
		},
	} {
		t.Run(name, func(t *testing.T) {
			agent, fakes := listeningAgent(t)
			fakes.STT.Set(fake.Behavior[fake.Heard]{Script: c.says})
			synctest.Test(t, func(t *testing.T) {
				p := connect(t, serveSpeech(t, agent, fakes, nil, nil), fakes.tools).call(t, formatPCM)
				began := time.Now()
				for _, ms := range slices.Sorted(maps.Keys(c.at)) {
					time.Sleep(time.Until(began.Add(time.Duration(ms) * time.Millisecond)))
					if got := p.heard(); !slices.Equal(got, c.at[ms]) {
						t.Errorf("by %d ms the caller heard\n%s\nwant\n%s", ms, strings.Join(got, "\n"), strings.Join(c.at[ms], "\n"))
					}
				}
				if status := p.wait(t); status != websocket.StatusNormalClosure {
					t.Errorf("the connection closed with %v", status)
				}
				if got := visits(fakes); !slices.Equal(got, c.booked) {
					t.Errorf("booked %v, want %v", got, c.booked)
				}
			})
		})
	}
}

// stuckVoice hangs at a text: the first time that it has to say it, after some of its sound. always is for every time.
type stuckVoice struct {
	providers.TTS
	at     string
	after  int // bytes
	always bool
	hung   *int
}

func (v stuckVoice) Speak(ctx context.Context, s providers.Speech) (io.ReadCloser, error) {
	pcm, err := v.TTS.Speak(ctx, s)
	if err != nil || s.Text != v.at || *v.hung > 0 && !v.always {
		return pcm, err
	}
	*v.hung++
	if v.after == 0 {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return struct {
		io.Reader
		io.Closer
	}{io.MultiReader(io.LimitReader(pcm, int64(v.after)), untilDone{ctx}), pcm}, nil
}

type untilDone struct{ ctx context.Context }

func (u untilDone) Read([]byte) (int, error) { <-u.ctx.Done(); return 0, u.ctx.Err() }

// TestENG052_AVoiceThatHangs never leaves the caller in silence, and nothing it didn't say counts as heard.
func TestENG052_AVoiceThatHangs(t *testing.T) {
	recorded := recordings{spec.ClipID("fake/anna", sorry): make([]byte, 2*24000)} // 1 s
	yes := func(ms int) fake.Heard { return fake.Heard{AtMs: ms, Text: "yep"} }
	bye := func(ms int) fake.Heard { return fake.Heard{AtMs: ms, Text: "bye"} }
	for name, c := range map[string]struct {
		voice  stuckVoice
		clips  recordings
		says   []fake.Heard
		heard  []string
		booked []string
		status websocket.StatusCode
		by     time.Duration // the call is over
	}{
		"at the goodbye the call still ends": {
			voice: stuckVoice{at: goodbye}, clips: recorded, says: []fake.Heard{bye(5000)},
			heard: []string{greeting}, status: websocket.StatusNormalClosure, by: 11 * time.Second,
		},
		"with nothing to say the call ends with an error": {
			voice: stuckVoice{at: offer}, says: untilConfirm[:1],
			heard: []string{greeting}, status: websocket.StatusInternalError, by: 11 * time.Second,
		},
		"a yes to a question that wasn't said books nothing": {
			voice: stuckVoice{at: confirm}, clips: recorded, says: append(slices.Clone(untilConfirm), yes(22500), yes(30000), bye(41000)),
			heard:  []string{greeting, offer, askName, sorry, confirm, allSet, anything, goodbye},
			booked: []string{visit}, status: websocket.StatusNormalClosure, by: 50 * time.Second,
		},
		"in the middle of a question": { // 1 s of it, and the caller answers over the apology
			voice: stuckVoice{at: confirm, after: 48000}, clips: recorded, says: append(slices.Clone(untilConfirm), yes(20500), yes(30000), bye(41000)),
			heard:  []string{greeting, offer, askName, confirm, "Sorry, I can't reach |", confirm, allSet, anything, goodbye},
			booked: []string{visit}, status: websocket.StatusNormalClosure, by: 50 * time.Second,
		},
		"after the booking it isn't booked again": {
			voice: stuckVoice{at: allSet}, clips: recorded, says: append(slices.Clone(untilConfirm), yes(21500), yes(30000), bye(41000)),
			heard:  []string{greeting, offer, askName, confirm, sorry, allSet, anything, goodbye},
			booked: []string{visit}, status: websocket.StatusNormalClosure, by: 50 * time.Second,
		},
	} {
		t.Run(name, func(t *testing.T) {
			agent, fakes := listeningAgent(t)
			fakes.STT.Set(fake.Behavior[fake.Heard]{Script: c.says})
			synctest.Test(t, func(t *testing.T) {
				var log strings.Builder
				e := serveSpeech(t, agent, fakes, c.clips, &log)
				c.voice.TTS, c.voice.hung = fakes.TTS, new(0)
				e.agents[0].Speech.Voice.TTS = c.voice
				began := time.Now()
				p := connect(t, e, fakes.tools).call(t, formatPCM)
				if status := p.wait(t); status != c.status || time.Since(began) > c.by {
					t.Errorf("the connection closed with %v after %v", status, time.Since(began))
				}
				if got := p.heard(); !slices.Equal(got, c.heard) {
					t.Errorf("the caller heard\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.heard, "\n"))
				}
				if got := visits(fakes); !slices.Equal(got, c.booked) {
					t.Errorf("booked %v, want %v", got, c.booked)
				}
				if want := c.status == websocket.StatusInternalError; (p.count("error") == 1) != want {
					t.Errorf("got %d errors", p.count("error"))
				}
				if out := log.String(); !strings.Contains(out, "the voice failed") || !strings.Contains(out, "provider_timeout") {
					t.Errorf("the log has %q", out)
				}
			})
		})
	}
}

// slowEars takes a while to connect.
type slowEars struct {
	providers.STT
	takes time.Duration
}

func (s slowEars) Listen(ctx context.Context, l providers.Listen) (providers.Stream, error) {
	select {
	case <-time.After(s.takes):
		return s.STT.Listen(ctx, l)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// eagerEars says at each guess that the caller seems to be done.
type eagerEars struct{ providers.STT }

func (e eagerEars) Listen(ctx context.Context, l providers.Listen) (providers.Stream, error) {
	s, err := e.STT.Listen(ctx, l)
	if err != nil {
		return nil, err
	}
	out := make(chan providers.Transcript)
	go func() {
		defer close(out)
		for t := range s.Transcripts() {
			t.Ended = true
			out <- t
		}
	}()
	return eagerStream{s, out}, nil
}

type eagerStream struct {
	providers.Stream
	out <-chan providers.Transcript
}

func (s eagerStream) Transcripts() <-chan providers.Transcript { return s.out }

// TestYesBut has a caller who seems to be done after a "yes" to the booking, and goes on.
func TestYesBut(t *testing.T) {
	for name, c := range map[string]struct {
		says   []fake.Heard
		booked []string
	}{
		"goes on": {[]fake.Heard{{AtMs: 21000, Text: "yes", Final: new(false)}, {AtMs: 21600, Text: "yes but make it two thirty"}}, nil},
		"done":    {[]fake.Heard{{AtMs: 21000, Text: "yes", Final: new(false)}, {AtMs: 21600, Text: "Yes."}}, []string{visit}},
	} {
		t.Run(name, func(t *testing.T) {
			agent, fakes := listeningAgent(t)
			fakes.STT.Set(fake.Behavior[fake.Heard]{Script: append(slices.Clone(untilConfirm), c.says...)})
			synctest.Test(t, func(t *testing.T) {
				e := serveSpeech(t, agent, fakes, nil, nil)
				e.agents[0].Speech.STT = eagerEars{fakes.STT}
				p := connect(t, e, fakes.tools).call(t, formatPCM)
				time.Sleep(24 * time.Second)
				if got := visits(fakes); !slices.Equal(got, c.booked) {
					t.Errorf("booked %v, want %v, after %q", got, c.booked, p.heard())
				}
				p.conn.CloseNow()
			})
		})
	}
}

func TestENG053_ARecognizerThatIsSlowToConnect(t *testing.T) {
	for name, c := range map[string]struct {
		takes  time.Duration
		heard  []string
		status websocket.StatusCode
		by     time.Duration
	}{
		"what the caller said meanwhile isn't lost": {4 * time.Second, []string{greeting, goodbye}, websocket.StatusNormalClosure, 10 * time.Second},
		"too slow": {time.Hour, []string{greeting}, websocket.StatusInternalError, 6 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			agent, fakes := listeningAgent(t)
			fakes.STT.Set(fake.Behavior[fake.Heard]{Script: []fake.Heard{{AtMs: 2000, Text: "bye"}}})
			synctest.Test(t, func(t *testing.T) {
				e := serveSpeech(t, agent, fakes, nil, nil)
				e.agents[0].Speech.STT = slowEars{fakes.STT, c.takes}
				began := time.Now()
				p := connect(t, e, fakes.tools).call(t, formatPCM)
				if status := p.wait(t); status != c.status || time.Since(began) > c.by {
					t.Errorf("the connection closed with %v after %v", status, time.Since(began))
				}
				if got := p.heard(); !slices.Equal(got, c.heard) {
					t.Errorf("the caller heard %q", got)
				}
				if failed, _ := p.last("error")["error"].(event); (failed["code"] == "unavailable") != (c.status == websocket.StatusInternalError) {
					t.Errorf("got the error %v", failed)
				}
			})
		})
	}
}

// TestENG060_LateWords has a recognizer on a slow network. The log says so once for each call, and without the words.
func TestENG060_LateWords(t *testing.T) {
	for name, c := range map[string]struct {
		delay int // of the recognizer, in ms
		log   string
	}{
		"in time": {1900, ""},
		"late":    {2550, "level=WARN msg=\"the caller's words come late\" agent=front-desk session=<id> late=2.5s\n"},
	} {
		t.Run(name, func(t *testing.T) {
			agent, fakes := listeningAgent(t)
			fakes.STT.Set(fake.Behavior[fake.Heard]{DelayMs: c.delay, Script: []fake.Heard{
				{AtMs: 4500, Text: "I want a checkup on Friday at nine"}, {AtMs: 14000, Text: "yeah that works"}, {AtMs: 24000, Text: "bye"},
			}})
			synctest.Test(t, func(t *testing.T) {
				var log strings.Builder
				p := connect(t, serveSpeech(t, agent, fakes, nil, &log), fakes.tools).call(t, formatPCM)
				p.wait(t)
				_, got, _ := strings.Cut(log.String(), " ") // without the time
				session, _ := p.last("session.created")["session"].(event)
				if want := strings.ReplaceAll(c.log, "<id>", fmt.Sprint(session["id"])); got != want {
					t.Errorf("the log has %q, want %q", got, want)
				}
			})
		})
	}
}

// TestENG054_OneMoment runs the tools in the client, which can take its time. The agent says that it tries again before it does.
func TestENG054_OneMoment(t *testing.T) {
	agent, fakes := clientAgent(t)
	synctest.Test(t, func(t *testing.T) {
		p := connect(t, serveSpeech(t, agent, fakes, nil, nil), fakes.tools).call(t, formatPCM)
		time.Sleep(5 * time.Second)
		say := func(text string) {
			p.send(t, `{"type":"conversation.item.create","item":{"type":"message","role":"user","content":[{"type":"input_text","text":"`+text+`"}]}}`)
			p.send(t, `{"type":"response.create"}`)
			time.Sleep(time.Second)
		}
		answer := func(output string) {
			output = strings.ReplaceAll(output, `"`, `\"`)
			p.send(t, `{"type":"conversation.item.create","item":{"type":"function_call_output","call_id":"`+
				p.last("response.function_call_arguments.done")["call_id"].(string)+`","output":"`+output+`"}}`)
			time.Sleep(5 * time.Second)
		}
		const calls = "response.function_call_arguments.done"
		say("I want a checkup on Friday at nine")
		if got := p.heard(); p.count(calls) != 1 || !slices.Equal(got, []string{greeting}) {
			t.Fatalf("after %d calls the caller heard %q", p.count(calls), got)
		}
		answer(`{"outcome":"error"}`)
		if got := p.heard(); p.count(calls) != 2 || len(got) != 2 || got[1] != "One moment, please." {
			t.Fatalf("while the tool runs again, after %d calls, the caller heard %q", p.count(calls), got)
		}
		answer(`{"outcome":"taken","fields":{"offer_day":"friday","offer_time":"10:30"}}`)
		if got := p.heard(); len(got) != 3 || got[2] != offer {
			t.Fatalf("the caller heard %q", got)
		}
		if done := p.last("response.output_audio_transcript.done")["transcript"]; done != "One moment, please. "+offer {
			t.Errorf("the reply is %q", done)
		}
		time.Sleep(2 * time.Second)
		say("yeah that works")
		if got := p.heard(); got[len(got)-1] != askName {
			t.Errorf("the offer was heard, and then %q", got)
		}
		p.conn.CloseNow()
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
			fakes.tools.set(dentalResults(t), 100*time.Millisecond, false)
			fakes.STT.Set(fake.Behavior[fake.Heard]{Script: append(slices.Clone(untilConfirm), fake.Heard{AtMs: 21000, Text: "yep"})})
			synctest.Test(t, func(t *testing.T) {
				e := serveSpeech(t, agent, fakes, nil, nil)
				p := connect(t, e, fakes.tools).call(t, formatPCM)
				if c.during {
					for bookings(fakes) == 0 {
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
		p := connect(t, e, fakes.tools).call(t, formatPCM)
		time.Sleep(time.Second)
		e.Reset()
		if p.wait(t); openCalls(e) != 0 {
			t.Error("Reset left the call open")
		}
	})
}

// clientAgent has a client whose tools the test answers.
func clientAgent(t *testing.T) (*session.Agent, fakes) {
	t.Helper()
	reader, fakes := dentalParts(t, nlutest.Embedder(t))
	fakes.tools.byHand = true
	warmUp(t, fakes)
	return session.New(reader.graph, reader), fakes
}

// TestRealtimeEvents types to the agent, runs its tools in the client, and gets an error for all that Answr can't do.
func TestRealtimeEvents(t *testing.T) {
	agent, fakes := clientAgent(t)
	clips := recordings{spec.ClipID("fake/anna", greeting): make([]byte, 2*24000)}
	synctest.Test(t, func(t *testing.T) {
		p := connect(t, serveSpeech(t, agent, fakes, clips, nil), fakes.tools).dial(t)
		for _, c := range []struct{ event, code, param string }{
			{`nonsense`, "bad_request", ""},
			{`{"type":"session.begin"}`, "unsupported_event", "type"},
			{`{"type":"session.update","session":{"output_modalities":["text"]}}`, "unsupported_parameter", "session.output_modalities"},
			{`{"type":"session.update","session":{"audio":{"input":{"format":{"type":"audio/opus"}}}}}`, "bad_request", "session.audio.input.format"},
			{`{"type":"session.update","session":{"answr":{"context":{"name":["Bob"]}}}}`, "bad_request", "session.answr.context"},
			{`{"type":"session.update","session":{"model":"another"}}`, "unsupported_parameter", "session.model"},
			{`{"type":"response.create","response":{"conversation":"none"}}`, "unsupported_parameter", "response"},
			{`{"type":"response.create","response":{"input":[]}}`, "unsupported_parameter", "response"},
			{`{"type":"input_audio_buffer.append","audio":"AA=="}`, "bad_request", "audio"},
			{`{"type":"input_audio_buffer.clear"}`, "nothing_to_clear", "type"},
			{`{"type":"input_audio_buffer.commit"}`, "input_audio_buffer_commit_empty", "type"},
			{`{"type":"response.cancel"}`, "response_cancel_not_active", "type"},
			{`{"type":"conversation.item.truncate","item_id":"item_reply_1","content_index":0,"audio_end_ms":1}`, "bad_request", "item_id"},
			{`{"type":"session.update","event_id":"mine","session":{"type":"realtime","tools":` + string(fakes.tools.offers(true)) + `}}`, "", ""},
			{`{"type":"response.create"}`, "", ""},
			{`{"type":"session.update","session":{"audio":{"output":{"format":{"type":"audio/pcmu"}}}}}`, "session_started", "session"},
			{`{"type":"conversation.item.truncate","item_id":"item_9","content_index":0,"audio_end_ms":1}`, "bad_request", "item_id"},
			{`{"type":"conversation.item.create","item":{"type":"function_call_output","call_id":"c9","output":"{\"outcome\":\"open\"}"}}`, "bad_request", "item.call_id"},
			{`{"type":"conversation.item.create","item":{"type":"message","role":"assistant","content":[{"type":"input_text","text":"Bob"}]}}`, "bad_request", "item"},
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
		before := len(p.heard())
		time.Sleep(12 * time.Second)
		if got := p.heard()[before:]; len(got) != 0 {
			t.Errorf("ENG-051: while a tool runs, the agent said %q", got)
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
		untilConfirm[0], {AtMs: 6000, Text: "can I bring my parrot?"}, {AtMs: 11000, Text: "bye"},
	}})
	synctest.Test(t, func(t *testing.T) {
		var log strings.Builder
		p := connect(t, serveSpeech(t, agent, fakes, nil, &log), fakes.tools).dial(t)
		// What an app for OpenAI sends. Answr has no use for the voice and the pauses.
		p.send(t, `{"type":"session.update","session":{"type":"realtime","instructions":"The clinic is painted green.","tools":`+
			string(fakes.tools.offers(true))+`,"tool_choice":"auto","audio":{"input":{"turn_detection":{"type":"server_vad"}},"output":{"voice":"marin"}}}}`)
		p.send(t, `{"type":"conversation.item.create","item":{"type":"message","role":"system","content":[{"type":"input_text","text":"It is raining."}]}}`)
		p.send(t, `{"type":"response.create"}`)
		p.silence(t)
		p.wait(t)
		if n := p.count("error"); n != 0 {
			t.Errorf("got %v", p.last("error"))
		}
		for _, name := range []string{"session.audio.input.turn_detection", "session.audio.output.voice"} {
			if strings.Count(log.String(), "field="+name) != 1 {
				t.Errorf("%s isn't in the log once:\n%s", name, log.String())
			}
		}
		if !strings.Contains(asked, "The clinic is painted green.\n\nIt is raining.") || strings.Contains(log.String(), "green") {
			t.Errorf("the live LLM got %s\nand the log has %s", asked, log.String())
		}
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
		p := connect(t, e, fakes.tools).call(t, formatPCM)
		time.Sleep(12 * time.Second)
		if got := p.heard(); len(got) < 2 || got[0] != sorry || got[1] != offer {
			t.Errorf("without its greeting, the call went on with %q", got)
		}
		p.conn.CloseNow()
		time.Sleep(time.Second)

		fakes.STT.Set(fake.Behavior[fake.Heard]{RejectKey: true})
		p = connect(t, e, fakes.tools).call(t, formatPCM)
		p.wait(t)
		if failed, _ := p.last("error")["error"].(event); failed["code"] != "unavailable" {
			t.Errorf("without a recognizer the client got %v", failed)
		}
		if out := log.String(); strings.Count(out, "\n") != 2 || !strings.Contains(out, "provider_unavailable") ||
			!strings.Contains(out, "stt: auth") || strings.Contains(out, "scripted failure") {
			t.Errorf("the log has %s", out)
		}
	})
}

// TestENG079_ToolsOfAnOpenAIClient has the fields that OpenAI's own clients send, and a client that turns its tools off and on.
func TestENG079_ToolsOfAnOpenAIClient(t *testing.T) {
	agent, fakes := clientAgent(t)
	fakes.tools.byHand = true
	synctest.Test(t, func(t *testing.T) {
		p := connect(t, serveSpeech(t, agent, fakes, nil, nil), fakes.tools).dial(t)
		defer func() { p.conn.CloseNow(); time.Sleep(time.Second) }()
		update := func(session string) { p.send(t, `{"type":"session.update","session":{"type":"realtime",`+session+`}}`) }
		say := func(text string) {
			p.send(t, `{"type":"conversation.item.create","previous_item_id":"root","item":{"type":"message","status":"completed","role":"user","content":[{"type":"input_text","text":"`+text+`"}]}}`)
			p.send(t, `{"type":"response.create"}`)
			time.Sleep(14 * time.Second) // never the second of a ping: this network has no buffer
		}
		update(`"tool_choice":"none"`)
		update(`"tools":` + string(fakes.tools.offers(true)))
		p.send(t, `{"type":"response.create"}`)
		time.Sleep(4 * time.Second)
		say("I want a checkup on Friday at nine")
		if n := p.count("response.function_call_arguments.done"); n != 0 {
			t.Errorf("with tool_choice none, the client was asked for %d tools", n)
		}
		update(`"tool_choice":"auto"`)
		say("I want a checkup on Friday at nine")
		asked := p.last("response.function_call_arguments.done")
		if asked["name"] != "check_availability" {
			t.Fatalf("with its tools on again, the client got %v", p.kinds())
		}
		if id := asked["call_id"].(string); len(id) > 32 {
			t.Errorf("the id %s has %d characters. LiveKit sends back a hash of one that is over 32", id, len(id))
		}
		p.send(t, `{"type":"conversation.item.create","previous_item_id":"item_1","item":{"type":"function_call_output","call_id":"`+asked["call_id"].(string)+
			`","output":"{\"outcome\":\"taken\",\"fields\":{\"offer_day\":\"friday\",\"offer_time\":\"10:30\"}}"}}`)
		time.Sleep(10 * time.Second)
		if got := p.heard(); len(got) == 0 || got[len(got)-1] != offer {
			t.Errorf("after the result the agent said %q, with the error %v", got, p.last("error"))
		}
		p.send(t, `{"type":"response.cancel","response_id":"resp_1"}`)
		time.Sleep(time.Second)
		if failed := p.last("error"); len(failed) != 0 {
			t.Errorf("got the error %v", failed)
		}
	})
}

// TestRealtimeUpdate changes the instructions and the tools all the time while the agent speaks. It is for the race detector.
func TestRealtimeUpdate(t *testing.T) {
	agent, fakes := listeningAgent(t)
	fakes.STT.Set(fake.Behavior[fake.Heard]{Script: untilConfirm[:1]})
	synctest.Test(t, func(t *testing.T) {
		p := connect(t, serveSpeech(t, agent, fakes, nil, nil), fakes.tools).call(t, formatPCM)
		update := `{"type":"session.update","session":{"type":"realtime","instructions":"Be kind.","tools":` + string(fakes.tools.offers(true)) + `}}`
		for range 100 { // the voice sends its sound at these moments
			for range 5 {
				p.send(t, update)
			}
			time.Sleep(100 * time.Millisecond)
		}
		if got := p.heard(); p.count("error") != 0 || !slices.Equal(got, []string{greeting, offer}) {
			t.Errorf("the caller heard %q, with the error %v", got, p.last("error"))
		}
		p.conn.CloseNow()
		time.Sleep(time.Second)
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
		line := connect(t, e, fakes.tools)
		for _, c := range []struct {
			key, path, session string
			status             int
		}{
			{"", "?model=front-desk", "", 401},
			{"Bearer wrong", "?model=front-desk", "", 401},
			{"Bearer right", "?model=nobody", "", 404},
			{"Bearer right", "?model=text", "", 503},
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

func listeningAgent(t *testing.T) (*session.Agent, fakes) {
	t.Helper()
	reader, fakes := dentalParts(t, guesses{nlutest.Embedder(t)})
	warmUp(t, fakes)
	return session.New(reader.graph, reader), fakes
}

// warmUp uses the fakes once outside of synctest, which refuses to share a channel that was made inside.
func warmUp(t *testing.T, fakes fakes) {
	t.Helper()
	s, err := fakes.STT.Listen(t.Context(), providers.Listen{Rate: 8000})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	fakes.Reset()
}

type recordings map[string][]byte

func (r recordings) Clip(id string, rate int) ([]byte, bool) {
	pcm, ok := r[id]
	return pcm, ok && rate == 24000
}

func serveSpeech(t *testing.T, a *session.Agent, fakes fakes, clips speech.Clips, log *strings.Builder) *Engine {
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

// visits are the arguments of each booking that the client got.
func visits(f fakes) []string {
	var out []string
	for _, c := range f.tools.got() {
		if c.Function.Name == "book_visit" {
			out = append(out, c.Function.Arguments)
		}
	}
	return out
}

// pipes is a network inside the process, so that the clock of synctest can jump.
type pipes struct {
	tools *toolbox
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
func connect(t *testing.T, e *Engine, tools *toolbox) *pipes {
	p := &pipes{tools: tools, conns: make(chan net.Conn), done: make(chan struct{})}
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
	tools  *toolbox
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
	ph := &phone{conn: conn, tools: p.tools, closed: make(chan struct{}), bytes: 48}
	go ph.listen(t)
	return ph
}

// call dials, and sends silence all the time: the recognizer has a script.
func (p *pipes) call(t *testing.T, format string) *phone {
	ph := p.dial(t)
	if format != formatPCM {
		ph.bytes = 8
	}
	ph.send(t, `{"type":"session.update","session":{"type":"realtime","tools":`+string(p.tools.offers(true))+`,"audio":{"input":{"format":{"type":"`+format+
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
		if e["type"] == "response.function_call_arguments.done" && !p.tools.byHand {
			go p.runTool(t, e)
		}
	}
}

func (p *phone) runTool(t *testing.T, e event) {
	name, arguments, id := e["name"].(string), e["arguments"].(string), e["call_id"].(string)
	output := p.tools.run(toolCall{ID: id, Function: function{name, arguments}})
	data, _ := json.Marshal(event{"type": "conversation.item.create", "item": event{"type": "function_call_output", "call_id": id, "output": output}})
	p.conn.Write(t.Context(), websocket.MessageText, data)
	p.conn.Write(t.Context(), websocket.MessageText, []byte(`{"type":"response.create"}`))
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
