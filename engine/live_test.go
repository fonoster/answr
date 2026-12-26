package engine

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/fonoster/answr/nlu"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

type failingLLM struct{ err error }

func (l failingLLM) Complete(context.Context, providers.Request) (providers.Completion, error) {
	return providers.Completion{}, l.err
}

func TestLiveLog(t *testing.T) {
	const parrot = "can I bring my parrot?"
	g := readGraph(t, dental+"graph.json")
	reader, err := nlu.NewReader(g, matches{nlu.Clean(parrot): {spec.OffMap, 1}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		err  error
		want string
	}{
		{&providers.Error{Provider: "groq", Kind: providers.KindBadRequest, Status: 400, RequestID: "req_1", Message: "can't read: " + parrot},
			`provider=groq kind=bad_request status=400 request=req_1`},
		{&providers.Error{Kind: providers.KindBadAnswer, Message: parrot}, `provider=groq kind=bad_answer status=0 request=""`},
	} {
		var log bytes.Buffer
		now := monday.Now()
		agent := session.New(g, reader).WithLive(failingLLM{c.err}, spec.Live{LLM: "groq/m", SystemPrompt: "You are a clinic."})
		talk := caller{h: serve(t, logTo(&log, &now), agent), id: "call-1"}
		if got := talk.say(t, parrot); !strings.HasPrefix(got.content, "Sorry, I didn't") {
			t.Errorf("got %q", got.content)
		}
		want := `level=WARN msg="the live LLM failed" agent=front-desk session=call-1 ` + c.want
		if got := log.String(); strings.Count(got, want) != 1 || strings.Contains(got, "parrot") {
			t.Errorf("got the log\n%s\nwant\n%s", got, want)
		}
	}
}

// TestENG074_Context gives the live LLM what the system messages say in each request, after the prompt of the agent.
func TestENG074_Context(t *testing.T) {
	g := readGraph(t, dental+"graph.json")
	reader, err := nlu.NewReader(g, matches{"can i bring my parrot": {spec.OffMap, 1}, "and my dog": {spec.OffMap, 1}})
	if err != nil {
		t.Fatal(err)
	}
	var asked string
	agent := session.New(g, reader).WithLive(parrots{&asked}, spec.Live{LLM: "groq/m", SystemPrompt: "You are a clinic."})
	h := serve(t, monday, agent)
	key := "call-1"
	for _, c := range []struct{ body, want, not string }{
		{`{"role":"system","content":"Parrots are welcome."},{"role":"user","content":"Can I bring my parrot?"}`, "Parrots are welcome.", "Dogs"},
		{`{"role":"developer","content":"Dogs wait outside."},{"role":"user","content":"And my dog?"}`, "Dogs wait outside.", "Parrots are welcome."},
	} {
		if w := post(t, h, &key, []byte(`{"model":"front-desk","messages":[`+c.body+`]}`)); w.Code != http.StatusOK {
			t.Fatalf("got %s", w.Body)
		}
		if prompt := strings.Index(asked, "You are a clinic."); prompt < 0 || strings.Index(asked, c.want) < prompt || strings.Contains(asked, c.not) {
			t.Errorf("the live LLM got %s", asked)
		}
	}
}

func TestENG075_NoChat(t *testing.T) {
	agent, _ := clientAgent(t)
	o := monday
	o.NoChat = true
	w := post(t, serve(t, o, agent), nil, []byte(`{"model":"front-desk","messages":[]}`))
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("got the status %d", w.Code)
	}
	wantFailure(t, w, caseError{Code: "unavailable"})
}
