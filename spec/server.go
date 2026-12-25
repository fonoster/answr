package spec

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/fonoster/answr/internal/envref"
)

// Server is an answr.yaml, the configuration of `answr serve`. See server.md.
type Server struct {
	Listen  string            `json:"listen"`           // host:port
	APIKey  string            `json:"apiKey,omitzero"`  // as it is written, for secret.Resolve. "" when there is none
	Agents  Ordered[string]   `json:"agents"`           // the path of each bundle. A relative one starts at the directory of the file
	LLM     ServerLLM         `json:"llm"`              // Chat Completions
	Secrets map[string]string `json:"secrets,omitzero"` // as they are written, for secret.Names

	Providers map[string]Provider `json:"providers,omitzero"` // by the name that call.llm of an agent starts with
}

// Provider is how to reach the models of a provider. Type and BaseURL are only for one of your own.
type Provider struct {
	Type    string `json:"type,omitzero"` // "openai" is the only one
	BaseURL string `json:"baseUrl,omitzero"`
	APIKey  string `json:"apiKey,omitzero"` // as it is written, for secret.Resolve
}

// ServerLLM is the mode that speaks Chat Completions.
type ServerLLM struct {
	Enabled bool `json:"enabled"`
}

const defaultListen = "127.0.0.1:8080"

// What to do about a value that breaks the schema, where the words of the schema library don't say it.
const (
	listenAdvice = "write host:port, such as " + defaultListen
	speechAdvice = "Answr has no speech-to-speech yet. Leave this section out"
	unusedAdvice = "nothing uses this provider yet. Leave it out"
	ownAdvice    = "a provider of your own needs type: openai and a baseUrl"
	secretAdvice = "write a reference, such as ${NAME}, secret://env/NAME or secret://file/<path>, and not the secret itself"
)

// ParseServer reads an answr.yaml, in YAML or JSON. For an invalid one the error is Problems.
// lookup gives an environment variable. Secrets stay as they are written. No error shows a value of either.
func ParseServer(data []byte, lookup func(string) (string, bool)) (*Server, error) {
	data, err := toJSON(data)
	if err != nil {
		problems := syntaxProblem(err)
		problems[0].Message = quoted.ReplaceAllString(problems[0].Message, "$1…")
		return nil, problems
	}
	data, problems, err := fillIn(data, lookup)
	if err != nil {
		return nil, syntaxProblem(err)
	}
	if len(problems) > 0 {
		return nil, problems // the schema can't check values that aren't there
	}
	s, err := parse[Server](data, serverSchema)
	if err != nil {
		if problems, ok := errors.AsType[Problems](err); ok {
			advise(&problems[0])
		}
		return nil, err
	}
	s.Listen = cmp.Or(s.Listen, defaultListen)
	if problems := s.checkSecrets(); len(problems) > 0 {
		return nil, problems
	}
	return s, nil
}

// quoted finds what an error of the YAML library repeats of a value.
var quoted = regexp.MustCompile("(?s)(anchor |cannot decode !!\\w+ |invalid map key: ).*")

func advise(p *Problem) {
	switch {
	case p.Path == "/listen":
		p.Message = listenAdvice
	case p.Path == "/speechToSpeech":
		p.Message = speechAdvice
	case p.Path == "/providers/deepgram", p.Path == "/providers/elevenlabs":
		p.Message = unusedAdvice
	case slices.Contains(knownProviders, p.Path):
		if strings.Contains(p.Message, "baseUrl") {
			p.Message = strings.TrimPrefix(p.Path, "/providers/") + " has its own address. Give a server of yours another name"
		}
	case strings.HasPrefix(p.Path, "/providers/") && strings.Count(p.Path, "/") == 2 && strings.HasPrefix(p.Message, "missing"):
		p.Message = ownAdvice
	case isSecret(jsontext.Pointer(p.Path)):
		empty := strings.HasPrefix(p.Message, "got null") || strings.HasPrefix(p.Message, "minLength")
		p.Code, p.Message = CodeBadSecret, secretAdvice // such as a key of only digits
		if empty {
			p.Message = "it's empty: " + secretAdvice
		}
	}
}

var knownProviders = []string{"/providers/openai", "/providers/gemini", "/providers/groq"}

func isSecret(place jsontext.Pointer) bool {
	if parts := strings.Split(string(place), "/"); len(parts) >= 4 && parts[1] == "providers" && parts[3] == "apiKey" {
		return true
	}
	return strings.HasPrefix(string(place)+"/", "/apiKey/") || strings.HasPrefix(string(place), "/secrets/")
}

func (s *Server) checkSecrets() Problems {
	var problems Problems
	check := func(path, text string) {
		switch err := envref.CheckSecret(text); err {
		case nil:
		case envref.ErrNoReference:
			problems = append(problems, Problem{CodeBadSecret, path, secretAdvice})
		default:
			problems = append(problems, Problem{CodeBadSecret, path, err.Error()})
		}
	}
	if s.APIKey != "" {
		check("/apiKey", s.APIKey)
	}
	for _, name := range sortedKeys(s.Secrets) {
		check(pointer("secrets", name), s.Secrets[name])
	}
	for _, name := range sortedKeys(s.Providers) {
		if key := s.Providers[name].APIKey; key != "" {
			check(pointer("providers", name, "apiKey"), key)
		}
	}
	return problems
}

// fillIn puts the variables in the values of a JSON document, but not in its secrets.
func fillIn(data []byte, lookup func(string) (string, bool)) ([]byte, Problems, error) {
	var out bytes.Buffer
	var problems Problems
	dec, enc := jsontext.NewDecoder(bytes.NewReader(data)), jsontext.NewEncoder(&out)
	for {
		token, err := dec.ReadToken()
		if err == io.EOF {
			break
		} else if err != nil {
			return nil, nil, err
		}
		in, read := dec.StackIndex(dec.StackDepth())
		isKey := in == '{' && read%2 == 1
		place := dec.StackPointer()
		if token.Kind() != '"' || isKey || !envref.In(token.String()) || isSecret(place) {
			if err := enc.WriteToken(token); err != nil {
				return nil, nil, err
			}
			continue
		}
		text, missing := envref.Expand(token.String(), lookup)
		slices.Sort(missing)
		for _, name := range missing {
			problems = append(problems, Problem{CodeUnsetVariable, pointer(slices.Collect(place.Tokens())...), fmt.Sprintf(
				"the environment variable %s is unset or empty. Set it, or write ${%[1]s:-default}", name)})
		}
		if err := enc.WriteValue(typed(text)); err != nil {
			return nil, nil, err
		}
	}
	slices.SortStableFunc(problems, func(a, b Problem) int { return strings.Compare(a.Path, b.Path) })
	return out.Bytes(), problems, nil
}

// typed is the JSON of a text as if it had been written in the YAML: "true" is a boolean. What has no JSON, as a date or
// .nan, is text.
func typed(text string) jsontext.Value {
	n := yaml.Node{Kind: yaml.ScalarNode, Value: text}
	if tag := n.ShortTag(); text != "" && slices.Contains([]string{"!!bool", "!!int", "!!float", "!!null"}, tag) {
		var v any
		if n.Decode(&v) == nil {
			if data, err := json.Marshal(v); err == nil {
				return data
			}
		}
	}
	data, _ := jsontext.AppendQuote(nil, strings.ToValidUTF8(text, "\uFFFD")) // the text is valid now
	return data
}
