package deepgram

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/secret"
)

var hello = providers.Speech{Text: "Hello, welcome.", Voice: "aura-2-thalia-en", Language: "en-US", Rate: 24000}

func speak(t *testing.T, s providers.Speech, h http.HandlerFunc) ([]byte, error) {
	t.Helper()
	t.Setenv("ANSWR_TEST_KEY", "not-a-real-key")
	key, err := secret.Resolve("${ANSWR_TEST_KEY}")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	tts, err := NewTTS(Config{BaseURL: server.URL, Key: key})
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
	pcm, err := speak(t, hello, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if got, want := r.Method+" "+r.URL.String(), "POST /v1/speak?container=none&encoding=linear16&model=aura-2-thalia-en&sample_rate=24000"; got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
		if got := r.Header.Get("Authorization"); got != "Token not-a-real-key" {
			t.Errorf("Authorization: %q", got)
		}
		if string(body) != `{"text":"Hello, welcome."}` {
			t.Errorf("body: %s", body)
		}
		w.Header().Set("Content-Type", "audio/l16;rate=24000")
		w.Write([]byte{1, 2, 3, 4})
	})
	if err != nil || string(pcm) != "\x01\x02\x03\x04" {
		t.Errorf("got %v, %v", pcm, err)
	}
}

func TestSpeakFails(t *testing.T) {
	for _, c := range []struct {
		name, contentType, body string
		status                  int
		want                    providers.Error
	}{
		{"legacy", "application/json", `{"err_code":"Bad Request","err_msg":"Input text contains no characters.","request_id":"r1"}`, 400,
			providers.Error{Kind: providers.KindBadRequest, RequestID: "r1", Message: "Input text contains no characters."}},
		{"modern", "application/json", `{"category":"INVALID_JSON","message":"Invalid JSON submitted.","details":"missing field","request_id":"r1"}`, 400,
			providers.Error{Kind: providers.KindBadRequest, RequestID: "r1", Message: "Invalid JSON submitted. missing field"}},
		{"not JSON", "text/plain", "UUID parsing failed", 404, providers.Error{Kind: providers.KindBadRequest}},
		{"another format", "audio/mpeg", "ID3", 200, providers.Error{Kind: providers.KindBadAnswer, Message: "the answer isn't audio in the format we asked for"}},
		{"another rate", "audio/l16;rate=8000", "abcd", 200, providers.Error{Kind: providers.KindBadAnswer, Message: "the answer isn't audio in the format we asked for"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := speak(t, hello, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", c.contentType)
				w.WriteHeader(c.status)
				io.WriteString(w, c.body)
			})
			c.want.Provider, c.want.Status = "deepgram", c.status
			if got, ok := errors.AsType[*providers.Error](err); !ok || *got != c.want {
				t.Errorf("got %v, want %v", err, &c.want)
			}
		})
	}
}

func TestSpeakSendsNothingWrong(t *testing.T) {
	for _, s := range []providers.Speech{
		{Text: " ", Voice: "v", Rate: 8000}, {Text: "hi", Rate: 8000}, {Text: "hi", Voice: "v"},
		{Text: "hi", Voice: "v", Rate: 22050}, {Text: "\xff", Voice: "v", Rate: 8000},
	} {
		_, err := speak(t, s, func(http.ResponseWriter, *http.Request) { t.Errorf("%+v was sent", s) })
		if got, ok := errors.AsType[*providers.Error](err); !ok || got.Kind != providers.KindBadRequest {
			t.Errorf("%+v: got %v", s, err)
		}
	}
}
