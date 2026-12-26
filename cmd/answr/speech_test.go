package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/fonoster/answr/compiler"
	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/providers"
)

const (
	deepgramKey   = "not-a-real-deepgram-key"
	elevenLabsKey = "not-a-real-elevenlabs-key"
	flux          = "deepgram/flux-general-en-v1.5"
	scribe        = "elevenlabs/scribe_v3_live"
	flash         = "elevenlabs/eleven_flash_v2_5/abc123"
)

func TestServeSpeechStarts(t *testing.T) {
	open, bundle := dentalBundle(t)
	agent := func(stt, voice string) string {
		speech := fmt.Appendf(nil, `{"stt": %q, "voice": %q}`, stt, voice)
		return unpackWith(t, bundle, map[string][]byte{compiler.SpeechPath: speech})
	}
	for _, name := range []string{"DEEPGRAM_API_KEY", "ELEVENLABS_API_KEY", "ANSWR_TEST_UNSET"} {
		t.Setenv(name, "")
	}
	t.Setenv("ANSWR_TEST_KEY", serverKey)
	both := agent(flux, flash)

	t.Run("mistakes", func(t *testing.T) {
		config := func(bundle, providers string) string {
			return modeOn + "agents: { front-desk: " + bundle + " }\nproviders: { " + providers + " }"
		}
		const ears, mouth = `deepgram: { apiKey: "${ANSWR_TEST_KEY}" }`, `elevenlabs: { apiKey: "${ANSWR_TEST_KEY}" }`
		for _, c := range []struct{ config, want string }{
			{config(both, mouth), `agent "front-desk" asks ` + flux + `, and answr.yaml has no provider "deepgram". Add providers.deepgram with its apiKey`},
			{config(both, ears), `agent "front-desk" asks ` + flash + `, and answr.yaml has no provider "elevenlabs". Add providers.elevenlabs with its apiKey`},
			{config(both, ears+`, elevenlabs: { apiKey: "${ANSWR_TEST_UNSET}" }`),
				`/providers/elevenlabs/apiKey: ${ANSWR_TEST_UNSET}: unset or empty. The agent "front-desk" needs it`},
			{config(agent("groq/whisper", flash), mouth), "Answr can't hear with groq/whisper"},
			{config(agent("deepgram/nova-3", flash), mouth), "Answr can't hear with deepgram/nova-3, only with a Flux model of Deepgram, such as "},
			{config(agent("elevenlabs/scribe_v2", flash), mouth), "or a realtime model of ElevenLabs, such as elevenlabs/scribe_v3_live"},
			{config(agent(scribe, flash), ears), `agent "front-desk" asks ` + scribe + `, and answr.yaml has no provider "elevenlabs"`},
			{config(agent(flux, "openai/alloy"), ears), "Answr can't speak with openai/alloy"},
		} {
			t.Chdir(filepath.Dir(writeConfig(t, c.config)))
			if got := failServe(t, "serve"); got.code != 1 || !strings.Contains(got.err, c.want) || strings.Contains(got.err, serverKey) {
				t.Errorf("got %+v\nwant %s", got, c.want)
			}
		}
	})

	t.Run("without a file", func(t *testing.T) {
		for _, c := range []struct{ stt, voice, deepgram, elevenLabs, want string }{
			{flux, flash, "", "", "off. It wants " + flux + " and " + flash + ": set DEEPGRAM_API_KEY and ELEVENLABS_API_KEY to use them"},
			{flux, flash, deepgramKey, "", "off. It wants " + flux + " and " + flash + ": set ELEVENLABS_API_KEY to use it"},
			{flux, "deepgram/aura-2-thalia-en", "", "", "off. It wants " + flux + " and deepgram/aura-2-thalia-en: set DEEPGRAM_API_KEY to use it"},
			{flux, flash, deepgramKey, elevenLabsKey, "on, GET /v1/realtime"},
			{scribe, "deepgram/aura-2-thalia-en", "", elevenLabsKey, "off. It wants " + scribe + " and deepgram/aura-2-thalia-en: set DEEPGRAM_API_KEY to use it"},
			{scribe, flash, deepgramKey, "", "off. It wants " + scribe + " and " + flash + ": set ELEVENLABS_API_KEY to use it"},
			{scribe, flash, "", elevenLabsKey, "on, GET /v1/realtime"},
		} {
			t.Setenv("DEEPGRAM_API_KEY", c.deepgram)
			t.Setenv("ELEVENLABS_API_KEY", c.elevenLabs)
			path := filepath.Join(t.TempDir(), "front-desk")
			if err := os.Rename(agent(c.stt, c.voice), path); err != nil {
				t.Fatal(err)
			}
			s := startServe(t, onAnyPort(serveCommand(open)), path)
			if got := s.line("Speech to speech"); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
			s.stop()
		}
	})
}

