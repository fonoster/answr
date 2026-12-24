package fake

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/spec"
)

// Tools is a server with every tool, at /tools/{tool}.
type Tools struct {
	scripted[Rule]
	url string
}

// Rule is what a tool answers when every one of Arguments has that value in the request. The answer is either Outcome
// with Fields, or Status with Body or Text, and Headers.
type Rule struct {
	Tool      string            `json:"tool"`
	Arguments map[string]any    `json:"arguments,omitzero"`
	Outcome   string            `json:"outcome,omitzero"`
	Fields    map[string]any    `json:"fields,omitzero"`
	Status    int               `json:"status,omitzero"`
	Body      jsontext.Value    `json:"body,omitzero"` // any JSON
	Text      string            `json:"text,omitzero"` // sent as it is
	Headers   map[string]string `json:"headers,omitzero"`
}

func (r Rule) check() error {
	switch {
	case r.Tool == "":
		return errors.New("a rule needs a tool")
	case (r.Outcome == "") == (r.Status == 0):
		return errors.New("a rule has either outcome or status")
	case r.Outcome != "" && (r.Body != nil || r.Text != "" || r.Headers != nil):
		return errors.New("body, text and headers go with status")
	case r.Status != 0 && r.Fields != nil:
		return errors.New("fields go with outcome")
	case r.Body != nil && r.Text != "":
		return errors.New("a rule has either body or text")
	case r.Status != 0 && (r.Status < 200 || r.Status > 599):
		return fmt.Errorf("status can't be %d", r.Status)
	}
	return nil
}

// LoadRules reads a JSON list of rules, such as examples/dental/fake-tools.json.
func LoadRules(data []byte) ([]Rule, error) {
	var rules []Rule
	err := decode(data, &rules)
	if err == nil {
		err = checkAll(rules)
	}
	if err != nil {
		return nil, fmt.Errorf("load the rules of the fake tools: %w", err)
	}
	return rules, nil
}

// URL is the root of the server.
func (t *Tools) URL() string { return t.url }

// HTTP is how the engine calls a tool here, for a tool of a graph that has no http of its own.
func (t *Tools) HTTP(tool string) *spec.HTTP {
	return &spec.HTTP{Method: http.MethodPost, URL: t.url + "/tools/" + tool, TimeoutMs: 5000}
}

// ServeHTTP answers one request.
func (t *Tools) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, code, message string) {
		writeJSON(w, status, errorBody(code, message))
	}
	body, ok := t.arriveHTTP(w, r, fail)
	if !ok {
		return
	}
	tool, ok := strings.CutPrefix(r.URL.Path, "/tools/")
	if !ok {
		fail(http.StatusNotFound, codeNotFound, "use /tools/{tool}")
		return
	}
	var arguments map[string]any
	inQuery := r.Method == http.MethodGet || r.Method == http.MethodDelete
	if inQuery {
		arguments = map[string]any{}
		for name, values := range r.URL.Query() {
			arguments[name] = values[0]
		}
	} else if len(body) > 0 {
		if err := json.Unmarshal(body, &arguments); err != nil {
			fail(http.StatusBadRequest, string(providers.KindBadRequest), "the body is not a JSON object")
			return
		}
	}
	rule, ok := t.find(tool, arguments, inQuery)
	if !ok {
		fail(http.StatusNotFound, "no_rule", fmt.Sprintf("no rule of %q fits these arguments", tool))
		return
	}
	rule.answer(w)
}

func (t *Tools) find(tool string, arguments map[string]any, asTexts bool) (Rule, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, rule := range t.behavior.Script {
		if rule.Tool == tool && rule.fits(arguments, asTexts) {
			return rule, true
		}
	}
	return Rule{}, false
}

func (r Rule) fits(arguments map[string]any, asTexts bool) bool {
	for name, want := range r.Arguments {
		got, ok := arguments[name]
		if asTexts {
			want = asText(want)
		}
		if !ok || !reflect.DeepEqual(got, want) {
			return false
		}
	}
	return true
}

func (r Rule) answer(w http.ResponseWriter) {
	if r.Outcome != "" {
		writeJSON(w, http.StatusOK, struct {
			Outcome string         `json:"outcome"`
			Fields  map[string]any `json:"fields"`
		}{r.Outcome, r.Fields})
		return
	}
	body := []byte(r.Text)
	if r.Body != nil {
		w.Header().Set("Content-Type", "application/json")
		body = r.Body
	}
	for name, value := range r.Headers {
		w.Header().Set(name, value)
	}
	w.WriteHeader(r.Status)
	w.Write(body)
}

// asText is a value as a query has it: a string as it is, anything else as JSON.
func asText(v any) string {
	if text, ok := v.(string); ok {
		return text
	}
	data, _ := json.Marshal(v, json.Deterministic(true)) // v came from JSON
	return string(data)
}
