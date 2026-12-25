package main

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/fonoster/answr/compiler"
)

const (
	deepgramKey   = "not-a-real-deepgram-key"
	elevenLabsKey = "not-a-real-elevenlabs-key"
	flux          = "deepgram/flux-general-en-v1.5"
	flash         = "elevenlabs/eleven_flash_v2_5/abc123"
)

func TestServeSpeechStarts(t *testing.T) {
	open, bundle := dentalBundle(t)
	clinic := clinicTools(t)
	agent := func(stt, voice string) string {
		speech := fmt.Appendf(nil, `{"stt": %q, "voice": %q}`, stt, voice)
		return unpackWith(t, bundle, map[string][]byte{compiler.SpeechPath: speech}, on(clinic, nil)...)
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
			{config(agent(flux, "openai/alloy"), ears), "Answr can't speak with openai/alloy"},
		} {
			t.Chdir(filepath.Dir(writeConfig(t, c.config)))
			if got := failServe(t, "serve"); got.code != 1 || !strings.Contains(got.err, c.want) || strings.Contains(got.err, serverKey) {
				t.Errorf("got %+v\nwant %s", got, c.want)
			}
		}
	})

	t.Run("without a file", func(t *testing.T) {
		for _, c := range []struct{ voice, deepgram, elevenLabs, want string }{
			{flash, "", "", "text only. front-desk wants " + flux + " and " + flash + ": set DEEPGRAM_API_KEY and ELEVENLABS_API_KEY to use them"},
			{flash, deepgramKey, "", "text only. front-desk wants " + flux + " and " + flash + ": set ELEVENLABS_API_KEY to use it"},
			{"deepgram/aura-2-thalia-en", "", "", "text only. front-desk wants " + flux + " and deepgram/aura-2-thalia-en: set DEEPGRAM_API_KEY to use it"},
			{flash, deepgramKey, elevenLabsKey, "on, GET /v1/realtime. front-desk hears with " + flux + " and speaks with " + flash},
		} {
			t.Setenv("DEEPGRAM_API_KEY", c.deepgram)
			t.Setenv("ELEVENLABS_API_KEY", c.elevenLabs)
			path := filepath.Join(t.TempDir(), "front-desk")
			if err := os.Rename(agent(flux, c.voice), path); err != nil {
				t.Fatal(err)
			}
			s := startServe(t, onAnyPort(serveCommand(open)), path)
			if got := s.lines[4]; got != "speech: "+c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
			s.stop()
		}
	})
}

// fakeDeepgram hears what a test puts in says, whatever the audio is.
func fakeDeepgram(t *testing.T, says <-chan string) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/listen" || r.URL.Query().Get("model") != "flux-general-en-v1.5" || r.Header.Get("Authorization") != "Token "+deepgramKey {
			t.Errorf("Deepgram got %s", r.URL)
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
				if kind == websocket.MessageBinary {
					heard.Add(int64(len(data)))
				}
			}
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case text := <-says:
				for _, kind := range []string{"Update", "EndOfTurn"} {
					now := float64(heard.Load()) / 48000
					message := fmt.Sprintf(`{"type":"TurnInfo","event":%q,"audio_window_start":%f,"audio_window_end":%f,"transcript":%q}`, kind, now, now, text)
					if conn.Write(ctx, websocket.MessageText, []byte(message)) != nil {
						return
					}
				}
			}
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// fakeElevenLabs says everything in 40 ms. When broken is set it refuses the key, and repeats it.
func fakeElevenLabs(t *testing.T, broken *atomic.Bool) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/text-to-speech/abc123/stream" || r.Header.Get("xi-api-key") != elevenLabsKey || !strings.Contains(string(body), `"eleven_flash_v2_5"`) {
			t.Errorf("ElevenLabs got %s with %s", r.URL, body)
		}
		if broken.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintf(w, `{"detail": {"message": "the key %s can't say %q"}}`, elevenLabsKey, body)
			return
		}
		w.Header().Set("Content-Type", "audio/pcm")
		w.Write(make([]byte, 40*48))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// TestCompiledCall goes from the agent file to a booking over audio: compile, serve, and a call with a voice of ElevenLabs.
