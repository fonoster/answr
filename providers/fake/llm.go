package fake

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fonoster/answr/providers"
)

// LLM is a server that speaks OpenAI's Chat Completions and Anthropic's Messages over one script.
type LLM struct {
	scripted[Reply]
	NoEcho bool // without a script it fails, and doesn't repeat what it was told. Set it before the first request

	url string
	ids atomic.Int64
}

// How a Reply can end, other than by itself.
const (
	StopLength  = "length"
	StopRefusal = "refusal"
)

// Reply is one answer of the LLM: words, tool calls or both.
type Reply struct {
	Content   string     `json:"content,omitzero"`
	ToolCalls []ToolCall `json:"tool_calls,omitzero"`
	Stop      string     `json:"stop,omitzero"`
}

// ToolCall is a tool the LLM asks for. Arguments that are a string go out as they are, to script broken JSON.
type ToolCall struct {
	Name      string `json:"name"`
	Arguments any    `json:"arguments,omitzero"`
}

func (r Reply) check() error {
	if r.Stop != "" && r.Stop != StopLength && r.Stop != StopRefusal {
		return fmt.Errorf("stop can't be %q", r.Stop)
	}
	for _, call := range r.ToolCalls {
		if call.Name == "" {
			return errors.New("a tool call needs a name")
		}
	}
	return nil
}

// URL is the root of the server. The paths under it are /v1/chat/completions and /v1/messages.
func (l *LLM) URL() string { return l.url }

// llmFormat is how one wire format reads a request and writes an answer.
type llmFormat struct {
	requestID string // the header
	refuse    func(r *http.Request, body map[string]jsontext.Value) string
	reply     func(id string, model string, reply Reply, in, out int) any
	fail      func(id string, status int, code, message string) any
}

func formatOf(path string) (llmFormat, bool) {
	switch path {
	case "/v1/chat/completions":
		return llmFormat{"X-Request-Id", refuseNothing, chatCompletion, openAIError}, true
	case "/v1/messages":
		return llmFormat{"Request-Id", refuseMessages, message, anthropicError}, true
	}
	return llmFormat{"X-Request-Id", refuseNothing, chatCompletion, openAIError}, false
}

// ServeHTTP answers one request.
func (l *LLM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := fmt.Sprintf("fake_%d", l.ids.Add(1))
	format, known := formatOf(r.URL.Path)
	w.Header().Set(format.requestID, "req_"+id)
	fail := func(status int, code, message string) {
		writeJSON(w, status, format.fail("req_"+id, status, code, message))
	}
	body, ok := l.arriveHTTP(w, r, fail)
	if !ok {
		return
	}
	if !known || r.Method != http.MethodPost {
		fail(http.StatusNotFound, codeNotFound, "use POST /v1/chat/completions or POST /v1/messages")
		return
	}
	req, problem := readLLMRequest(r, body, format)
	if problem != "" {
		fail(http.StatusBadRequest, string(providers.KindBadRequest), problem)
		return
	}
	reply, ok := l.next()
	if !ok && l.NoEcho {
		fail(http.StatusNotFound, "no_script", "no script is left")
		return
	} else if !ok {
		reply = Reply{Content: "Echo: " + req.lastUser()}
	}
	out := countWords(reply.Content)
	if out == 0 && len(reply.ToolCalls) > 0 {
		out = 10
	}
	writeJSON(w, http.StatusOK, format.reply(id, req.Model, reply, req.words(), out))
}

func (l *LLM) next() (Reply, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.behavior.Script) == 0 {
		return Reply{}, false
	}
	reply := l.behavior.Script[0]
	l.behavior.Script = l.behavior.Script[1:]
	return reply, true
}

type llmRequest struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	System   any    `json:"system"` // only in Messages
	Messages []struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	} `json:"messages"`
}

// readLLMRequest returns the request, or what is wrong with it.
func readLLMRequest(r *http.Request, data []byte, format llmFormat) (req llmRequest, problem string) {
	var keys map[string]jsontext.Value
	if err := json.Unmarshal(data, &keys); err != nil {
		return req, "the body is not a JSON object"
	}
	if err := json.Unmarshal(data, &req); err != nil {
		return req, err.Error()
	}
	switch {
	case req.Model == "":
		return req, "model is required"
	case len(req.Messages) == 0:
		return req, "messages is required"
	case req.Stream:
		return req, "the fake doesn't stream"
	}
	return req, format.refuse(r, keys)
}

func refuseNothing(*http.Request, map[string]jsontext.Value) string { return "" }