// fakeDeepgram hears what a test puts in says, whatever the audio is.
func fakeDeepgram(t *testing.T, says <-chan string) string {
	server := httptest.NewServer(fakeEars(t, says))
	t.Cleanup(server.Close)
	return server.URL
}

const deepgramHears, elevenLabsHears = "/v2/listen", "/v1/speech-to-text/realtime"

// fakeEars are Deepgram and ElevenLabs.
func fakeEars(t *testing.T, says <-chan string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		eleven := r.URL.Path == elevenLabsHears && q.Get("model_id") == "scribe_v3_live" && r.Header.Get("xi-api-key") == elevenLabsKey
		if !eleven && (r.URL.Path != deepgramHears || q.Get("model") != "flux-general-en-v1.5" || r.Header.Get("Authorization") != "Token "+deepgramKey) {
			t.Errorf("the recognizer got %s", r.URL)
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		var heard atomic.Int64 // bytes, at 24000 samples per second
		go func() {
			defer cancel()
			for {
				kind, data, err := conn.Read(ctx)
				if err != nil {
					return
				}
				if eleven {
					var chunk struct {
						Audio []byte `json:"audio_base_64"`
					}
					if err := json.Unmarshal(data, &chunk); err != nil {
						t.Error(err)
					}
					heard.Add(int64(len(chunk.Audio)))
				} else if kind == websocket.MessageBinary {
					heard.Add(int64(len(data)))
				}
			}
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case text := <-says:
				now := float64(heard.Load()) / 48000
				messages := []string{
					fmt.Sprintf(`{"type":"TurnInfo","event":"Update","audio_window_start":%f,"audio_window_end":%f,"transcript":%q}`, now, now, text),
					fmt.Sprintf(`{"type":"TurnInfo","event":"EndOfTurn","audio_window_start":%f,"audio_window_end":%f,"transcript":%q}`, now, now, text),
				}
				if eleven {
					for later := heard.Load() + 48000; heard.Load() < later && ctx.Err() == nil; { // its words come about a second late
						time.Sleep(5 * time.Millisecond)
					}
					messages = []string{
						fmt.Sprintf(`{"message_type":"partial_transcript","text":%q,"turn_probability":0.95}`, text),
						fmt.Sprintf(`{"message_type":"committed_transcript","text":%q}`, text),
					}
				}
				for _, message := range messages {
					if conn.Write(ctx, websocket.MessageText, []byte(message)) != nil {
						return
					}
				}
			}
		}
	}
}

