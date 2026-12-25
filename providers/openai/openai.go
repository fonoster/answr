// Package openai asks an LLM over OpenAI's Chat Completions, which Gemini, Groq and many other servers speak too.
package openai

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/secret"
)

const (
	openAI    = "openai"
	maxAnswer = 1 << 20
)

var addresses = map[string]string{
	openAI:   "https://api.openai.com/v1",
	"gemini": "https://generativelanguage.googleapis.com/v1beta/openai",
	"groq":   "https://api.groq.com/openai/v1",
}

// Config is which model to ask, and where.
type Config struct {
	Provider string // for errors: "openai", "gemini", "groq", or a name of one's own
	Model    string
	BaseURL  string       // "" is the address of those three. Required for any other
	Key      secret.Value // may be empty, for a server of one's own
}

// Client is a providers.LLM. Many requests can run at once.
type Client struct {
	provider, model, url string
	key                  secret.Value
	http                 *http.Client
}

var _ providers.LLM = (*Client)(nil)

// New makes no request. Its errors don't repeat the BaseURL, which may hold a key by mistake.
func New(c Config) (*Client, error) {
	base := cmp.Or(c.BaseURL, addresses[c.Provider])
	if base == "" {
		return nil, fmt.Errorf("provider %q: the base URL is missing", c.Provider)
	}
	u, err := url.Parse(base)
	switch {
	case c.Model == "":
		return nil, fmt.Errorf("provider %q: the model is missing", c.Provider)
	case err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "":
		return nil, fmt.Errorf("provider %q: the base URL must be an absolute http or https one", c.Provider)
	case u.User != nil || u.RawQuery != "":
		return nil, fmt.Errorf("provider %q: the base URL can't have a user or a query", c.Provider)
	}
	return &Client{
		provider: c.Provider, model: c.Model, url: u.JoinPath("chat/completions").String(), key: c.Key,
		http: &http.Client{
			Transport:     http.DefaultTransport.(*http.Transport).Clone(),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

type request struct {
	Model               string    `json:"model"`
	MaxCompletionTokens int       `json:"max_completion_tokens"`
	ReasoningEffort     string    `json:"reasoning_effort,omitzero"`
	Messages            []message `json:"messages"`
	Tools               []tool    `json:"tools,omitempty"`
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type tool struct {
	Type     string   `json:"type"`
	Function function `json:"function"`
}

type function struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type completion struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content   string `json:"content"`
			Refusal   string `json:"refusal"`
			ToolCalls []struct {
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

func (c *Client) wire(r providers.Request) request {
	out := request{Model: c.model, MaxCompletionTokens: r.MaxTokens, Messages: []message{}}
	if r.System != "" {
		out.Messages = append(out.Messages, message{"system", r.System})
	}
	for _, m := range r.Messages {
		role := "user"
		if m.Assistant {
			role = "assistant"
		}
		out.Messages = append(out.Messages, message{role, m.Text})
	}
	for _, t := range r.Tools {
		out.Tools = append(out.Tools, tool{"function", function(t)})
	}
	if c.provider == openAI && len(r.Tools) > 0 {
		out.ReasoningEffort = "none" // its models from GPT-5.4 on take no tools here otherwise
	}
	return out
}

// Complete makes one request, and never tries again.
func (c *Client) Complete(ctx context.Context, r providers.Request) (providers.Completion, error) {
	body, err := json.Marshal(c.wire(r), json.Deterministic(true))
	if err != nil {
		return providers.Completion{}, fmt.Errorf("%s: writing the request: %w", c.provider, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return providers.Completion{}, fmt.Errorf("%s: %w", c.provider, err)
	}
	req.GetBody = nil // with it, the transport could send the request again by itself
	req.Header.Set("Content-Type", "application/json")
	if key := c.key.Reveal(); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return providers.Completion{}, c.unanswered(ctx, err)
	}
	defer resp.Body.Close()
	fail := &providers.Error{Provider: c.provider, Status: resp.StatusCode, RequestID: c.hideKey(resp.Header.Get("X-Request-Id"))}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return providers.Completion{}, c.unanswered(ctx, err)
	}
	if resp.StatusCode != http.StatusOK {
		fail.Kind = kindOf(resp.StatusCode)
		fail.Message = c.messageOf(fail.Kind, data)
		return providers.Completion{}, fail
	}
	out, kind, why := read(data)
	if kind != "" {
		fail.Kind, fail.Message = kind, why
		return providers.Completion{Usage: out.Usage}, fail
	}
	return out, nil
}

// unanswered is the error of a request with no whole answer.
func (c *Client) unanswered(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	kind := providers.KindUnavailable
	if e, ok := errors.AsType[net.Error](err); ok && e.Timeout() {
		kind = providers.KindTimeout
	}
	if e, ok := errors.AsType[*url.Error](err); ok {
		err = e.Err // the rest is the address
	}
	return &providers.Error{Provider: c.provider, Kind: kind, Message: c.hideKey(err.Error())}
}

func kindOf(status int) providers.Kind {
	switch {
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return providers.KindAuth
	case status == http.StatusRequestTimeout, status == http.StatusGatewayTimeout:
		return providers.KindTimeout
	case status == http.StatusTooManyRequests, status == 498, status >= 500: // 498 is Groq's "no capacity"
		return providers.KindUnavailable
	case status >= 400:
		return providers.KindBadRequest
	}
	return providers.KindBadAnswer
}

// messageOf is what a provider says about an error.
func (c *Client) messageOf(kind providers.Kind, data []byte) string {
	switch kind {
	case providers.KindAuth:
		return ""
	case providers.KindBadAnswer:
		return "a status that the API doesn't have"
	}
	type failure struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	var body failure
	if json.Unmarshal(data, &body) != nil {
		var list []failure // Gemini is reported to send one
		if json.Unmarshal(data, &list) != nil || len(list) == 0 {
			return ""
		}
		body = list[0]
	}
	return c.hideKey(body.Error.Message)
}

func (c *Client) hideKey(text string) string {
	if key := c.key.Reveal(); key != "" {
		return strings.ReplaceAll(text, key, fmt.Sprint(c.key))
	}
	return text
}

// read reads a 200. When it isn't an answer it says why, in words that are never the model's.
func read(data []byte) (out providers.Completion, kind providers.Kind, why string) {
	if len(data) > maxAnswer {
		return out, providers.KindBadAnswer, "the answer is over 1 MiB"
	}
	var body completion
	if json.Unmarshal(data, &body) != nil {
		return out, providers.KindBadAnswer, "the answer isn't a chat completion"
	}
	out.Usage = providers.Usage{InputTokens: body.Usage.PromptTokens, OutputTokens: body.Usage.CompletionTokens}
	if len(body.Choices) == 0 {
		return out, providers.KindBadAnswer, "the answer has no choice"
	}
	choice := body.Choices[0]
	switch choice.FinishReason {
	case "stop", "tool_calls":
	case "content_filter":
		return out, providers.KindRefused, "a filter stopped the answer"
	case "length":
		return out, providers.KindIncomplete, "the model ran out of tokens"
	default:
		return out, providers.KindIncomplete, "the model stopped for a reason we don't know"
	}
	if choice.Message.Refusal != "" {
		return out, providers.KindRefused, "the model declined"
	}
	out.Text = choice.Message.Content
	for _, call := range choice.Message.ToolCalls {
		if call.Function.Name == "" {
			return out, providers.KindBadAnswer, "a tool call has no name"
		}
		arguments := jsontext.Value(call.Function.Arguments)
		if arguments.Kind() != '{' || !arguments.IsValid() {
			return out, providers.KindBadAnswer, "the arguments of a tool call aren't a JSON object"
		}
		out.Calls = append(out.Calls, providers.ToolCall{Name: call.Function.Name, Arguments: arguments})
	}
	return out, "", ""
}
