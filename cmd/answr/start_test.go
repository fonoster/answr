package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/fonoster/answr/compiler"
)

// TestServeStart checks what the start says of each agent, and what to do about what is off.
func TestServeStart(t *testing.T) {
	open, bundle := dentalBundle(t)
	const gpt = "groq/openai/gpt-oss-20b"
	agent := func(llm, voice string) string {
		return unpackWith(t, bundle, map[string][]byte{
			compiler.LivePath:   fmt.Appendf(nil, `{"llm": %q, "systemPrompt": "You are a clinic."}`, llm),
			compiler.SpeechPath: fmt.Appendf(nil, `{"stt": %q, "voice": %q}`, flux, voice),
		})
	}
	both, plain, own := agent(gpt, flash), unpack(t, bundle), unpackLive(t, bundle, ownModel)
	for name, value := range map[string]string{"ANSWR_TEST_KEY": serverKey, "ANSWR_TEST_LLM": llmKey, "ANSWR_TEST_DEEPGRAM": deepgramKey, "ANSWR_TEST_ELEVENLABS": elevenLabsKey} {
		t.Setenv(name, value)
	}
	const keys = `
providers:
  groq: { apiKey: "${ANSWR_TEST_LLM}" }
  deepgram: { apiKey: "${ANSWR_TEST_DEEPGRAM}" }
  elevenlabs: { apiKey: "${ANSWR_TEST_ELEVENLABS}" }
`
	const allOn = `
  Chat              on, POST /v1/chat/completions
  Live LLM          groq/openai/gpt-oss-20b, key not checked
  Speech to speech  on, GET /v1/realtime
    STT             deepgram/flux-general-en-v1.5, key not checked
    TTS             elevenlabs/eleven_flash_v2_5/abc123, key not checked`
	const nothingAsked = `
  Chat              on, POST /v1/chat/completions
  Live LLM          off, backup lines only. The agent file has no call.llm
  Speech to speech  off. The agent file has no call.stt and call.voice`

	for _, c := range []struct {
		name, bundle, config string            // a bundle without a file, or a file
		env                  map[string]string // without a file
		access, want         string
	}{
		{name: "no keys", bundle: both, access: "for this machine only", want: `
front-desk
  Chat              on, POST /v1/chat/completions
  Live LLM          off, backup lines only. It wants groq/openai/gpt-oss-20b: set GROQ_API_KEY to use it
  Speech to speech  off. It wants deepgram/flux-general-en-v1.5 and elevenlabs/eleven_flash_v2_5/abc123: set DEEPGRAM_API_KEY and ELEVENLABS_API_KEY to use them`},
		{name: "all keys", bundle: both, access: "for this machine only", want: "\nfront-desk" + allOn,
			env: map[string]string{"GROQ_API_KEY": llmKey, "DEEPGRAM_API_KEY": deepgramKey, "ELEVENLABS_API_KEY": elevenLabsKey}},
		{name: "a provider of one's own, and no file", bundle: own, access: "for this machine only", want: `
front-desk
  Chat              on, POST /v1/chat/completions
  Live LLM          off, backup lines only. It wants our-llama/llama-3.3: write answr.yaml with providers.our-llama to use it
  Speech to speech  off. The agent file has no call.stt and call.voice`},
		{name: "a provider of one's own, without a key", access: "for this machine only",
			config: "agents: { front-desk: " + own + " }\nproviders: { our-llama: { type: openai, baseUrl: \"http://127.0.0.1:1/v1\" } }", want: `
front-desk
  Chat              on, POST /v1/chat/completions
  Live LLM          our-llama/llama-3.3, no key
  Speech to speech  off. The agent file has no call.stt and call.voice`},
		{name: "two agents and a key", access: "clients need the key",
			config: "apiKey: \"${ANSWR_TEST_KEY}\"\nagents: { front-desk: " + both + ", billing: " + plain + " }" + keys,
			want:   "\nfront-desk" + allOn + "\n\nbilling" + nothingAsked},
		{name: "Chat off", access: "for this machine only", config: chatOff + "agents: { front-desk: " + both + " }" + keys,
			want: "\nfront-desk" + strings.Replace(allOn, "on, POST /v1/chat/completions", "off: llm.enabled is false in answr.yaml", 1)},
	} {
		t.Run(c.name, func(t *testing.T) {
			for provider, name := range keyNames {
				if provider != compilesOnly {
					t.Setenv(name, c.env[name])
				}
			}
			dir := t.TempDir()
			t.Chdir(dir)
			var args []string
			if c.config != "" {
				write(t, serverFile, []byte(anyPort+c.config))
			} else {
				if err := os.CopyFS("front-desk", os.DirFS(c.bundle)); err != nil {
					t.Fatal(err)
				}
				args = []string{filepath.Join(dir, "front-desk")}
			}
			s := startServe(t, onAnyPort(serveCommand(open)), args...)
			if got, want := strings.Join(s.lines, "\n"), "Answr is running on "+s.url+", "+c.access+"\n"+c.want; got != want {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// What the start says is off isn't there, and says so.
func TestServeWithoutChat(t *testing.T) {
	open, bundle := dentalBundle(t)
	t.Setenv("ANSWR_TEST_DEEPGRAM", deepgramKey)
	speaks := unpackWith(t, bundle, map[string][]byte{
		compiler.SpeechPath: []byte(`{"stt": "` + flux + `", "voice": "deepgram/aura-2-thalia-en"}`),
	})
	s := startServe(t, serveCommand(open), "--config", writeConfig(t, anyPort+chatOff+
		"agents: { front-desk: "+speaks+", billing: "+unpack(t, bundle)+" }\nproviders: { deepgram: { apiKey: \"${ANSWR_TEST_DEEPGRAM}\" } }\n"))
	if got := s.send(t, request{messages: hello}); got.status != http.StatusServiceUnavailable || got.Error.Code != "unavailable" {
		t.Errorf("Chat: got %+v", got)
	}
	for agent, want := range map[string]int{"front-desk": http.StatusSwitchingProtocols, "billing": http.StatusServiceUnavailable} {
		conn, resp, err := websocket.Dial(t.Context(), s.url+"/v1/realtime?model="+agent, nil)
		if resp == nil || resp.StatusCode != want {
			t.Errorf("speech to speech with %s: got %v and %v, want %d", agent, resp, err, want)
		}
		if err == nil {
			conn.CloseNow()
		}
	}
}