// TestServeMixes has each recognizer with each voice.
func TestServeMixes(t *testing.T) {
	open, bundle := dentalBundle(t)
	clinic := clinicTools(t)
	t.Setenv("ANSWR_TEST_DEEPGRAM", deepgramKey)
	t.Setenv("ANSWR_TEST_ELEVENLABS", elevenLabsKey)
	const thalia = "deepgram/aura-2-thalia-en"
	const deepgramSpeaks, elevenLabsSpeaks = "/v1/speak", "/v1/text-to-speech/abc123/stream"
	for _, c := range []struct{ stt, voice, hears, speaks string }{
		{flux, thalia, deepgramHears, deepgramSpeaks},
		{flux, flash, deepgramHears, elevenLabsSpeaks},
		{scribe, thalia, elevenLabsHears, deepgramSpeaks},
		{scribe, flash, elevenLabsHears, elevenLabsSpeaks},
	} {
		t.Run(c.stt+" and "+c.voice, func(t *testing.T) {
			says := make(chan string)
			ears, voices := fakeEars(t, says), startVoices(t)
			at, err := url.Parse(voices.url)
			if err != nil {
				t.Fatal(err)
			}
			mouth := httputil.NewSingleHostReverseProxy(at)
			var mu sync.Mutex
			asked := map[string]bool{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				asked[r.URL.Path] = true
				mu.Unlock()
				if r.URL.Path == deepgramHears || r.URL.Path == elevenLabsHears {
					ears(w, r)
				} else {
					mouth.ServeHTTP(w, r)
				}
			}))
			t.Cleanup(server.Close)
			speech := fmt.Appendf(nil, `{"stt": %q, "voice": %q}`, c.stt, c.voice)
			agent := unpackWith(t, bundle, map[string][]byte{compiler.SpeechPath: speech})
			command := serveCommand(open)
			command.addresses = map[string]string{"deepgram": server.URL, "elevenlabs": server.URL}
			s := startServe(t, command, "--config", writeConfig(t, anyPort+modeOn+"agents: { front-desk: "+agent+` }
providers:
  deepgram: { apiKey: "${ANSWR_TEST_DEEPGRAM}" }
  elevenlabs: { apiKey: "${ANSWR_TEST_ELEVENLABS}" }
`))
			said := talk(t, s, says, []string{checkup, "yes please", "Ana Perez", "yes"}, clinic)
			if len(said) != 5 || !strings.Contains(said[3], "Shall I book it?") || !strings.Contains(said[4], "You're all set") {
				t.Errorf("the agent said %q: %s", said, s.log)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(asked) != 2 || !asked[c.hears] || !asked[c.speaks] {
				t.Errorf("it asked %v", asked)
			}
		})
	}
}

// fakeVoices are Deepgram and ElevenLabs. They say everything in 40 ms.
type fakeVoices struct {
	url    string
	broken atomic.Bool // it refuses the key, and repeats it

	mu    sync.Mutex
	texts []string
}

func startVoices(t *testing.T) *fakeVoices {
	f := &fakeVoices{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text  string `json:"text"`
			Model string `json:"model_id"`
		}
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			t.Error(err)
		}
		kind := "audio/pcm"
		switch {
		case r.URL.Path == "/v1/speak" && r.URL.Query().Get("model") == "aura-2-thalia-en" && r.Header.Get("Authorization") == "Token "+deepgramKey:
			kind = "audio/l16;rate=24000"
		case r.URL.Path == "/v1/text-to-speech/abc123/stream" && r.Header.Get("xi-api-key") == elevenLabsKey && body.Model == "eleven_flash_v2_5":
		default:
			t.Errorf("the voice got %s", r.URL)
		}
		f.mu.Lock()
		f.texts = append(f.texts, body.Text)
		f.mu.Unlock()
		if f.broken.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintf(w, `{"detail": {"message": "the key %s can't say %q"}}`, elevenLabsKey, body.Text)
			return
		}
		w.Header().Set("Content-Type", kind)
		w.Write(make([]byte, 40*48))
	}))
	t.Cleanup(server.Close)
	f.url = server.URL
	return f
}

// asked gives the texts since the last time.
func (f *fakeVoices) asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	texts := f.texts
	f.texts = nil
	return texts
}

