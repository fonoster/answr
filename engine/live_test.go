package engine

import (
	"bytes"
	"context"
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
		agent := session.New(g, reader, toolsFunc(nil)).WithLive(failingLLM{c.err}, spec.Live{LLM: "groq/m", SystemPrompt: "You are a clinic."})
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
