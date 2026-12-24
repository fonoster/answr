// Package providers has the interfaces of the services Answr calls outside, and the one error type they all return.
package providers

import (
	"context"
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
	Language   string
	Confidence float64
	StartMs    int
	EndMs      int
}

// Error is what every provider returns when it fails. A caller that cancels its own context gets the context's error.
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
