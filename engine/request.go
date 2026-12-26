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
)

const (
	maxSession = 200 // characters

	sessionHeader = "Answr-Session"
	sessionKey    = "answr_session" // in metadata

	user      = "user"
	assistant = "assistant"
	tool      = "tool"
)

// request is what Answr uses of a request.
type request struct {
	model        string
	session      string          // "" when the client doesn't say which call it is
	messages     []message       // of the user, the assistant and the tools
	context      string          // the text of the system messages
	tools        map[string]bool // that the client can run now
	stream       bool
	includeUsage bool
	ignored      []string // names of fields
}

type message struct {
	role, text string
	ids        string // of the tool calls of the assistant, or of the one that a tool answers, joined with a space
}

// result is what the client says that a tool answered, since the agent last asked for one. What the agent said with that call can
// come after the result: Pipecat adds it once it was spoken.
func (r *request) result(id string) (output string, ok bool) {
	for i := len(r.messages) - 1; i >= 0 && (r.messages[i].role != assistant || r.messages[i].ids == ""); i-- {
		if m := r.messages[i]; m.role == tool && m.ids == id {
			return m.text, true
		}
	}
	return "", false
}

// answersTool says that the last message is from a tool.
func (r *request) answersTool() bool {
	return len(r.messages) > 0 && r.messages[len(r.messages)-1].role == tool
}

// talk is what was said up to the last sentence, without the tools, which an app can leave out.
func (r *request) talk() []message {
	var talk []message
	for _, m := range r.messages[:lastBy(r.messages, user)+1] {
		last := len(talk) - 1
		switch {
		case m.role == tool || m.text == "":
		case m.role == assistant && last >= 0 && talk[last].role == assistant:
			talk[last].text += " " + m.text
		default:
			talk = append(talk, message{role: m.role, text: m.text})
		}
	}
	return talk
}

// before is the talk of the request before this one, and what the agent said after it.
func (r *request) before() (talk []message, spoken string) {
	earlier := *r
	if _, said := r.sentence(); said {
		earlier.messages = r.messages[:len(r.messages)-1]
	}
	return earlier.talk(), spokenIn(earlier.messages[lastBy(earlier.messages, user)+1:])
}

// lastBy is the index of the last message of a role, or -1.
func lastBy(messages []message, role string) int {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].role == role {
			return i
		}
	}
	return -1
}

// spokenIn is what the assistant said in some messages.
func spokenIn(messages []message) string {
	var spoken []string
	for _, m := range messages {
		if m.role == assistant && m.text != "" {
			spoken = append(spoken, m.text)
		}
	}
	return strings.Join(spoken, " ")
}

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

type digest = [sha256.Size]byte

// digestOf tells whether two requests to an agent have the same messages.
func (r *request) digestOf(messages []message) digest {
	h := sha256.New()
	fmt.Fprintf(h, "%q", r.model)
	for _, m := range messages {
		fmt.Fprintf(h, "%q %q %q", m.role, m.ids, m.text)
	}
	return digest(h.Sum(nil))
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
		CallID  string         `json:"tool_call_id"`
		Calls   []struct {
			ID string `json:"id"`
		} `json:"tool_calls"`
	}
	var context []string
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
		case user, assistant, tool, "system", "developer":
			text, part, ok := textOf(m.Content)
			if !ok {
				return nil, badField(at+".content", "must be a string or a list of parts")
			}
			if m.Role == user || m.Role == assistant {
				other = ""
			}
			if m.Role == user && part >= 0 {
				other = fmt.Sprintf("%s.content[%d]", at, part)
			}
			if m.Role == "system" || m.Role == "developer" {
				context = append(context, text)
				continue
			}
			said := message{role: m.Role, text: text, ids: m.CallID}
			for _, call := range m.Calls {
				said.ids = strings.TrimSpace(said.ids + " " + call.ID)
			}
			r.messages = append(r.messages, said)
		case "function":
			if name := "messages with the role " + m.Role; !slices.Contains(r.ignored, name) {
				r.ignored = append(r.ignored, name)
			}
		default:
			return nil, badField(at+".role", "must be user, assistant, system, developer, tool or function")
		}
	}

	r.context = strings.Join(context, "\n\n")
	var ok bool
	if r.tools, ok = offered(fields["tools"]); !ok {
		return nil, badField("tools", "must be a list of tools")
	}
	if string(fields["tool_choice"]) == `"none"` {
		r.tools = nil
	}

	for _, name := range slices.Sorted(maps.Keys(fields)) {
		switch name {
		case "model", "messages", "stream", "stream_options", "metadata", "tools", "parallel_tool_calls":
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
			return "the agent decides when it needs a tool, so none can be required", false
		}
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

// sessionOf is "" when no place has it.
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
		return "", nil
	}
	for _, key := range keys {
		if key != keys[0] || len(key) > maxSession || !validSession(key) {
			return "", bad
		}
	}
	return keys[0], nil
}

func validSession(id string) bool {
	return id != "" && !strings.ContainsFunc(id, func(r rune) bool { return r < ' ' || r > '~' || r == '"' || r == '\\' })
}
