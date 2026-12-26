package engine

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fonoster/answr/providers/fake"
	"github.com/fonoster/answr/record"
	"github.com/fonoster/answr/session"
	"github.com/fonoster/answr/spec"
)

// kept are the records that an engine gave.
type kept struct {
	mu  sync.Mutex
	all []record.VCon
}

func (k *kept) add(v record.VCon) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.all = append(k.all, v)
}

// calls gives the status of each record and what was said.
func (k *kept) calls() (out [][]string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, v := range k.all {
		one := []string{string(v.Analysis[0].Body.Status)}
		for _, d := range v.Dialog {
			one = append(one, d.Body)
		}
		out = append(out, one)
	}
	return out
}

func (k *kept) want(t *testing.T, want ...[]string) {
	t.Helper()
	if got := k.calls(); fmt.Sprintf("%q", got) != fmt.Sprintf("%q", want) {
		t.Errorf("got the records %q\nwant %q", got, want)
	}
}

func dentalBundle(t *testing.T) *spec.Bundle {
	return &spec.Bundle{Graph: readGraph(t, dental+"graph.json"), Digest: "sha256:abc"}
}

func TestREC012_ATypedCallGivesOneRecordWhenItIsOverOrForgotten(t *testing.T) {
	agent, fakes := dentalAgent(t)
	now := monday.Now()
	log, records := new(bytes.Buffer), new(kept)
	o := logTo(log, &now)
	o.Record = records.add
	if _, err := New([]Agent{{Name: "a", Agent: agent}}, o); err == nil {
		t.Error("an agent without a bundle can't have records")
	}
	e, err := New([]Agent{{Name: "front-desk", Agent: agent, Bundle: dentalBundle(t)}}, o)
	if err != nil {
		t.Fatal(err)
	}

	over := &caller{h: e, id: "over"}
	over.say(t, "bye")
	ended := []string{"ended", "", "bye", goodbye} // the answer to "bye" didn't have the greeting
	records.want(t, ended)
	start(t, e, "idle")
	now = now.Add(time.Hour)
	e.Calls() // as the server does each minute
	idle := []string{"open", greeting}
	records.want(t, ended, idle)

	// This app says the greeting by itself.
	greeted := &caller{h: e, id: "greeted", messages: []any{said("assistant", greeting)}}
	greeted.say(t, "bye")
	said := []string{"ended", greeting, "bye", goodbye}
	records.want(t, ended, idle, said)

	c := confirming(t, client{e, fakes.tools})
	e.Close()
	if got := records.calls(); len(got) != 4 || got[3][0] != "open" {
		t.Errorf("got %q", got)
	}
	if e.Close(); len(records.calls()) != 4 {
		t.Error("a second Close gave the same record again")
	}
	if log.Len() > 0 {
		t.Errorf("logged %s", log)
	}

	// A turn that still runs has the session, so Close can't look at it.
	c = &caller{h: e, id: "running"}
	reading, finish, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	e.agents[0].Agent = session.New(readGraph(t, dental+"graph.json"), slowly{impatient{}, func() { close(reading); <-finish }})
	go func() { defer close(done); c.say(t, "yes") }()
	<-reading
	e.Close()
	close(finish)
	if !strings.Contains(log.String(), `a call has no record: its turn didn't end in time" session=`+c.id) {
		t.Errorf("logged %q", log)
	}
	<-done
}

func TestREC013_ACallOverAudioHasWhatWasHeard(t *testing.T) {
	for name, c := range map[string]struct {
		says []fake.Heard
		drop time.Duration // when the caller hangs up
		want []string
	}{
		"the caller speaks over the agent": {
			says: append(slices.Clone(untilConfirm), fake.Heard{AtMs: 16000, Text: "yep"}, fake.Heard{AtMs: 23000, Text: "bye"}),
			want: []string{"ended", greeting, untilConfirm[0].Text, offer, untilConfirm[1].Text, askName, untilConfirm[2].Text,
				"So that's a", "yep", confirm, "bye", goodbye},
		},
		"the caller hangs up": {
			drop: 2 * time.Second,
			want: []string{"open", "Thanks for calling Bright Smile Dental."},
		},
		"the caller hangs up in the middle of a sentence": {
			says: []fake.Heard{{AtMs: 4500, Text: "I want a checkup on"}},
			drop: 5 * time.Second,
			want: []string{"open", greeting, "I want a checkup on"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			agent, fakes := listeningAgent(t)
			bundle := dentalBundle(t)
			fakes.STT.Set(fake.Behavior[fake.Heard]{Script: c.says})
			synctest.Test(t, func(t *testing.T) {
				var log strings.Builder
				records := new(kept)
				e := serveSpeech(t, agent, fakes, nil, &log)
				e.agents[0].Bundle, e.Record = bundle, records.add
				p := connect(t, e, fakes.tools).call(t, formatPCM)
				if c.drop > 0 {
					time.Sleep(c.drop)
					p.conn.CloseNow()
					time.Sleep(time.Minute)
				} else {
					p.wait(t)
					synctest.Wait()
				}
				records.want(t, c.want)
				data, err := json.Marshal(records.all)
				if err != nil {
					t.Fatal(err)
				}
				if whole := "Bright Smile Dental. How can I help you?"; !strings.Contains(string(data), whole) {
					t.Error("the trace lost the rest of the reply")
				}
				if log.Len() > 0 {
					t.Errorf("logged %s", &log)
				}
			})
		})
	}
}

func TestREC014_AGreetingThatWasNeverSaidIsNotInTheRecord(t *testing.T) {
	for name, c := range map[string]struct {
		says []fake.Heard
		want []string
	}{
		"the caller speaks first": {[]fake.Heard{{AtMs: 1000, Text: "bye"}}, []string{"ended", "", "bye", goodbye}},
		"nobody speaks":           {nil, []string{"open", ""}},
	} {
		t.Run(name, func(t *testing.T) {
			agent, fakes := listeningAgent(t)
			bundle := dentalBundle(t)
			fakes.STT.Set(fake.Behavior[fake.Heard]{Script: c.says})
			synctest.Test(t, func(t *testing.T) {
				records := new(kept)
				e := serveSpeech(t, agent, fakes, nil, nil)
				e.agents[0].Bundle, e.Record = bundle, records.add
				p := connect(t, e, fakes.tools).dial(t)
				p.silence(t)
				time.Sleep(11 * time.Second)
				p.conn.CloseNow()
				time.Sleep(time.Minute)
				records.want(t, c.want)
			})
		})
	}
}

func TestREC015_AReplyWhoseVoiceFailedWasNotHeard(t *testing.T) {
	agent, fakes := listeningAgent(t)
	bundle := dentalBundle(t)
	fakes.STT.Set(fake.Behavior[fake.Heard]{Script: untilConfirm[:1]})
	fakes.TTS.Set(fake.Behavior[struct{}]{FailNext: "provider_unavailable"})
	synctest.Test(t, func(t *testing.T) {
		records := new(kept)
		e := serveSpeech(t, agent, fakes, nil, nil)
		e.agents[0].Bundle, e.Record = bundle, records.add
		p := connect(t, e, fakes.tools).call(t, formatPCM)
		time.Sleep(12 * time.Second)
		p.conn.CloseNow()
		time.Sleep(time.Minute)
		records.want(t, []string{"open", "", sorry, untilConfirm[0].Text, offer})
	})
}
