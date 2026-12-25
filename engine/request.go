package engine

import (
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/fonoster/answr/providers/tools"
)

const (
	maxSession = 200 // characters

	sessionHeader = "Answr-Session"
	sessionKey    = "answr_session" // in metadata

	user      = "user"
	assistant = "assistant"
)

// request is what Answr uses of a request.
type request struct {
	model        string
	session      string
	messages     []message // of the user and the assistant
	stream       bool
	includeUsage bool
	ignored      []string // names of fields
}

type message struct{ role, text string }

// sentence is the last message, when it is from the user.
func (r *request) sentence() (text string, said bool) {
	if len(r.messages) == 0 || r.messages[len(r.messages)-1].role != user {
		return "", false
	}
	return r.messages[len(r.messages)-1].text, true
}

// sentences is how many messages are from the user.
func (r *request) sentences() int {
	n := 0
	for _, m := range r.messages {
		if m.role == user {
			n++
		}
	}
	return n
}

// digest tells whether two requests have the same messages.
func (r *request) digest() [sha256.Size]byte {
	h := sha256.New()
	for _, m := range r.messages {
		fmt.Fprintf(h, "%s %d %s", m.role, len(m.text), m.text)
	}
	return [sha256.Size]byte(h.Sum(nil))
}

type object = map[string]jsontext.Value

// parse reads a request. No error repeats a value of it, since a value can be what the caller said.
// there says which agents there are, for a request that names none.
func parse(header http.Header, body []byte, there string) (*request, *failure) {
	var fields object
	if json.Unmarshal(body, &fields) != nil {
		return nil, badRequest("the body must be one JSON object")
	}
	maps.DeleteFunc(fields, func(_ string, v jsontext.Value) bool { return v.Kind() == 'n' })

	var r request
	var list []struct {
		Role    string         `json:"role"`
		Content jsontext.Value `json:"content"`
	}
	var options, metadata object
	for _, f := range []struct {
		name string
		to   any
		want string
	}{
		{"model", &r.model, "a string"},
		{"messages", &list, "a list of objects with a role and a content"},
		{"stream", &r.stream, "true or false"},
		{"stream_options", &options, "an object"},
		{"metadata", &metadata, "an object"},
	} {
		if v, ok := fields[f.name]; ok && json.Unmarshal(v, f.to) != nil {
			return nil, badField(f.name, "must be "+f.want)
		}
	}
	if r.model == "" {
		return nil, badField("model", "must be the name of an agent. "+there)
	}
	if _, ok := fields["messages"]; !ok {
		return nil, badField("messages", "is missing")
	}
	if v, ok := options["include_usage"]; ok && json.Unmarshal(v, &r.includeUsage) != nil {
		return nil, badField("stream_options.include_usage", "must be true or false")
	}

	var other string // the last message of the user has a part that isn't text
	for i, m := range list {
		at := fmt.Sprintf("messages[%d]", i)
		switch m.Role {
		case user, assistant:
			text, part, ok := textOf(m.Content)
			if !ok {
				return nil, badField(at+".content", "must be a string or a list of parts")
			}
			other = ""
			if m.Role == user && part >= 0 {
				other = fmt.Sprintf("%s.content[%d]", at, part)
			}
			r.messages = append(r.messages, message{m.Role, text})
		case "system", "developer", "tool", "function":
			if name := "messages with the role " + m.Role; !slices.Contains(r.ignored, name) {
				r.ignored = append(r.ignored, name)
			}
		default:
			return nil, badField(at+".role", "must be user, assistant, system, developer, tool or function")
		}
	}

	for _, name := range slices.Sorted(maps.Keys(fields)) {
		switch name {
		case "model", "messages", "stream", "stream_options", "metadata":
			continue
		}
		refused, ignored := judge(name, fields[name])
		if refused != "" {
			return nil, invalid("unsupported_parameter", name, refused)
		}
		if ignored {
			r.ignored = append(r.ignored, name)
		}
	}
	if other != "" {
		return nil, invalid("unsupported_parameter", other, "what the caller says must be text")
	}
	if text, said := r.sentence(); said && strings.TrimSpace(text) == "" {
		return nil, badField("messages", "must end with a message that has text")
	}
	for _, name := range slices.Sorted(maps.Keys(options)) {
		if name != "include_usage" {
			r.ignored = append(r.ignored, "stream_options."+name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(metadata)) {
		if name != sessionKey {
			r.ignored = append(r.ignored, "metadata."+name)
		}
	}

	var failed *failure
	r.session, failed = sessionOf(header, metadata)
	return &r, failed
}

// textOf joins the text parts of a content. part is the first one of another kind, or -1.
func textOf(content jsontext.Value) (text string, part int, ok bool) {
	switch content.Kind() {
	case '"':
		return text, -1, json.Unmarshal(content, &text) == nil
	case '[':
		var parts []struct {
			Type string  `json:"type"`
			Text *string `json:"text"`
		}
		if json.Unmarshal(content, &parts) != nil {
			return "", -1, false
		}
		part = -1
		for i, p := range parts {
			switch {
			case p.Type != "text":
				if part < 0 {
					part = i
				}
			case p.Text == nil:
				return "", -1, false
			default:
				text += *p.Text
			}
		}
		return text, part, true
	case 'n', 0: // an assistant that only called tools has none
		return "", -1, true
	}
	return "", -1, false
}

// judge says why a field that Answr doesn't use is refused, or else if it is ignored. It is neither when it asks for what
// Answr does anyway, as "n": 1.
func judge(name string, v jsontext.Value) (refused string, ignored bool) {
	is := func(values ...string) bool { return slices.Contains(values, string(v)) }
	switch name {
	case "n":
		if !is("1") {
			return "there is one reply, so n can only be 1", false
		}
	case "response_format":
		var format struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(v, &format) != nil || format.Type != "text" {
			return "the reply is what the agent says, so the format can only be text", false
		}
	case "modalities":
		var kinds []string
		if json.Unmarshal(v, &kinds) != nil || slices.ContainsFunc(kinds, func(k string) bool { return k != "text" }) {
			return "the reply is only text", false
		}
	case "audio":
		return "the reply is only text", false
	case "tool_choice", "function_call":
		if !is(`"auto"`, `"none"`) {
			return "no tool call is sent to the client, so none can be required", false
		}
		return "", true
	case "logprobs":
		if !is("false") {
			return "there are no log probabilities", false
		}
	case "top_logprobs":
		if !is("0") {
			return "there are no log probabilities", false
		}
	case "web_search_options":
		return "there is no web search", false
	case "moderation":
		return "there is no moderation", false
	default:
		return "", true
	}
	return "", false
}

func sessionOf(header http.Header, metadata object) (string, *failure) {
	bad := invalid("bad_session", "", "the session must be printable ASCII without quotes or backslashes, not empty, at most 200 characters, and the same in every place")
	keys := slices.Clone(header.Values(sessionHeader))
	if v, ok := metadata[sessionKey]; ok && v.Kind() != 'n' {
		var key string
		if json.Unmarshal(v, &key) != nil {
			return "", badField("metadata."+sessionKey, "must be a string")
		}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return "", invalid("missing_session", "", "say which call this is, in the Answr-Session header or in metadata.answr_session")
	}
	for _, key := range keys {
		if key != keys[0] || len(key) > maxSession || !tools.ValidSession(key) {
			return "", bad
		}
	}
	return keys[0], nil
}
