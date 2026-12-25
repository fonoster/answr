// Package anthropic asks Claude over Anthropic's Messages API. Answers are streamed, as Anthropic advises for long ones: a
// connection that is silent for minutes can drop, and its answer is paid for anyway.
package anthropic

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/internal/speech"
	"github.com/fonoster/answr/providers/secret"
)

const (
	name      = "anthropic"
	address   = "https://api.anthropic.com"
	version   = "2026-10-21"
	maxAnswer = 1 << 20
	maxEvent  = 2 << 20
	maxStream = 64 << 20 // an event can hold a few letters
)

// Config is which model to ask.
type Config struct {
	Model   string
	BaseURL string // "" is Anthropic's own
	Key     secret.Value
}

// Client is a providers.LLM. Many requests can run at once.
type Client struct {
	model string
	http  *speech.Provider
}

var _ providers.LLM = (*Client)(nil)

// New makes no request. Its errors don't repeat the BaseURL, which may hold a key by mistake.
func New(c Config) (*Client, error) {
	if c.Model == "" {
		return nil, fmt.Errorf("provider %q: the model is missing", name)
	}
	p, err := speech.New(name, cmp.Or(c.BaseURL, address), c.Key)
	if err != nil {
		return nil, err
	}
	return &Client{model: c.Model, http: p}, nil
}

