package spec

import (
	"slices"
	"strings"
	"testing"
)

func TestServerErrors(t *testing.T) {
	const hidden = "hush"
	env := lookup(map[string]string{"HUSH": hidden, "LIST": "[" + hidden + "]", "EMPTY": ""})
	const agents = "agents: { a: a.answr }\n"
	const reference = "write a reference, such as ${NAME}, secret://env/NAME or secret://file/<path>, and not the secret itself"
	const address = "write host:port, such as 127.0.0.1:26797 (schema)"
	for text, want := range map[string]string{
		"agent: { a: a.answr }":                      "document: additional properties 'agent' not allowed (schema)",
		agents + "speechToSpeech: { enabled: true }": "/speechToSpeech: an agent with call.stt and call.voice takes audio without it. Leave this section out (schema)",
		"llm: { enabled: true }":                     "document: missing property 'agents' (schema)",
		"agents: {}":                                 "/agents: minProperties: got 0, want 1 (schema)",
		agents + "listen: \"127.0.0.1:${PORT}\"":     "/listen: the environment variable PORT is unset or empty. Set it, or write ${PORT:-default} (unset_variable)",
		agents + "listen: \"127.0.0.1:${EMPTY}\"":    "/listen: the environment variable EMPTY is unset or empty. Set it, or write ${EMPTY:-default} (unset_variable)",
		agents + "apiKey: hush":                      "/apiKey: " + reference + " (bad_secret)",
		agents + "secrets: { clinic: Bearer hush }":  "/secrets/clinic: " + reference + " (bad_secret)",
		agents + "secrets: { clinic: \"\" }":         "/secrets/clinic: it's empty: " + reference + " (bad_secret)",
		agents + "apiKey:":                           "/apiKey: it's empty: " + reference + " (bad_secret)",
		agents + "apiKey: 12345":                     "/apiKey: " + reference + " (bad_secret)",
		agents + "apiKey: \"${KEY:-hush}\"":          "/apiKey: a secret can't have a default (bad_secret)",
		agents + "listen: 8080":                      "/listen: " + address,
		agents + "listen: localhost:65536":           "/listen: " + address,
		agents + "listen: :8080":                     "/listen: " + address,
		agents + "listen: \"${HUSH}\"":               "/listen: " + address,

		// What the libraries say about a value, without the value.
		agents + "llm: { enabled: \"${HUSH}\" }": "/llm/enabled: got string, want boolean (schema)",
		agents + "llm: \"${LIST}\"":              "/llm: got string, want object (schema)",
		agents + "apiKey: *hush":                 "document: yaml: unknown anchor … (syntax)",
		agents + "apiKey: !!int hush":            "document: yaml: cannot decode !!str … (syntax)",
		agents + "apiKey: !!int \"a\\nhush\"":    "document: yaml: cannot decode !!str … (syntax)",
		agents + "apiKey: {{ hush }}":            "document: yaml: invalid map key: … (syntax)",
	} {
		_, err := ParseServer([]byte(text), env)
		if err == nil || err.Error() != want {
			t.Errorf("%s\n got %v\nwant %s", text, err, want)
		} else if strings.Contains(err.Error(), hidden) {
			t.Errorf("%s\nthe error has the value: %v", text, err)
		}
	}
}

func TestServerPorts(t *testing.T) {
	for _, port := range []string{"0", "8080", "59999", "64999", "65499", "65529", "65535"} {
		if _, err := ParseServer([]byte("agents: { a: a.answr }\nlisten: localhost:"+port), lookup(nil)); err != nil {
			t.Errorf("%s: %v", port, err)
		}
	}
}

func TestServerKeepsTheOrderOfItsAgents(t *testing.T) {
	s, err := ParseServer([]byte("agents: { front: f.answr, back: \"${B:-b}.answr\", all: a.answr }"), lookup(nil))
	if err != nil {
		t.Fatal(err)
	}
	if want := (Ordered[string]{{"front", "f.answr"}, {"back", "b.answr"}, {"all", "a.answr"}}); !slices.Equal(s.Agents, want) {
		t.Errorf("got %v", s.Agents)
	}
}

// A secret can be the target of an alias. Filling in the alias must leave the secret as it is written.
func TestServerAliasOfASecret(t *testing.T) {
	s, err := ParseServer([]byte("secrets: { a: &a \"${HOST}\" }\nagents: { a: *a }"), lookup(map[string]string{"HOST": "x"}))
	if err != nil {
		t.Fatal(err)
	}
	if path, _ := s.Agents.Get("a"); path != "x" || s.Secrets["a"] != "${HOST}" {
		t.Errorf("got %+v", s)
	}
}