func refuseMessages(r *http.Request, body map[string]jsontext.Value) string {
	if r.Header.Get("Anthropic-Version") == "" {
		return "the anthropic-version header is required"
	}
	if _, ok := body["max_tokens"]; !ok {
		return "max_tokens is required"
	}
	for _, key := range []string{"temperature", "top_p", "top_k"} {
		if _, ok := body[key]; ok {
			return key + " is not supported by current models"
		}
	}
	return ""
}

// lastUser is the last thing the user said. In Messages, tool results are user messages too, and they don't count.
func (r llmRequest) lastUser() string {
	for i := len(r.Messages) - 1; i >= 0; i-- {
		if m := r.Messages[i]; m.Role == "user" {
			if text := textOf(m.Content, false); text != "" {
				return text
			}
		}
	}
	return ""
}

func (r llmRequest) words() int {
	n := countWords(textOf(r.System, true))
	for _, m := range r.Messages {
		n += countWords(textOf(m.Content, true))
	}
	return n
}

func countWords(text string) int { return len(strings.Fields(text)) }

// textOf is the text of a content: a string, or a list of blocks. A tool result has a content of its own.
func textOf(content any, toolResults bool) string {
	switch content := content.(type) {
	case string:
		return content
	case []any:
		var texts []string
		for _, block := range content {
			block, _ := block.(object)
			if text, ok := block["text"].(string); ok {
				texts = append(texts, text)
			} else if toolResults {
				texts = append(texts, textOf(block["content"], true))
			}
		}
		return strings.Join(texts, "\n")
	}
	return ""
}

func chatCompletion(id, model string, reply Reply, in, out int) any {
	msg := object{"role": "assistant", "content": nil, "refusal": nil}
	finish := "stop"
	if len(reply.ToolCalls) > 0 {
		finish = "tool_calls"
		calls := make([]object, len(reply.ToolCalls))
		for i, call := range reply.ToolCalls {
			calls[i] = object{"id": fmt.Sprintf("call_%s_%d", id, i), "type": "function",
				"function": object{"name": call.Name, "arguments": argumentsText(call.Arguments)}}
		}
		msg["tool_calls"] = calls
	}
	if reply.Content != "" || len(reply.ToolCalls) == 0 {
		msg["content"] = reply.Content
	}
	switch reply.Stop {
	case StopLength:
		finish = "length"
	case StopRefusal:
		finish = "stop"
		msg["content"], msg["refusal"] = nil, cmp.Or(reply.Content, "I can't help with that.")
	}
	return object{
		"id": "chatcmpl-" + id, "object": "chat.completion", "created": time.Now().Unix(), "model": model,
		"choices": []object{{"index": 0, "message": msg, "logprobs": nil, "finish_reason": finish}},
		"usage":   object{"prompt_tokens": in, "completion_tokens": out, "total_tokens": in + out},
	}
}

func argumentsText(arguments any) string {
	if text, ok := arguments.(string); ok {
		return text
	}
	return asText(orEmpty(arguments))
}

func orEmpty(arguments any) any {
	if arguments == nil {
		return object{}
	}
	return arguments
}

func message(id, model string, reply Reply, in, out int) any {
	content := []object{{"type": "thinking", "thinking": "", "signature": "fake"}}
	stop := "end_turn"
	if reply.Content != "" {
		content = append(content, object{"type": "text", "text": reply.Content})
	}
	for i, call := range reply.ToolCalls {
		stop = "tool_use"
		content = append(content, object{"type": "tool_use", "id": fmt.Sprintf("toolu_%s_%d", id, i), "name": call.Name,
			"input": orEmpty(call.Arguments)})
	}
	switch reply.Stop {
	case StopLength:
		stop = "max_tokens"
	case StopRefusal:
		stop = "refusal"
	}
	return object{
		"id": "msg_" + id, "type": "message", "role": "assistant", "model": model,
		"content": content, "stop_reason": stop, "stop_sequence": nil,
		"usage": object{"input_tokens": in, "output_tokens": out},
	}
}

func openAIError(_ string, status int, code, message string) any {
	kind := "invalid_request_error"
	if status >= 500 {
		kind = "server_error"
	}
	return object{"error": object{"message": message, "type": kind, "param": nil, "code": code}}
}

func anthropicError(id string, _ int, code, message string) any {
	if code == codeInvalidKey {
		code = "authentication_error"
	}
	return object{"type": "error", "error": object{"type": code, "message": message}, "request_id": id}
}