// TestCMP016_CompiledCall goes from the agent file to a booking over audio: compile with a limit that is too low and then with
// enough, serve, and call. Only the one sentence with the caller's name asks the voice.
func TestCMP016_CompiledCall(t *testing.T) {
	clinic := clinicTools(t)
	agent := compileAgent(t, bytes.Replace(withoutEvals(t), []byte("voice: deepgram/aura-2-thalia-en"), []byte("voice: "+flash), 1))
	const sol, texts = "openai/gpt-6.2-sol", 808

	got := agent.paid(sol, "1")
	first := agent.voices.asked()
	if got.code != 1 || got.out != "" || !strings.Contains(got.err, "stopped at the spending limit") || len(first) == 0 || len(first) >= texts {
		t.Fatalf("a limit that is too low: got %+v after %d recordings", got, len(first))
	}
	if _, err := os.Stat(agent.out); err == nil {
		t.Error("it wrote a bundle")
	}
	if files, _ := filepath.Glob(filepath.Join(agent.clips, "*.wav")); len(files) != len(first) {
		t.Errorf("it kept %d of %d recordings", len(files), len(first))
	}
	got = agent.paid(sol, "5")
	if rest := agent.voices.asked(); got.code != 0 || len(first)+len(rest) != texts || !strings.Contains(got.out, "Recorded      808 of 808 texts\n                5 lines always spoken live\n") {
		t.Fatalf("the rest: got %+v after %d and %d recordings", got, len(first), len(rest))
	}
	bundle := readFile(t, agent.out)
	if again := agent.run("--llm", sol); again.code != 0 || len(agent.voices.asked()) != 0 || !bytes.Equal(bundle, readFile(t, agent.out)) {
		t.Errorf("without --paid: got %+v", again)
	}

	// An unpacked bundle keeps its recordings when it is trained again.
	unpacked, retrained := t.TempDir(), filepath.Join(t.TempDir(), "again.answr")
	archive, err := zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(unpacked, archive); err != nil {
		t.Fatal(err)
	}
	if got := run(t, agent.open, "retrain", unpacked, "-o", retrained); got.code != 0 || !bytes.Equal(bundle, readFile(t, retrained)) {
		t.Errorf("retrain: got %+v", got)
	}

	says := make(chan string)
	command := serveCommand(agent.open)
	command.addresses = map[string]string{"deepgram": fakeDeepgram(t, says), "elevenlabs": agent.voices.url}
	records := receiveRecords(t)
	s := startServe(t, command, "--config", writeConfig(t, anyPort+modeOn+records.config()+"agents: { front-desk: "+agent.out+` }
providers:
  deepgram: { apiKey: "${ANSWR_TEST_DEEPGRAM}" }
  elevenlabs: { apiKey: "${ANSWR_TEST_ELEVENLABS}" }
  groq: { apiKey: "${ANSWR_TEST_KEY}" }
`))

	caller := []string{checkup, "yes please", "Ana Perez", "yes", "no that's all, thanks"}
	said := talk(t, s, says, caller, clinic)
	want := []string{"", tenThirty, "first and last name?", "Shall I book it?", "You're all set for Friday at ten thirty.", "Thanks for calling."}
	if len(said) != len(want) {
		t.Fatalf("the agent said %q\n%s", said, s.log)
	}
	for i := range want {
		if !strings.Contains(said[i], want[i]) {
			t.Errorf("reply %d is %q, want %q", i, said[i], want[i])
		}
	}
	if live := agent.voices.asked(); !slices.Equal(live, []string{strings.TrimSpace(said[3])}) {
		t.Errorf("the voice was asked for %q", live)
	}
	if booked := clinic.got("book_visit"); len(booked) != 1 || !strings.Contains(booked[0], `"10:30"`) || !strings.Contains(booked[0], "Ana Perez") {
		t.Errorf("booked %q", booked)
	}

	// Without the voice, the recordings still play.
	agent.voices.broken.Store(true)
	if got := talk(t, s, says, caller[:2], clinic); !slices.Equal(got, said[:3]) {
		t.Errorf("without the voice the agent said %q", got)
	}
	talk(t, s, says, caller[:3], clinic)

	// A call that is open when the server stops ends with it.
	conn := dialSpeech(t, s)
	for {
		_, data, err := conn.Read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), `"response.done"`) {
			break
		}
	}
	if code := s.stop(); code != 0 {
		t.Errorf("exit code %d", code)
	}
	if _, _, err := conn.Read(t.Context()); err == nil {
		t.Error("the call went on")
	}
	kept := records.byStatus(t)
	if len(kept["ended"]) != 1 || len(kept["open"]) != 3 || len(kept) != 2 {
		t.Fatalf("got the records %v", kept)
	}
	if dialog := kept["ended"][0]; len(dialog) != len(caller)+len(want) || dialog[1] != caller[0] || !strings.Contains(dialog[len(dialog)-1], "Thanks for calling.") {
		t.Errorf("the record of the call has %q", dialog)
	}
	for _, dialog := range kept["open"] { // issue 124
		if said := strings.Join(dialog, " "); strings.Contains(said, "Shall I book it?") {
			t.Errorf("the record has what no voice said: %q", said)
		}
	}
	log := s.log.String()
	// The server can still be busy with the calls before, whose clients just left. It counts those too.
	if strings.Contains(log, "stopped with 0") || !strings.Contains(log, "stopped with ") || !strings.Contains(log, "elevenlabs: auth") {
		t.Errorf("got the log %s", log)
	}
	for _, secret := range append(slices.Clone(caller[:3]), deepgramKey, elevenLabsKey, serverKey, "Bright Smile") {
		if strings.Contains(log, secret) {
			t.Errorf("the log has %q: %s", secret, log)
		}
	}
}

