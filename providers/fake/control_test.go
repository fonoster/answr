package fake

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/fonoster/answr/providers"
)

func TestControl(t *testing.T) {
	p := start(t)
	control := httptest.NewServer(p.Control())
	defer control.Close()
	put := func(name, body string) answer {
		t.Helper()
		return do(t, http.MethodPut, control.URL+"/providers/"+name, body)
	}
	requests := func(name string) string {
		t.Helper()
		a := do(t, http.MethodGet, control.URL+"/providers/"+name+"/requests", "")
		wantStatus(t, a, http.StatusOK)
		return a.body
	}

	for name, body := range map[string]string{
		"llm": `{"script": [{"content": "scripted"}, {"tool_calls": [{"name": "hand_back", "arguments": {"intent": "hours"}}], "stop": "length"}]}`,
		"tts": `{"delayMs": 1}`,
		"stt": `{"script": [{"atMs": 1, "text": "scripted", "final": true, "language": "en-US", "onFinalize": false}]}`,
	} {
		wantStatus(t, put(name, body), http.StatusNoContent)
	}
	wantScripted := func() {
		t.Helper()
		if got := len(p.LLM.behavior.Script); got != 2 {
			t.Errorf("the LLM has %d replies, want 2", got)
		}
	}
	wantScripted()

	for _, c := range []struct{ name, body, message string }{
		{"llm", `{"dealyMs": 200}`, `unknown key "dealyMs"`},
		{"llm", `{"script": [{"contents": "x"}]}`, `unknown key "contents" in /script/0`},
		{"llm", `{"script": [{"content": "x", "stop": "soon"}]}`, `script entry 1: stop can't be "soon"`},
		{"tts", `{"failNext": "auth"}`, `failNext can't be "auth"`},
		{"tts", `{"delayMs": -1}`, `delayMs can't be -1`},
	} {
		a := put(c.name, c.body)
		wantStatus(t, a, http.StatusBadRequest)
		got, _ := parsed(t, a.body).(object)["error"].(object)
		if want := (object{"code": "bad_request", "message": c.message}); !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	wantStatus(t, put("stt", `{"script": [{"at": 1}]}`), http.StatusBadRequest)
	wantStatus(t, put("tts", `not JSON`), http.StatusBadRequest)
	wantScripted()

	for _, a := range []answer{put("sst", `{}`), do(t, http.MethodGet, control.URL+"/providers/sst/requests", "")} {
		wantStatus(t, a, http.StatusNotFound)
		wantJSON(t, a.body, `{"error": {"code": "not_found", "message": "unknown provider \"sst\""}}`)
	}

	said := do(t, http.MethodPost, p.LLM.URL()+"/v1/chat/completions?x=1", `{"model": "m", "messages": [{"role": "user", "content": "Hi"}]}`,
		"Authorization", "Bearer "+fakeKey, "X-Api-Key", fakeKey)
	if !strings.Contains(said.body, "scripted") {
		t.Errorf("the LLM says %s", said.body)
	}
	body := requests("llm")
	if strings.Contains(body, fakeKey) {
		t.Errorf("the control API shows a key: %s", body)
	}
	list := parsed(t, body).(object)["requests"].([]any)
	if len(list) != 1 {
		t.Fatalf("got %d requests, want 1", len(list))
	}
	first := list[0].(object)
	headers := first["headers"].(object)
	delete(headers, "Accept-Encoding") // from Go's client, as are the next two
	delete(headers, "User-Agent")
	delete(headers, "Content-Length")
	if want := (object{"Authorization": "[redacted]", "X-Api-Key": "[redacted]"}); !reflect.DeepEqual(headers, want) {
		t.Errorf("got headers %v, want %v", headers, want)
	}
	if at, _ := first["at"].(float64); at < 1.7e12 {
		t.Errorf("at is %v, not unix ms", first["at"])
	}
	if first["method"] != "POST" || first["path"] != "/v1/chat/completions?x=1" || first["body"].(object)["model"] != "m" {
		t.Errorf("got %v", first)
	}
	if got := p.LLM.Requests()[0].Headers.Get("Authorization"); got != "Bearer "+fakeKey {
		t.Errorf("Requests() has the key %q", got)
	}

	if _, err := p.TTS.Speak(t.Context(), providers.Speech{Text: "Hi", Rate: 8000}); err != nil {
		t.Fatal(err)
	}
	spoken := parsed(t, requests("tts")).(object)["requests"].([]any)[0].(object)
	delete(spoken, "at")
	if want := (object{"body": object{"text": "Hi", "voice": "", "language": "", "rate": 8000.0}}); !reflect.DeepEqual(spoken, want) {
		t.Errorf("got %v, want %v", spoken, want)
	}

	ask := func() string {
		t.Helper()
		a := do(t, http.MethodPost, p.LLM.URL()+"/v1/chat/completions", `{"model": "m", "messages": [{"role": "user", "content": "Hi"}]}`)
		wantStatus(t, a, http.StatusOK)
		return a.body
	}
	stream, err := p.STT.Listen(t.Context(), providers.Listen{Rate: 8000})
	if err != nil {
		t.Fatal(err)
	}
	stream.Close()
	names := []string{"llm", "tts", "stt"}
	for _, name := range names {
		if len(parsed(t, requests(name)).(object)["requests"].([]any)) == 0 {
			t.Errorf("%s was not asked before the reset", name)
		}
	}
	wantStatus(t, do(t, http.MethodPost, control.URL+"/reset", ""), http.StatusNoContent)
	for _, name := range names {
		wantJSON(t, requests(name), `{"requests": []}`)
	}
	if got := ask(); !strings.Contains(got, "Echo: Hi") {
		t.Errorf("after the reset, the LLM says %s", got)
	}
	if p.TTS.behavior.DelayMs != 0 || p.STT.behavior.Script != nil {
		t.Error("the voice or the recognizer kept its behavior")
	}

	// A missing key takes its default: PUT replaces all.
	const hi = `{"model": "m", "messages": [{"role": "user", "content": "Hi"}]}`
	wantStatus(t, put("llm", `{"rejectKey": true}`), http.StatusNoContent)
	wantStatus(t, do(t, http.MethodPost, p.LLM.URL()+"/v1/chat/completions", hi), http.StatusUnauthorized)
	wantStatus(t, put("llm", `{}`), http.StatusNoContent)
	ask()
}
