package elevenlabs

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/secret"
)

var hello = providers.Speech{Text: "Hola.", Voice: "voice1", Language: "es-MX", Rate: 16000}

func speak(t *testing.T, model string, s providers.Speech, h http.HandlerFunc) ([]byte, error) {
	t.Helper()
	t.Setenv("ANSWR_TEST_KEY", "not-a-real-key")
	key, err := secret.Resolve("${ANSWR_TEST_KEY}")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	tts, err := NewTTS(Config{Model: model, BaseURL: server.URL, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	pcm, err := tts.Speak(t.Context(), s)
	if err != nil {
		return nil, err
	}
	defer pcm.Close()
	return io.ReadAll(pcm)
}

func TestSpeak(t *testing.T) {
	for model, sent := range map[string]string{
		"eleven_flash_v2_5":      `{"text":"Hola.","model_id":"eleven_flash_v2_5","language_code":"es"}`,
		"eleven_multilingual_v2": `{"text":"Hola.","model_id":"eleven_multilingual_v2"}`,
	} {
		pcm, err := speak(t, model, hello, func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if got, want := r.Method+" "+r.URL.String(), "POST /v1/text-to-speech/voice1/stream?output_format=pcm_16000"; got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
			if got := r.Header.Get("xi-api-key"); got != "not-a-real-key" {
				t.Errorf("xi-api-key: %q", got)
			}
			if string(body) != sent {
				t.Errorf("body: %s", body)
			}
			w.Header().Set("Content-Type", "audio/pcm")
			w.Write([]byte{1, 2, 3, 4})
		})
		if err != nil || string(pcm) != "\x01\x02\x03\x04" {
			t.Errorf("got %v, %v", pcm, err)
		}
	}
}

func TestSpeakFails(t *testing.T) {
	for _, c := range []struct {
		name, body string
		status     int
		want       providers.Error
	}{
		{"object", `{"detail":{"type":"not_found","code":"voice_not_found","message":"No such voice.","status":"voice_not_found","request_id":"r1"}}`, 404,
			providers.Error{Kind: providers.KindBadRequest, RequestID: "r1", Message: "No such voice."}},
		{"list", `{"detail":[{"loc":["body","text"],"msg":"Field required","type":"missing"}]}`, 422,
			providers.Error{Kind: providers.KindBadRequest, Message: "Field required"}},
		{"not JSON", "<html>", 503, providers.Error{Kind: providers.KindUnavailable}},
		{"JSON as audio", `{}`, 200, providers.Error{Kind: providers.KindBadAnswer, Message: "the answer isn't audio"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := speak(t, "eleven_flash_v2_5", hello, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.status)
				io.WriteString(w, c.body)
			})
			c.want.Provider, c.want.Status = "elevenlabs", c.status
			if got, ok := errors.AsType[*providers.Error](err); !ok || *got != c.want {
				t.Errorf("got %v, want %v", err, &c.want)
			}
		})
	}
}

func TestSpeakSendsNothingWrong(t *testing.T) {
	for _, s := range []providers.Speech{
		{Voice: "v", Rate: 8000}, {Text: "hi", Voice: "v", Rate: 11025}, {Text: "hi", Voice: "../../v1/voices", Rate: 8000},
		{Text: "hi", Voice: "..", Rate: 8000},
	} {
		_, err := speak(t, "eleven_flash_v2_5", s, func(http.ResponseWriter, *http.Request) { t.Errorf("%+v was sent", s) })
		if got, ok := errors.AsType[*providers.Error](err); !ok || got.Kind != providers.KindBadRequest {
			t.Errorf("%+v: got %v", s, err)
		}
	}
	if _, err := NewTTS(Config{}); err == nil {
		t.Error("a client without a model")
	}
}
