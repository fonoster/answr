package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/fonoster/answr/providers/openai"
	"github.com/fonoster/answr/providers/secret"
	"github.com/fonoster/answr/spec"
)

// keyNames are the variables with the keys when there is no file.
var keyNames = map[string]string{"openai": "OPENAI_API_KEY", "gemini": "GEMINI_API_KEY", "groq": "GROQ_API_KEY"}

// connect gives each agent the live LLM that its bundle asks for. It makes no request.
func (s *serving) connect() error {
	if s.file == "" {
		return s.connectFromEnv()
	}
	keys := map[string]secret.Value{}
	for _, name := range slices.Sorted(maps.Keys(s.providers)) {
		p := s.providers[name]
		if p.APIKey == "" {
			continue
		}
		key, err := resolveKey(p.APIKey)
		if err != nil {
			err = fmt.Errorf("%s: /providers/%s/apiKey: %w", s.file, name, err)
			if i := slices.IndexFunc(s.agents, func(a served) bool { return a.bundle.Live != nil && providerOf(a.bundle.Live) == name }); i >= 0 {
				err = fmt.Errorf("%w. The agent %q needs it", err, s.agents[i].name)
			}
			return err
		}
		keys[name] = key
	}
	for i := range s.agents {
		a := &s.agents[i]
		if a.bundle.Live == nil {
			continue
		}
		name := providerOf(a.bundle.Live)
		p, ok := s.providers[name]
		if !ok {
			with := "type: openai and a baseUrl"
			if keyNames[name] != "" {
				with = "its apiKey"
			}
			return fmt.Errorf("agent %q asks %s, and %s has no provider %q. Add providers.%s with %s",
				a.name, a.bundle.Live.LLM, s.file, name, name, with)
		}
		if err := a.ask(openai.Config{BaseURL: p.BaseURL, Key: keys[name]}); err != nil {
			return fmt.Errorf("%s: /providers/%s: %w", s.file, name, err)
		}
	}
	return nil
}

func (s *serving) connectFromEnv() error {
	for i := range s.agents {
		a := &s.agents[i]
		if a.bundle.Live == nil {
			continue
		}
		name := providerOf(a.bundle.Live)
		variable, known := keyNames[name]
		switch {
		case !known:
			a.missing = "write answr.yaml with providers." + name + " to use it"
			continue
		case os.Getenv(variable) == "":
			a.missing = "set " + variable + " to use it"
			continue
		}
		key, err := resolveKey("${" + variable + "}")
		if err != nil {
			return err
		}
		if err := a.ask(openai.Config{Key: key}); err != nil {
			return err
		}
	}
	return nil
}

// ask connects an agent to the model of its bundle.
func (a *served) ask(c openai.Config) error {
	c.Provider, c.Model, _ = strings.Cut(a.bundle.Live.LLM, "/")
	client, err := openai.New(c)
	if err != nil {
		return err
	}
	a.llm = client
	return nil
}

func providerOf(l *spec.Live) string {
	name, _, _ := strings.Cut(l.LLM, "/")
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