// Without a price or a key for the voice, nothing is asked. With only half of the speech, there is none.
func TestCMP015_NoRecordings(t *testing.T) {
	source := string(withoutEvals(t))
	const sol, voice = "openai/gpt-6.2-sol", "voice: deepgram/aura-2-thalia-en"
	for _, c := range []struct{ old, new, unset, want string }{
		{voice, "voice: deepgram/another", "", "there is no price for deepgram/another"},
		{voice, voice, "ANSWR_TEST_DEEPGRAM", "/providers/deepgram/apiKey"},
	} {
		agent := compileAgent(t, []byte(strings.Replace(source, c.old, c.new, 1)))
		if c.unset != "" {
			t.Setenv(c.unset, "")
		}
		if got := agent.paid(sol, "5"); got.code != 1 || !strings.Contains(got.err, c.want) || len(agent.llm.LLM.Requests())+len(agent.voices.asked()) != 0 {
			t.Errorf("%s: got %+v", c.want, got)
		}
	}
	agent := compileAgent(t, []byte(strings.Replace(source, "  "+voice+"\n", "", 1)))
	got := agent.paid(sol, "5")
	if _, b := readBundle(t, agent.out); got.code != 0 || !strings.Contains(got.err, "agent.yaml has only one of call.stt and call.voice, so the agent is text only") ||
		b.Speech != nil || b.Clips != nil || len(agent.voices.asked()) != 0 {
		t.Errorf("only call.stt: got %+v", got)
	}
}

func dialSpeech(t *testing.T, s *server) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.Dial(t.Context(), s.url+"/v1/realtime?model=front-desk", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	conn.SetReadLimit(1 << 20)
	var tools []any
	for _, name := range dentalTools {
		tools = append(tools, map[string]any{"type": "function", "name": name})
	}
	update, err := json.Marshal(map[string]any{"type": "session.update", "session": map[string]any{"type": "realtime", "tools": tools}})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range [][]byte{update, []byte(`{"type":"response.create"}`)} {
		if err := conn.Write(t.Context(), websocket.MessageText, event); err != nil {
			t.Fatal(err)
		}
	}
	return conn
}