func TestCompiledCall(t *testing.T) {
	clinic := clinicTools(t)
	source := strings.NewReplacer("http://127.0.0.1:8099/book_visit", clinic.Tools.HTTP("book_visit").URL,
		"http://127.0.0.1:8099/check_availability", clinic.Tools.HTTP("check_availability").URL,
		"voice: deepgram/aura-2-thalia-en", "voice: "+flash).Replace(string(readFile(t, dentalAgent)))
	agent := compileAgent(t, []byte(source))
	if got := agent.paid("openai/gpt-6.2-sol", "1"); got.code != 0 {
		t.Fatalf("got %+v", got)
	}

	t.Setenv("ANSWR_TEST_DEEPGRAM", deepgramKey)
	t.Setenv("ANSWR_TEST_ELEVENLABS", elevenLabsKey)
	t.Setenv("ANSWR_TEST_KEY", serverKey)
	says := make(chan string)
	var broken atomic.Bool
	command := serveCommand(agent.open)
	command.addresses = map[string]string{"deepgram": fakeDeepgram(t, says), "elevenlabs": fakeElevenLabs(t, &broken)}
	records := receiveRecords(t)
	s := startServe(t, command, "--config", writeConfig(t, anyPort+modeOn+records.config()+"agents: { front-desk: "+agent.out+` }
providers:
  deepgram: { apiKey: "${ANSWR_TEST_DEEPGRAM}" }
  elevenlabs: { apiKey: "${ANSWR_TEST_ELEVENLABS}" }
  groq: { apiKey: "${ANSWR_TEST_KEY}" }
`))

	caller := []string{checkup, "yes please", "Ana Perez", "yes", "no that's all, thanks"}
	said := talk(t, s, says, caller)
	want := []string{"", tenThirty, "first and last name?", "Shall I book it?", "You're all set for Friday at ten thirty.", "Thanks for calling."}
	if len(said) != len(want) {
		t.Fatalf("the agent said %q\n%s", said, s.log)
	}
	for i := range want {
		if !strings.Contains(said[i], want[i]) {
			t.Errorf("reply %d is %q, want %q", i, said[i], want[i])
		}
	}
	booked := 0
	for _, r := range clinic.Tools.Requests() {
		if r.Path == "/tools/book_visit" {
			booked++
			if body := string(r.Body); !strings.Contains(body, `"10:30"`) || !strings.Contains(body, "Ana Perez") {
				t.Errorf("booked %s", body)
			}
		}
	}
	if booked != 1 {
		t.Errorf("booked %d times", booked)
	}

	broken.Store(true)
	talk(t, s, says, nil)

	// A call that is open when the server stops ends with it.
	broken.Store(false)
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
	got := records.byStatus(t)
	if len(got["ended"]) != 1 || len(got["open"]) != 2 || len(got) != 2 {
		t.Fatalf("got the records %v", got)
	}
	if dialog := got["ended"][0]; len(dialog) != len(caller)+len(want) || dialog[1] != caller[0] || !strings.Contains(dialog[len(dialog)-1], "Thanks for calling.") {
		t.Errorf("the record of the call has %q", dialog)
	}
	log := s.log.String()
	if !strings.Contains(log, "stopped with 1 open call") || !strings.Contains(log, "elevenlabs") {
		t.Errorf("got the log %s", log)
	}
	for _, secret := range append(slices.Clone(caller[:3]), deepgramKey, elevenLabsKey, serverKey, "Bright Smile") {
		if strings.Contains(log, secret) {
			t.Errorf("the log has %q: %s", secret, log)
		}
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
	if err := conn.Write(t.Context(), websocket.MessageText, []byte(`{"type":"session.update","session":{"type":"realtime"}}`)); err != nil {
		t.Fatal(err)
	}
	return conn
}

// talk holds a call: the caller says the next thing once each reply has played. It gives the replies.
func talk(t *testing.T, s *server, says chan<- string, caller []string) []string {
	t.Helper()
	conn := dialSpeech(t, s)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	go func() { // silence, as a phone sends it
		event := []byte(`{"type":"input_audio_buffer.append","audio":"` + base64.StdEncoding.EncodeToString(make([]byte, 20*48)) + `"}`)
		for tick := time.Tick(20 * time.Millisecond); conn.Write(ctx, websocket.MessageText, event) == nil; {
			<-tick
		}
	}()
	var replies []string
	reply := ""
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				t.Errorf("the call never ended, after %q", replies)
			}
			return replies
		}
		var e struct {
			Type  string `json:"type"`
			Delta string `json:"delta"`
		}
		if err := json.Unmarshal(data, &e); err != nil {
			t.Fatal(err)
		}
		switch e.Type {
		case "response.output_audio_transcript.delta":
			reply += e.Delta
		case "response.done":
			replies, reply = append(replies, reply), ""
			if len(caller) == 0 {
				if len(replies) == 1 { // a call that only listens
					conn.Close(websocket.StatusNormalClosure, "")
					return replies
				}
				continue
			}
			time.Sleep(200 * time.Millisecond) // it plays
			says <- caller[0]
			caller = caller[1:]
		}
	}
}

// onAnyPort is for a server without a file, which asks for port 8080.
func onAnyPort(c command) command {
	c.listen = func(network, _ string) (net.Listener, error) { return net.Listen(network, "127.0.0.1:0") }
	return c
}
