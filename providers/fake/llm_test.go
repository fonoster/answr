package fake

import (
	"net/http"
	"strings"
	"testing"
)

const (
	chatRequest = `{"model": "some-model", "messages": [
		{"role": "system", "content": "You are the front desk."},
		{"role": "user", "content": "Can I bring my parrot?"},
		{"role": "assistant", "content": null, "tool_calls": [{"id": "c1", "type": "function", "function": {"name": "x", "arguments": "{}"}}]},
		{"role": "tool", "tool_call_id": "c1", "content": "no pets"}]}`
	messagesRequest = `{"model": "some-model", "max_tokens": 100, "system": "You are the front desk.", "messages": [
		{"role": "user", "content": [{"type": "text", "text": "Can I bring my parrot?"}]},
		{"role": "assistant", "content": [{"type": "tool_use", "id": "c1", "name": "x", "input": {}}]},
		{"role": "user", "content": [{"type": "tool_result", "tool_use_id": "c1", "content": "no pets"}]}]}`
)

func TestLLM(t *testing.T) {
	p := start(t)
	script := []Reply{
		{Content: "We don't allow pets."},
		{ToolCalls: []ToolCall{{Name: "hand_back", Arguments: map[string]any{"intent": "hours", "n": 3}}, {Name: "wait"}}},
		{Content: "One moment.", ToolCalls: []ToolCall{{Name: "hand_back", Arguments: `{"intent": `}}},
		{Content: "We open at", Stop: StopLength},
		{Content: "I can't say.", Stop: StopRefusal},
	}
	const usage = `"prompt_tokens": 12, "completion_tokens": `

	chat := []string{
		`{"index": 0, "logprobs": null, "finish_reason": "stop", "message": {"role": "assistant", "refusal": null, "content": "We don't allow pets."}} | ` + usage + `4, "total_tokens": 16`,
		`{"index": 0, "logprobs": null, "finish_reason": "tool_calls", "message": {"role": "assistant", "refusal": null, "content": null, "tool_calls": [
			{"id": "call_fake_2_0", "type": "function", "function": {"name": "hand_back", "arguments": "{\"intent\":\"hours\",\"n\":3}"}},
			{"id": "call_fake_2_1", "type": "function", "function": {"name": "wait", "arguments": "{}"}}]}} | ` + usage + `10, "total_tokens": 22`,
		`{"index": 0, "logprobs": null, "finish_reason": "tool_calls", "message": {"role": "assistant", "refusal": null, "content": "One moment.", "tool_calls": [
			{"id": "call_fake_3_0", "type": "function", "function": {"name": "hand_back", "arguments": "{\"intent\": "}}]}} | ` + usage + `2, "total_tokens": 14`,
		`{"index": 0, "logprobs": null, "finish_reason": "length", "message": {"role": "assistant", "refusal": null, "content": "We open at"}} | ` + usage + `3, "total_tokens": 15`,
		`{"index": 0, "logprobs": null, "finish_reason": "stop", "message": {"role": "assistant", "refusal": "I can't say.", "content": null}} | ` + usage + `3, "total_tokens": 15`,
		`{"index": 0, "logprobs": null, "finish_reason": "stop", "message": {"role": "assistant", "refusal": null, "content": "Echo: Can I bring my parrot?"}} | ` + usage + `6, "total_tokens": 18`,
	}
	t.Run("chat completions", func(t *testing.T) {
		p.LLM.Set(Behavior[Reply]{Script: script})
		for _, want := range chat {
			choice, usage, _ := strings.Cut(want, " | ")
			a := do(t, http.MethodPost, p.LLM.URL()+"/v1/chat/completions", chatRequest)
			wantStatus(t, a, http.StatusOK)
			if a.headers.Get("X-Request-Id") == "" {
				t.Error("no X-Request-Id")
			}
			wantJSON(t, a.body, `{"object": "chat.completion", "model": "some-model", "choices": [`+choice+`], "usage": {`+usage+`}}`, "id", "created")
		}
	})

	const thinking = `{"type": "thinking", "thinking": "", "signature": "fake"}`
	messages := []string{
		`"stop_reason": "end_turn", "content": [` + thinking + `, {"type": "text", "text": "We don't allow pets."}] | 4`,
		`"stop_reason": "tool_use", "content": [` + thinking + `, {"type": "tool_use", "id": "toolu_fake_8_0", "name": "hand_back", "input": {"intent": "hours", "n": 3}},
			{"type": "tool_use", "id": "toolu_fake_8_1", "name": "wait", "input": {}}] | 10`,
		`"stop_reason": "tool_use", "content": [` + thinking + `, {"type": "text", "text": "One moment."},
			{"type": "tool_use", "id": "toolu_fake_9_0", "name": "hand_back", "input": "{\"intent\": "}] | 2`,
		`"stop_reason": "max_tokens", "content": [` + thinking + `, {"type": "text", "text": "We open at"}] | 3`,
		`"stop_reason": "refusal", "content": [` + thinking + `, {"type": "text", "text": "I can't say."}] | 3`,
		`"stop_reason": "end_turn", "content": [` + thinking + `, {"type": "text", "text": "Echo: Can I bring my parrot?"}] | 6`,
	}
	t.Run("messages", func(t *testing.T) {
		p.LLM.Set(Behavior[Reply]{Script: script})
		for _, want := range messages {
			answer, out, _ := strings.Cut(want, " | ")
			a := do(t, http.MethodPost, p.LLM.URL()+"/v1/messages", messagesRequest, "Anthropic-Version", "2023-06-01")
			wantStatus(t, a, http.StatusOK)
			wantJSON(t, a.body, `{"type": "message", "role": "assistant", "model": "some-model", "stop_sequence": null,
				"usage": {"input_tokens": 12, "output_tokens": `+out+`}, `+answer+`}`, "id")
		}
	})

	const user = `"messages": [{"role": "user", "content": "hi"}]`
	version := []string{"Anthropic-Version", "2023-06-01"}
	for _, c := range []struct {
		name, path, body string
		headers          []string
	}{
		{"chat, stream", "/v1/chat/completions", `{"model": "m", "stream": true, ` + user + `}`, nil},
		{"chat, no messages", "/v1/chat/completions", `{"model": "m"}`, nil},
		{"chat, no model", "/v1/chat/completions", `{` + user + `}`, nil},
		{"chat, not JSON", "/v1/chat/completions", `{"model": `, nil},
		{"messages, stream", "/v1/messages", `{"model": "m", "max_tokens": 1, "stream": true, ` + user + `}`, version},
		{"messages, no messages", "/v1/messages", `{"model": "m", "max_tokens": 1}`, version},
		{"messages, no model", "/v1/messages", `{"max_tokens": 1, ` + user + `}`, version},
		{"messages, no max_tokens", "/v1/messages", `{"model": "m", ` + user + `}`, version},
		{"messages, no version", "/v1/messages", `{"model": "m", "max_tokens": 1, ` + user + `}`, nil},
		{"messages, temperature", "/v1/messages", `{"model": "m", "max_tokens": 1, "temperature": 0, ` + user + `}`, version},
		{"messages, top_p", "/v1/messages", `{"model": "m", "max_tokens": 1, "top_p": 1, ` + user + `}`, version},
		{"messages, top_k", "/v1/messages", `{"model": "m", "max_tokens": 1, "top_k": 1, ` + user + `}`, version},
	} {
		t.Run("refuses "+c.name, func(t *testing.T) {
			p.LLM.Set(Behavior[Reply]{Script: []Reply{{Content: "kept"}}})
			wantStatus(t, do(t, http.MethodPost, p.LLM.URL()+c.path, c.body, c.headers...), http.StatusBadRequest)
			a := do(t, http.MethodPost, p.LLM.URL()+"/v1/chat/completions", chatRequest)
			if !strings.Contains(a.body, `"kept"`) {
				t.Errorf("a refused request took from the script: %s", a.body)
			}
		})
	}

	t.Run("errors", func(t *testing.T) {
		p.LLM.Set(Behavior[Reply]{RejectKey: true})
		wantJSON(t, do(t, http.MethodPost, p.LLM.URL()+"/v1/chat/completions", chatRequest, "Authorization", "Bearer "+fakeKey).body,
			`{"error": {"message": "Incorrect API key provided: `+fakeKey+`", "type": "invalid_request_error", "param": null, "code": "invalid_api_key"}}`)
		a := do(t, http.MethodPost, p.LLM.URL()+"/v1/messages", messagesRequest, "X-Api-Key", fakeKey)
		wantJSON(t, a.body, `{"type": "error", "error": {"type": "authentication_error", "message": "Incorrect API key provided: `+fakeKey+`"},
			"request_id": "`+a.headers.Get("Request-Id")+`"}`)
		p.LLM.Set(Behavior[Reply]{FailNext: "provider_unavailable"})
		wantJSON(t, do(t, http.MethodPost, p.LLM.URL()+"/v1/messages", messagesRequest).body,
			`{"type": "error", "error": {"type": "provider_unavailable", "message": "scripted failure"}}`, "request_id")
	})
}