// talk holds a call: the caller says the next thing once each reply has played, and hangs up after the reply to the last one. It
// gives the replies. The client runs the tools.
func talk(t *testing.T, s *server, says chan<- string, caller []string, tools *toolbox) []string {
	t.Helper()
	conn := dialSpeech(t, s)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	send := func(event map[string]any) {
		data, _ := json.Marshal(event)
		conn.Write(ctx, websocket.MessageText, data)
	}
	go func() { // silence, as a phone sends it
		event := []byte(`{"type":"input_audio_buffer.append","audio":"` + base64.StdEncoding.EncodeToString(make([]byte, 20*48)) + `"}`)
		for tick := time.Tick(20 * time.Millisecond); conn.Write(ctx, websocket.MessageText, event) == nil; {
			<-tick
		}
	}()
	var replies []string
	reply, toolRan := "", false
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				t.Errorf("the call never ended, after %q", replies)
			}
			return replies
		}
		var e struct {
			Type      string `json:"type"`
			Delta     string `json:"delta"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		}
		if err := json.Unmarshal(data, &e); err != nil {
			t.Fatal(err)
		}
		switch e.Type {
		case "response.output_audio_transcript.delta":
			reply += e.Delta
		case "response.function_call_arguments.done":
			toolRan = true
			send(map[string]any{"type": "conversation.item.create", "item": map[string]any{
				"type": "function_call_output", "call_id": e.CallID, "output": tools.run(e.Name, e.Arguments)}})
			send(map[string]any{"type": "response.create"})
		case "response.done":
			if toolRan { // that response was only the tool call
				toolRan = false
				continue
			}
			replies, reply = append(replies, reply), ""
			time.Sleep(200 * time.Millisecond) // it plays, and a caller who hangs up sooner hears only a part
			if len(caller) == 0 {
				conn.Close(websocket.StatusNormalClosure, "")
				return replies
			}
			select {
			case says <- caller[0]:
			case <-ctx.Done():
			}
			caller = caller[1:]
		}
	}
}

// onAnyPort is for a server without a file, which asks for port 26797.
func onAnyPort(c command) command {
	c.listen = func(network, _ string) (net.Listener, error) { return net.Listen(network, "127.0.0.1:0") }
	return c
}

// The ready-made agent has everything recorded, in a voice that Answr can't ask for more. It needs only a key to hear.
func TestServeOnlyRecordings(t *testing.T) {
	open, bundle := dentalBundle(t)
	const voice = "kokoro/af_heart"
	source := &compiler.Source{Files: map[string][]byte{compiler.GraphPath: readFile(t, filepath.Join(repo, "examples/dental/graph.json"))}}
	if err := (&compiler.Voice{Name: voice, TTS: blip{}, Dir: t.TempDir()}).Record(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	delete(source.Files, compiler.GraphPath)
	source.Files["live.json"] = readFile(t, filepath.Join(repo, "examples/dental/live.json"))
	source.Files[compiler.SpeechPath] = []byte(`{"stt": "deepgram/flux-general-en-v1.5", "voice": "` + voice + `"}`)
	dir := t.TempDir()
	path := filepath.Join(dir, "front-desk")
	if err := os.Rename(unpackWith(t, bundle, source.Files, jsonpatch.Patch{Op: "replace", Path: "/policy/variety", Value: 0.7}), path); err != nil {
		t.Fatal(err)
	}

	says := make(chan string)
	command := onAnyPort(serveCommand(open))
	command.addresses = map[string]string{"deepgram": fakeDeepgram(t, says)}
	for provider, name := range keyNames {
		if provider != compilesOnly {
			t.Setenv(name, "")
		}
	}
	t.Chdir(dir)
	s := startServe(t, command, path)
	if got, want := s.line("Speech to speech"), "off. It wants "+flux+" and "+voice+": set DEEPGRAM_API_KEY to use it"; got != want {
		t.Errorf("without a key: got %q, want %q", got, want)
	}
	t.Setenv("DEEPGRAM_API_KEY", deepgramKey)
	s = startServe(t, command, path)
	if got := []string{s.line("Speech to speech"), s.line("STT"), s.line("TTS")}; !slices.Equal(got, []string{"on, GET /v1/realtime", flux + ", key not checked", "recordings only"}) {
		t.Errorf("with a key: got %q", got)
	}
	said := talk(t, s, says, []string{checkup, "yes please", "Ana Perez", "yes"}, clinicTools(t))
	if len(said) != 5 || !strings.Contains(said[3], "Shall I book it?") || !strings.Contains(said[4], "You're all set") {
		t.Errorf("the agent said %q: %s", said, s.log)
	}
	if strings.Contains(s.log.String(), "WARN") {
		t.Errorf("got the log %s", s.log)
	}
}

// blip says everything in 40 ms.
type blip struct{}

func (blip) Speak(context.Context, providers.Speech) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(make([]byte, 40*48))), nil
}
