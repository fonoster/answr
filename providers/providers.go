// Package providers has the interfaces of the services Answr calls outside, and the one error type they all return.
package providers

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"io"
)

// TTS turns text into speech.
type TTS interface {
	// Speak returns the audio as PCM, 16-bit little-endian mono. ctx covers the reading too.
	Speak(ctx context.Context, s Speech) (pcm io.ReadCloser, err error)
}

// Speech is what to say and with which voice.
type Speech struct {
	Text, Voice, Language string
	Rate                  int // samples per second
}

// STT turns speech into text.
type STT interface {
	// Listen opens a stream. ctx covers all of it: when ctx ends, so does the stream.
	Listen(ctx context.Context, l Listen) (Stream, error)
}

// Listen is how to hear a caller.
type Listen struct {
	Model, Language string
	Rate            int // samples per second
}

// Stream is one caller being heard. The audio is PCM, 16-bit little-endian mono.
type Stream interface {
	Write(pcm []byte) error
	Finalize() error                // ask for the text of what was heard so far
	Transcripts() <-chan Transcript // closed when the stream ends
	Err() error                     // why it ended, nil after Close
	Close() error                   // transcripts nobody received yet are lost
}

// Transcript is a piece of what the caller said. The times count from the start of the audio.
type Transcript struct {
	Text       string
	Final      bool
	Ended      bool // the caller seems to be done, from how they sound. They may still go on, unless it is Final
	Language   string
	Confidence float64
	StartMs    int
	EndMs      int
	HeardMs    int    // how much of the audio the recognizer had heard by then, silence too. 0 when it doesn't say
	Words      []Word // nil when the recognizer gives none
}

// Word is a word of a transcript. Both times are 0 when the recognizer gives none.
type Word struct {
	Text           string
	Confidence     float64
	StartMs, EndMs int
}

// LLM writes what comes next in a conversation, or asks for tools.
type LLM interface {
	Complete(ctx context.Context, r Request) (Completion, error)
}

// Request is what to ask an LLM.
type Request struct {
	System    string // "" sends none
	Messages  []Message
	Tools     []Tool
	MaxTokens int // required. Includes what the model spends thinking
}

// Message is what the user said, or the assistant.
type Message struct {
	Assistant bool
	Text      string
}

// Tool is something the LLM can ask for.
type Tool struct {
	Name, Description string
	Parameters        map[string]any // JSON Schema
}

// Completion is the answer of an LLM: words, tool calls or both.
type Completion struct {
	Text  string
	Calls []ToolCall
	Usage Usage // also set when Complete fails after an answer
}

// ToolCall is a tool that the LLM asks for.
type ToolCall struct {
	Name      string
	Arguments jsontext.Value // a JSON object
}

// Usage is what a completion used.
type Usage struct{ InputTokens, OutputTokens int }

// Error is what every provider returns when it fails. A caller that cancels its own context gets the context's error.
//
// Provider, Kind, Status and RequestID are safe to log. Message is not, and so neither is the text of the error: a provider
// can repeat there what a caller said.
type Error struct {
	Provider  string // "llm", "tts", "stt", or a catalog provider such as "anthropic"
	Kind      Kind
	Status    int // HTTP status, 0 when there was none
	RequestID string
	Message   string // from the provider. Always "" for KindAuth, since some repeat the key
}

// Kind is what went wrong.
type Kind string

// The first three are Fonoster's words.
const (
	KindUnavailable Kind = "provider_unavailable"
	KindTimeout     Kind = "provider_timeout"
	KindBadRequest  Kind = "bad_request"
	KindAuth        Kind = "auth"
	KindRefused     Kind = "refused"    // the model declined
	KindIncomplete  Kind = "incomplete" // it ran out of tokens, or stopped for a reason we don't know
	KindBadAnswer   Kind = "bad_answer" // not what the API promises
)

func (e *Error) Error() string {
	text := e.Provider + ": " + string(e.Kind)
	if e.Status != 0 {
		text += fmt.Sprintf(" (HTTP %d)", e.Status)
	}
	if e.Message != "" {
		text += ": " + e.Message
	}
	if e.RequestID != "" {
		text += " [request " + e.RequestID + "]"
	}
	return text
}