type request struct {
	Model     string    `json:"model"`
	MaxTokens int       `json:"max_tokens"`
	Stream    bool      `json:"stream"`
	System    string    `json:"system,omitzero"`
	Messages  []message `json:"messages"`
	Tools     []tool    `json:"tools,omitempty"`
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

func (c *Client) wire(r providers.Request) request {
	out := request{Model: c.model, MaxTokens: r.MaxTokens, Stream: true, System: r.System, Messages: []message{}}
	for _, m := range r.Messages {
		role := "user"
		if m.Assistant {
			role = "assistant"
		}
		out.Messages = append(out.Messages, message{role, m.Text})
	}
	for _, t := range r.Tools {
		out.Tools = append(out.Tools, tool{t.Name, t.Description, t.Parameters})
	}
	return out
}

// Complete makes one request, and never tries again.
func (c *Client) Complete(ctx context.Context, r providers.Request) (providers.Completion, error) {
	resp, id, err := c.http.Post(ctx, speech.Request{
		Path: "v1/messages", Body: c.wire(r),
		Headers:   map[string]string{"Anthropic-Version": version},
		KeyHeader: "Authorization", Scheme: "Bearer ",
		RequestIDHeader: "Request-Id",
		ReadFailure: func(data []byte) (message, requestID string) {
			var body event
			if json.Unmarshal(data, &body) != nil {
				return "", ""
			}
			return body.Error.Message, body.RequestID
		},
	})
	if err != nil {
		return providers.Completion{}, err
	}
	defer resp.Body.Close()
	var a answer
	err = a.read(resp.Body)
	if fail, ok := errors.AsType[*providers.Error](err); ok {
		fail.Provider, fail.Status, fail.RequestID, fail.Message = name, resp.StatusCode, id, c.http.HideKey(fail.Message)
		return providers.Completion{Usage: a.used}, fail
	} else if err != nil {
		return providers.Completion{Usage: a.used}, c.http.Unanswered(ctx, err, id)
	}
	return providers.Completion{Text: a.text, Calls: a.calls, Usage: a.used}, nil
}

// event is any event of a stream, and also the body of an error.
type event struct {
	Type    string `json:"type"`
	Message struct {
		Usage usage `json:"usage"`
	} `json:"message"`
	Index        int `json:"index"`
	ContentBlock struct {
		Type string `json:"type"`
		Name string `json:"name"`
		Text string `json:"text"`
	} `json:"content_block"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Usage usage `json:"usage"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
	RequestID string `json:"request_id"`
}

type usage struct {
	Input      int `json:"input_tokens"`
	CacheWrite int `json:"cache_creation_input_tokens"`
	CacheRead  int `json:"cache_read_input_tokens"`
	Output     int `json:"output_tokens"` // with what the model thought
}

func (u usage) in() int { return u.Input + u.CacheWrite + u.CacheRead }

type block struct {
	kind, name string
	text       strings.Builder // of a tool call, its input
}

type answer struct {
	text  string
	calls []providers.ToolCall
	used  providers.Usage // stays zero until the provider gives the final count

	blocks []*block
	size   int
	in     int
	stop   string
	begun  bool
}

func bad(kind providers.Kind, why string) error { return &providers.Error{Kind: kind, Message: why} }

// read takes the whole stream. Its own errors are in words that are never the model's.
func (a *answer) read(stream io.Reader) error {
	lines := bufio.NewScanner(io.LimitReader(stream, maxStream))
	lines.Buffer(nil, maxEvent)
	for lines.Scan() {
		data, ok := bytes.CutPrefix(lines.Bytes(), []byte("data:"))
		if !ok {
			continue // the name of the event, which its data repeats
		}
		var e event
		if json.Unmarshal(data, &e) != nil {
			return bad(providers.KindBadAnswer, "an event of the stream isn't JSON")
		}
		if e.Type == "message_stop" {
			return a.finish()
		}
		if err := a.take(e); err != nil {
			return err
		}
	}
	switch err := lines.Err(); {
	case errors.Is(err, bufio.ErrTooLong):
		return bad(providers.KindBadAnswer, "an event of the stream is over 2 MiB")
	case err != nil:
		return err
	case !a.begun:
		return bad(providers.KindBadAnswer, "the answer isn't a stream of events")
	}
	return bad(providers.KindUnavailable, "the stream ended before the answer did")
}

// take ignores the events it doesn't know, as the API asks.
func (a *answer) take(e event) error {
	switch e.Type {
	case "message_start":
		a.begun, a.in = true, e.Message.Usage.in()
	case "content_block_start":
		if e.Index != len(a.blocks) {
			return bad(providers.KindBadAnswer, "the parts of the answer are out of order")
		}
		b := &block{kind: e.ContentBlock.Type, name: e.ContentBlock.Name}
		a.blocks = append(a.blocks, b)
		return a.add(b, e.ContentBlock.Text)
	case "content_block_delta":
		if e.Index < 0 || e.Index >= len(a.blocks) {
			return bad(providers.KindBadAnswer, "the parts of the answer are out of order")
		}
		return a.add(a.blocks[e.Index], e.Delta.Text+e.Delta.PartialJSON)
	case "message_delta":
		a.stop = cmp.Or(e.Delta.StopReason, a.stop)
		a.in = cmp.Or(e.Usage.in(), a.in)
		if e.Usage.Output > 0 {
			a.used = providers.Usage{InputTokens: a.in, OutputTokens: e.Usage.Output}
		}
	case "error":
		kind := kindOf(e.Error.Type)
		if kind == providers.KindAuth {
			return bad(kind, "")
		}
		return bad(kind, e.Error.Message)
	}
	return nil
}

func (a *answer) add(b *block, text string) error {
	if a.size += len(text); a.size > maxAnswer {
		return bad(providers.KindBadAnswer, "the answer is over 1 MiB")
	}
	b.text.WriteString(text)
	return nil
}

func (a *answer) finish() error {
	switch a.stop {
	case "end_turn", "tool_use":
	case "refusal":
		return bad(providers.KindRefused, "the model declined")
	case "max_tokens":
		return bad(providers.KindIncomplete, "the model ran out of tokens")
	default:
		return bad(providers.KindIncomplete, "the model stopped for a reason we don't know")
	}
	for _, b := range a.blocks {
		switch b.kind {
		case "text":
			a.text += b.text.String()
		case "tool_use":
			input := jsontext.Value(cmp.Or(b.text.String(), "{}"))
			if b.name == "" {
				return bad(providers.KindBadAnswer, "a tool call has no name")
			} else if input.Kind() != '{' || !input.IsValid() {
				return bad(providers.KindBadAnswer, "the arguments of a tool call aren't a JSON object")
			}
			a.calls = append(a.calls, providers.ToolCall{Name: b.name, Arguments: input})
		}
	}
	return nil
}

// kindOf reads the type of an error in a stream, which has no status of its own.
func kindOf(kind string) providers.Kind {
	switch kind {
	case "authentication_error", "permission_error":
		return providers.KindAuth
	case "timeout_error":
		return providers.KindTimeout
	case "invalid_request_error", "billing_error", "not_found_error", "request_too_large":
		return providers.KindBadRequest
	}
	return providers.KindUnavailable
}
