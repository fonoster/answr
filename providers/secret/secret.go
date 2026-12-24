// Package secret reads secrets from where a reference points, and keeps them out of logs.
package secret

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
)

// Scheme starts a reference to a secret by its name, as an agent file has it.
const Scheme = "secret://"

const hidden = "[secret]"

// Value is a secret. Printing it, logging it or writing it as JSON gives "[secret]".
type Value struct {
	// A function, because fmt calls no method of a Value in an unexported field. Of a function it prints the address.
	reveal func() string
}

// Reveal is the only way to read the secret. It is "" for the zero Value.
func (v Value) Reveal() string {
	if v.reveal == nil {
		return ""
	}
	return v.reveal()
}

// Format hides the secret from fmt, whatever the verb.
func (Value) Format(f fmt.State, _ rune) { io.WriteString(f, hidden) }

// MarshalText hides the secret from JSON and slog.
func (Value) MarshalText() ([]byte, error) { return []byte(hidden), nil }

// It doesn't say what it got, which may be a key pasted by mistake.
var errNotReference = errors.New("use env://NAME or file:///path")

// Resolve reads the secret of an env://NAME or file:///path reference. One line break at the end of a file is dropped.
func Resolve(ref string) (Value, error) {
	var text string
	if name, ok := strings.CutPrefix(ref, "env://"); ok && name != "" {
		text = os.Getenv(name)
	} else if path, ok := strings.CutPrefix(ref, "file://"); ok && strings.HasPrefix(path, "/") {
		data, err := os.ReadFile(path)
		if err != nil {
			if e, ok := errors.AsType[*fs.PathError](err); ok {
				err = e.Err // the reference has the path already
			}
			return Value{}, fmt.Errorf("%s: %w", ref, err)
		}
		text = strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	} else if strings.HasPrefix(ref, "k8s://") {
		return Value{}, fmt.Errorf("%s: not supported yet", ref)
	} else {
		return Value{}, errNotReference
	}
	if text == "" {
		return Value{}, fmt.Errorf("%s: missing or empty", ref)
	}
	return Value{func() string { return text }}, nil
}

// Names is what each secret://name points to, such as {"clinic": "env://CLINIC_TOKEN"}.
type Names map[string]string

// Resolve reads the secret of a secret://name reference.
func (n Names) Resolve(ref string) (Value, error) {
	name, ok := strings.CutPrefix(ref, Scheme)
	if !ok || name == "" {
		return Value{}, errors.New("use " + Scheme + "name")
	}
	target, ok := n[name]
	if !ok {
		return Value{}, fmt.Errorf("secret %q: no secret has this name", name)
	}
	v, err := Resolve(target)
	if err != nil {
		return Value{}, fmt.Errorf("secret %q: %w", name, err)
	}
	return v, nil
}
