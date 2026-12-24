package fake

import (
	"encoding/json/jsontext"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/fonoster/answr/providers"
)

const codeNotFound = "not_found"

func errorBody(code, message string) any {
	return object{"error": object{"code": code, "message": message}}
}

// Control is the control API, over HTTP: the same as Set, Requests and Reset, but it hides what may be a key. See docs/FAKES.md.
func (p *Providers) Control() http.Handler {
	fakes := map[string]interface {
		put(data []byte) error
		Requests() []Request
	}{"llm": p.LLM, "tools": p.Tools, "tts": p.TTS, "stt": p.STT}

	unknown := func(w http.ResponseWriter, name string) {
		writeJSON(w, http.StatusNotFound, errorBody(codeNotFound, fmt.Sprintf("unknown provider %q", name)))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /providers/{name}", func(w http.ResponseWriter, r *http.Request) {
		fake, ok := fakes[r.PathValue("name")]
		if !ok {
			unknown(w, r.PathValue("name"))
			return
		}
		data, err := io.ReadAll(r.Body)
		if err == nil {
			err = fake.put(data)
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorBody(string(providers.KindBadRequest), err.Error()))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /providers/{name}/requests", func(w http.ResponseWriter, r *http.Request) {
		fake, ok := fakes[r.PathValue("name")]
		if !ok {
			unknown(w, r.PathValue("name"))
			return
		}
		requests := []controlRequest{}
		for _, request := range fake.Requests() {
			requests = append(requests, controlRequest{
				request.At, request.Method, request.Path, hideKeys(request.Headers), request.Body,
			})
		}
		writeJSON(w, http.StatusOK, object{"requests": requests})
	})
	mux.HandleFunc("POST /reset", func(w http.ResponseWriter, _ *http.Request) {
		p.Reset()
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

type controlRequest struct {
	At      int64             `json:"at"`
	Method  string            `json:"method,omitzero"`
	Path    string            `json:"path,omitzero"`
	Headers map[string]string `json:"headers,omitzero"`
	Body    jsontext.Value    `json:"body,omitzero"`
}

// hideKeys shows the values of a few headers that never hold a key. Any other may, since a tool can use any name for it.
func hideKeys(headers http.Header) map[string]string {
	if headers == nil {
		return nil
	}
	out := map[string]string{}
	for name, values := range headers {
		switch name {
		case "Accept", "Accept-Encoding", "Anthropic-Version", "Content-Length", "Content-Type", "Idempotency-Key", "User-Agent":
			out[name] = strings.Join(values, ", ")
		default:
			out[name] = "[redacted]"
		}
	}
	return out
}
