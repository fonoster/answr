package engine

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"

	"github.com/fonoster/answr/session"
)

type modelList struct {
	Object string  `json:"object"`
	Data   []model `json:"data"`
}

type model struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

type completion struct {
	ID      string             `json:"id"`
	Object  string             `json:"object"`
	Created int64              `json:"created"`
	Model   string             `json:"model"`
	Choices []completionChoice `json:"choices"`
	Usage   usage              `json:"usage"`
	Answr   callStatus         `json:"answr"`
}

type completionChoice struct {
	Index        int               `json:"index"`
	Message      completionMessage `json:"message"`
	Logprobs     *struct{}         `json:"logprobs"` // always null
	FinishReason string            `json:"finish_reason"`
}

type completionMessage struct {
	Role    string  `json:"role"`
	Content *string `json:"content"` // null when there is only a tool call
	Refusal *string `json:"refusal"` // always null

	ToolCalls []toolCall `json:"tool_calls,omitzero"`
}

// toolCall is a tool for the client to run. Index is only in a stream.
type toolCall struct {
	Index    *int     `json:"index,omitzero"`
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Function function `json:"function"`
}

type function struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// usage is all zeros: no LLM ran.
type usage struct {
	Prompt     int `json:"prompt_tokens"`
	Completion int `json:"completion_tokens"`
	Total      int `json:"total_tokens"`
}

type callStatus struct {
	Status session.Status `json:"status"`
}

type chunk struct {
	ID      string         `json:"id"`
	Object  string         `json:"object"`
	Created int64          `json:"created"`
	Model   string         `json:"model"`
	Choices []chunkChoice  `json:"choices"`
	Usage   jsontext.Value `json:"usage,omitzero"` // left out, null, or a usage
	Answr   *callStatus    `json:"answr,omitzero"`
}

type chunkChoice struct {
	Index        int       `json:"index"`
	Delta        delta     `json:"delta"`
	Logprobs     *struct{} `json:"logprobs"` // always null
	FinishReason *string   `json:"finish_reason"`
}

type delta struct {
	Role    string  `json:"role,omitzero"`
	Content *string `json:"content,omitzero"`

	ToolCalls []toolCall `json:"tool_calls,omitzero"`
}

func completionOf(a *answer) completion {
	var content string
	for i := range a.says {
		content += a.piece(i)
	}
	m := completionMessage{Role: assistant, Content: &content}
	if a.call != nil {
		m.ToolCalls = []toolCall{*a.call}
		if content == "" {
			m.Content = nil
		}
	}
	return completion{
		ID: a.id, Object: "chat.completion", Created: a.created, Model: a.model,
		Choices: []completionChoice{{Message: m, FinishReason: a.finish()}},
		Answr:   callStatus{a.status},
	}
}

func (a *answer) finish() string {
	if a.call != nil {
		return "tool_calls"
	}
	return "stop"
}

// piece is what a stream sends for the say i. Together they are the whole text.
func (a *answer) piece(i int) string {
	if i == 0 {
		return a.says[i]
	}
	return " " + a.says[i]
}

// writeStream sends an answer as chunks. The turn is over by then, so a stream never has an error inside.
func writeStream(w http.ResponseWriter, a *answer, includeUsage bool) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	send := func(c chunk) {
		c.ID, c.Object, c.Created, c.Model = a.id, "chat.completion.chunk", a.created, a.model
		if includeUsage && c.Usage == nil {
			c.Usage = jsontext.Value("null")
		}
		w.Write([]byte("data: "))
		json.MarshalWrite(w, c) // it only fails when the client left
		w.Write([]byte("\n\n"))
	}
	var empty string
	send(chunk{Choices: []chunkChoice{{Delta: delta{Role: assistant, Content: &empty}}}})
	for i := range a.says {
		piece := a.piece(i)
		send(chunk{Choices: []chunkChoice{{Delta: delta{Content: &piece}}}})
	}
	if a.call != nil {
		call, first := *a.call, 0
		call.Index = &first
		send(chunk{Choices: []chunkChoice{{Delta: delta{ToolCalls: []toolCall{call}}}}})
	}
	finish := a.finish()
	send(chunk{Choices: []chunkChoice{{FinishReason: &finish}}, Answr: &callStatus{a.status}})
	if includeUsage {
		send(chunk{Usage: jsontext.Value(`{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}`)})
	}
	w.Write([]byte("data: [DONE]\n\n"))
}

// failure is an error for the client.
type failure struct {
	status               int
	code, param, message string
}

func invalid(code, param, message string) *failure {
	return &failure{http.StatusBadRequest, code, param, message}
}

// unavailable is for a way to talk that this server doesn't have now.
func unavailable(param, message string) *failure {
	return &failure{http.StatusServiceUnavailable, "unavailable", param, message}
}

func badRequest(message string) *failure { return invalid("bad_request", "", message) }

func badField(name, problem string) *failure {
	return invalid("bad_request", name, name+" "+problem)
}

func writeFailure(w http.ResponseWriter, f *failure) {
	var body struct {
		Error struct {
			Message string  `json:"message"`
			Type    string  `json:"type"`
			Param   *string `json:"param"`
			Code    string  `json:"code"`
		} `json:"error"`
	}
	body.Error.Message, body.Error.Type, body.Error.Code = f.message, "invalid_request_error", f.code
	if f.status >= http.StatusInternalServerError {
		body.Error.Type = "server_error"
	}
	if f.param != "" {
		body.Error.Param = &f.param
	}
	// OpenAI's libraries send a 500 twice more by themselves.
	w.Header().Set("X-Should-Retry", "false")
	writeJSON(w, f.status, body)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.MarshalWrite(w, body) // it only fails when the client left
}
