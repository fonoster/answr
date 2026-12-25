package main

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/fonoster/answr/providers/anthropic"
	"github.com/fonoster/answr/providers/openai"
	"github.com/fonoster/answr/providers/secret"
)

// compilesOnly is the provider that no bundle can ask for during a call.
const compilesOnly = "anthropic"

// keyNames are the variables with the keys when there is no file.
var keyNames = map[string]string{
	"openai": "OPENAI_API_KEY", "gemini": "GEMINI_API_KEY", "groq": "GROQ_API_KEY", compilesOnly: "ANTHROPIC_API_KEY",
	"deepgram": "DEEPGRAM_API_KEY", "elevenlabs": "ELEVENLABS_API_KEY",
}

// connect gives each agent the live LLM, the recognizer and the voice that its bundle asks for. It makes no request.
func (s *serving) connect() error {
	var err error
	if s.file != "" {
		if s.keys, err = s.fileKeys(); err != nil {
			return err
		}
	}
	for i := range s.agents {
		a := &s.agents[i]
		if a.bundle.Live != nil {
			var p provider
			if p, a.missing, err = s.find(a, a.bundle.Live.LLM); err != nil {
				return err
			}
			if a.missing == "" {
				if err := s.ask(a, p); err != nil {
					return s.wrong(providerOf(a.bundle.Live.LLM), err)
				}
			}
		}
		if a.bundle.Speech != nil {
			if err := s.connectSpeech(a); err != nil {
				return err
			}
		}
	}
	return nil
}

// provider is how to reach one. The address is "" for a provider that Answr knows.
type provider struct {
	address string
	key     secret.Value
}

func (s *serving) wrong(name string, err error) error {
	if s.file == "" {
		return err
	}
	return fmt.Errorf("%s: /providers/%s: %w", s.file, name, err)
}

// fileKeys reads the key of each provider of the file.
func (s *serving) fileKeys() (map[string]secret.Value, error) {
	keys := map[string]secret.Value{}
	for _, name := range slices.Sorted(maps.Keys(s.providers)) {
		p := s.providers[name]
		unused := name == compilesOnly && !slices.ContainsFunc(s.agents, func(a served) bool { return a.needs(name) })
		if p.APIKey == "" || unused {
			continue
		}
		key, err := resolveKey(p.APIKey)
		if err != nil {
			err = fmt.Errorf("%s: /providers/%s/apiKey: %w", s.file, name, err)
			if i := slices.IndexFunc(s.agents, func(a served) bool { return a.needs(name) }); i >= 0 {
				err = fmt.Errorf("%w. The agent %q needs it", err, s.agents[i].name)
			}
			return nil, err
		}
		keys[name] = key
	}
	return keys, nil
}

func (a served) needs(name string) bool {
	live, speech := a.bundle.Live, a.bundle.Speech
	return live != nil && providerOf(live.LLM) == name ||
		speech != nil && (providerOf(speech.STT) == name || providerOf(speech.Voice) == name)
}

// find gives the provider of a model. With a file, one that isn't there is an error. Without one, missing says what to do.
func (s *serving) find(a *served, model string) (_ provider, missing string, _ error) {
	name := providerOf(model)
	variable, known := keyNames[name]
	if s.file != "" {
		p, ok := s.providers[name]
		if !ok {
			with := "type: openai and a baseUrl"
			if known {
				with = "its apiKey"
			}
			return provider{}, "", fmt.Errorf("agent %q asks %s, and %s has no provider %q. Add providers.%s with %s",
				a.name, model, s.file, name, name, with)
		}
		return provider{p.BaseURL, s.keys[name]}, "", nil
	}
	switch {
	case !known:
		return provider{}, "write answr.yaml with providers." + name + " to use it", nil
	case os.Getenv(variable) == "":
		return provider{}, "set " + variable + " to use it", nil
	}
	key, err := resolveKey("${" + variable + "}")
	return provider{key: key}, "", err
}

// ask connects an agent to the model of its bundle.
func (s *serving) ask(a *served, p provider) (err error) {
	name, model, _ := strings.Cut(a.bundle.Live.LLM, "/")
	address := cmp.Or(p.address, s.addresses[name])
	if name == compilesOnly {
		a.llm, err = anthropic.New(anthropic.Config{Model: model, BaseURL: address, Key: p.key})
	} else {
		a.llm, err = openai.New(openai.Config{Provider: name, Model: model, BaseURL: address, Key: p.key})
	}
	return err
}

func providerOf(model string) string {
	name, _, _ := strings.Cut(model, "/")
	return name
}

// resolveKey reads a key that goes in a header.
func resolveKey(text string) (secret.Value, error) {
	key, err := secret.Resolve(text)
	if err == nil && strings.ContainsAny(key.Reveal(), "\r\n") {
		return secret.Value{}, errors.New("the key has a line break inside, so it can't be sent")
	}
	return key, err
}

// offTheMap says what each agent has for the turns that its graph can't answer.
func (s *serving) offTheMap() string {
	var has, missing []string
	asks := false
	for _, a := range s.agents {
		switch {
		case a.llm != nil:
			asks = true
			has = append(has, a.name+" asks "+a.bundle.Live.LLM)
		default:
			has = append(has, a.name+" has backup lines only")
		}
		if a.missing != "" {
			missing = append(missing, fmt.Sprintf(". %s wants %s: %s", a.name, a.bundle.Live.LLM, a.missing))
		}
	}
	if !asks {
		has = []string{"backup lines only"}
	}
	return strings.Join(has, ", ") + strings.Join(missing, "")
}
