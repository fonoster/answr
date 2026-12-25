// Package secret reads secrets from where a reference points, and keeps them out of logs.
package secret

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/fonoster/answr/internal/envref"
	"github.com/fonoster/answr/internal/limit"
)

// Scheme starts a reference to a secret by its name, as an agent file has it.
const Scheme = envref.Scheme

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

// Resolve reads the secret that a text of answr.yaml refers to: "Bearer ${NAME}", secret://env/NAME or
// secret://file/<path>, as in Routr and Roomr. One line break at the end of a file is dropped.
// A variable may hold a secret:// reference too. What a reference gives is never followed, so there are no loops.
func Resolve(text string) (Value, error) {
	if err := envref.CheckSecret(text); err != nil {
		return Value{}, err
	}
	out, missing := envref.Expand(text, os.LookupEnv)
	if len(missing) > 0 {
		return Value{}, fmt.Errorf("${%s}: unset or empty", missing[0])
	}
	if strings.HasPrefix(out, Scheme) {
		if !envref.IsSecret(out) {
			return Value{}, fmt.Errorf("%s: %w", text, envref.ErrNoReference)
		}
		kind, target, _ := strings.Cut(strings.TrimPrefix(out, Scheme), "/")
		switch kind {
		case "env":
			out = os.Getenv(target)
		case "file":
			path := "/" + target
			if filepath.VolumeName(target) != "" { // C:/run/key, on Windows
				path = target
			}
			data, err := readFile(path)
			if err != nil {
				if e, ok := errors.AsType[*fs.PathError](err); ok {
					err = e.Err // the path may come from a variable
				}
				return Value{}, fmt.Errorf("%s: %w", text, err)
			}
			out = strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
		default:
			return Value{}, fmt.Errorf("%s: not supported yet", text)
		}
	}
	if out == "" {
		return Value{}, fmt.Errorf("%s: unset or empty", text)
	}
	return Value{func() string { return out }}, nil
}

const maxFile = 1 << 20

// readFile refuses what may never end, such as /dev/zero or a pipe that nobody writes to.
func readFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("it isn't a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return limit.Read(f, "the file", maxFile)
}

// ErrNoName is why a secret://name can't be read.
var ErrNoName = errors.New("no secret has this name")

// Names is what each secret://name points to, such as {"clinic": "Bearer ${CLINIC_TOKEN}"}.
type Names map[string]string

// Resolve reads the secret of a secret://name reference.
func (n Names) Resolve(ref string) (Value, error) {
	name, ok := strings.CutPrefix(ref, Scheme)
	if !ok || name == "" {
		return Value{}, errors.New("use " + Scheme + "name")
	}
	target, ok := n[name]
	if !ok {
		return Value{}, fmt.Errorf("secret %q: %w", name, ErrNoName)
	}
	v, err := Resolve(target)
	if err != nil {
		return Value{}, fmt.Errorf("secret %q: %w", name, err)
	}
	return v, nil
}
