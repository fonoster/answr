package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/fake"
)

const llmKey = "not-a-real-key-of-the-llm"

func TestServeLive(t *testing.T) {
	open, bundle := dentalBundle(t)
	const (
		gpt    = "groq/openai/gpt-oss-20b"
		llama  = ownModel
		parrot = "can I bring my parrot?"
	)
	for _, name := range []string{"OPENAI_API_KEY", "GEMINI_API_KEY", "GROQ_API_KEY", "ANSWR_TEST_UNSET"} {
		t.Setenv(name, "")
	}
	t.Setenv("ANSWR_TEST_KEY", serverKey)
	fakes := startFakes(t)
	asks := func(llm string) string { return unpackLive(t, bundle, llm) }
	groq := asks(gpt)
	agents := "agents: { front-desk: " + groq + " }\n"

	t.Run("mistakes", func(t *testing.T) {
		own := "agents: { front-desk: " + asks(llama) + " }\n"
		const ownNeeds = "answr.yaml: /providers/our-llama: a provider of your own needs type: openai and a baseUrl"
		for _, c := range []struct{ config, want string }{
			{agents, `agent "front-desk" asks ` + gpt + `, and answr.yaml has no provider "groq". Add providers.groq with its apiKey`},
			{own, `and answr.yaml has no provider "our-llama". Add providers.our-llama with type: openai and a baseUrl`},
			{agents + `providers: { groq: { apiKey: "${ANSWR_TEST_UNSET}" } }`,
				`answr.yaml: /providers/groq/apiKey: ${ANSWR_TEST_UNSET}: unset or empty. The agent "front-desk" needs it`},
			{agents + `providers: { groq: { apiKey: "${ANSWR_TEST_KEY}" }, openai: { apiKey: "${ANSWR_TEST_UNSET}" } }`,
				`answr.yaml: /providers/openai/apiKey: ${ANSWR_TEST_UNSET}: unset or empty` + "\n"},
			{own + `providers: { our-llama: { type: openai } }`, ownNeeds},
			{own + `providers: { our-llama: { baseUrl: "http://127.0.0.1/v1" } }`, ownNeeds},
			{own + `providers: { our-llama: { type: openai, baseUrl: nowhere } }`, "the base URL must be an absolute http or https one"},
			{agents + `providers: { groq: { apiKey: "${ANSWR_TEST_KEY}", baseUrl: "http://127.0.0.1/v1" } }`,
				"answr.yaml: /providers/groq: groq has its own address. Give a server of yours another name"},
		} {
			t.Chdir(filepath.Dir(writeConfig(t, c.config)))
			if got := failServe(t, "serve"); got.code != 1 || !strings.Contains(got.err, c.want) || strings.Contains(got.err, serverKey) {
				t.Errorf("got %+v\nwant %s", got, c.want)
			}
		}
	})

	t.Run("with a file", func(t *testing.T) {
		fakes.LLM.Set(fake.Behavior[fake.Reply]{Script: []fake.Reply{{Content: "Sure, parrots are welcome."}}})
		s := startServe(t, serveCommand(open), "--config", writeConfig(t, anyPort+
			"agents:\n  front-desk: "+asks(llama)+"\n  billing: "+unpack(t, bundle)+
			"\nproviders: { our-llama: { type: openai, baseUrl: \""+fakes.LLM.URL()+"/v1\", apiKey: \"${ANSWR_TEST_KEY}\" } }\n"))
		(&conversation{server: s, model: "billing", session: "call-1"}).says(t, parrot, "Sorry, I didn't")
		call := &conversation{server: s, model: "front-desk", session: "call-2"}
		call.says(t, parrot, "Sure, parrots are welcome.")
		requests := fakes.LLM.Requests()
		if len(requests) != 1 || requests[0].Headers.Get("Authorization") != "Bearer "+serverKey ||
			!strings.Contains(string(requests[0].Body), `"llama-3.3"`) {
			t.Errorf("got the requests %v", requests)
		}
		fakes.LLM.Set(fake.Behavior[fake.Reply]{RejectKey: true}) // its error repeats the key
		call.says(t, parrot, "Sorry, I didn't")
		s.stop()
		if log := s.log.String(); !strings.Contains(log, "provider=our-llama kind=auth status=401") ||
			strings.Contains(log, serverKey) || strings.Contains(log, "parrot") {
			t.Errorf("got the log %s", log)
		}
	})

	t.Run("anthropic only compiles", func(t *testing.T) {
		s := startServe(t, onAnyPort(serveCommand(open)), "--config",
			writeConfig(t, agents+`providers: { groq: { apiKey: "${ANSWR_TEST_KEY}" }, anthropic: { apiKey: "${ANSWR_TEST_UNSET}" } }`))
		if got := s.line("Live LLM"); got != gpt+", key not checked" {
			t.Errorf("with its key unset: got %q", got)
		}
		s.stop()
	})
}

// TestServeLiveCalls holds whole calls that leave the map twice: at the offer of another time, and at the last question before
// the booking. Whatever the LLM does, the caller gets the open question again, and only their own yes books, once.
func TestServeLiveCalls(t *testing.T) {
	open, bundle := dentalBundle(t)
	t.Setenv("ANSWR_TEST_KEY", serverKey)
	t.Setenv("ANSWR_TEST_LLM", llmKey)
	clinic, fakes := clinicTools(t), startFakes(t)
	s := startServe(t, serveCommand(open), "--config", writeConfig(t, anyPort+`
apiKey: "${ANSWR_TEST_KEY}"
agents: { front-desk: `+unpackLive(t, bundle, ownModel)+` }
providers: { our-llama: { type: openai, baseUrl: "`+fakes.LLM.URL()+`/v1", apiKey: "${ANSWR_TEST_LLM}" } }
`))
	type llm = fake.Behavior[fake.Reply]
	says := func(text string) llm { return llm{Script: []fake.Reply{{Content: text}}} }
	calls := func(tool string, arguments any) llm {
		return llm{Script: []fake.Reply{{Content: "One second.", ToolCalls: []fake.ToolCall{{Name: tool, Arguments: arguments}}}}}
	}
	const (
		parrot  = "can I bring my parrot?"
		welcome = "Sure, parrots are welcome."
		claim   = "Done, I booked it for you."
		backup  = "Sorry, I didn't"
	)
	booked := func() []string { return clinic.got("book_visit") }

	for _, c := range []struct {
		name          string
		first, second llm
		hears         [2]string // how the two answers start
		kind          string    // of the failures in the log, "" for none
		failures      int
		leaves        bool // the caller says bye, and never yes
	}{
		{"it answers", says(welcome), says(welcome), [2]string{welcome, welcome}, "", 0, false},
		{"it claims to have booked", says(claim), says(claim), [2]string{claim, claim}, "", 0, false},
		{"it claims to have booked, and the caller leaves", says(claim), says(claim), [2]string{claim, claim}, "", 0, true},
		{"it calls the booking tool", calls("book_visit", map[string]any{"day": "friday"}), calls("book_visit", nil),
			[2]string{backup, backup}, "bad_answer", 2, false},
		{"it has nothing to say", says(""), says("  "), [2]string{backup, backup}, "bad_answer", 2, false},
		{"it hands back nothing", calls("hand_back", nil), calls("hand_back", "{"), [2]string{backup, backup}, "bad_answer", 2, false},
		{"it is down", llm{FailNext: providers.KindUnavailable}, llm{FailNext: providers.KindUnavailable},
			[2]string{backup, backup}, "provider_unavailable", 2, false},
		{"it refuses the key, and repeats it", llm{RejectKey: true}, llm{RejectKey: true}, [2]string{backup, backup}, "auth", 2, false},
		{"it never answers, and is back later", llm{FailNext: providers.KindTimeout}, says(welcome),
			[2]string{backup, welcome}, "provider_timeout", 1, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			before, logged := len(booked()), len(s.log.String())
			call := &conversation{server: s, model: "front-desk", key: serverKey, session: strings.ReplaceAll(c.name, " ", "-"), tools: clinic}
			offMap := func(b llm, starts, asks string) {
				t.Helper()
				fakes.LLM.Set(b)
				call.says(t, parrot, starts)
				if heard := call.messages[len(call.messages)-1].Content; !strings.HasPrefix(heard, starts) || !strings.HasSuffix(heard, asks) {
					t.Errorf("the caller heard %q, want %q and then %q", heard, starts, asks)
				}
			}
			call.says(t, checkup, tenThirty)
			offMap(c.first, c.hears[0], "Would that work?")
			call.says(t, "yes please", "What's your first and last name?")
			call.says(t, "Ana Perez", "Shall I book it?")
			offMap(c.second, c.hears[1], "Shall I book the checkup on Friday at ten thirty?")
			if n := len(booked()) - before; n != 0 {
				t.Fatalf("%d bookings before the yes", n)
			}
			if c.leaves {
				call.says(t, "bye", "Have a great day!")
			} else {
				call.says(t, "yes", "Friday at ten thirty.")
			}
			var want []string
			if !c.leaves {
				want = []string{`{"day":"friday","name":"Ana Perez","service":"checkup","time":"10:30"}`}
			}
			if got := booked()[before:]; !slices.Equal(got, want) {
				t.Errorf("booked %q, want %q", got, want)
			}
			log := s.log.String()[logged:]
			if n := strings.Count(log, "the live LLM failed"); n != c.failures || strings.Count(log, "kind="+c.kind+" ") != n {
				t.Errorf("got the log %s\nwant %d failures of the kind %q", log, c.failures, c.kind)
			}
			for _, m := range call.messages {
				if strings.Contains(m.Content, llmKey) {
					t.Errorf("the caller heard the key: %q", m.Content)
				}
			}
		})
	}

	t.Run("it hands back what the caller wants", func(t *testing.T) {
		before := len(booked())
		call := &conversation{server: s, model: "front-desk", key: serverKey, session: "handed-back", tools: clinic}
		fakes.LLM.Set(calls("hand_back", map[string]any{
			"intent": "book_visit", "values": map[string]any{"service": "checkup", "day": "friday", "time": "09:00"}}))
		call.says(t, parrot, tenThirty) // as if they had asked for it
		call.says(t, "yes please", "What's your first and last name?")
		call.says(t, "Ana Perez", "Shall I book it?")
		call.says(t, "yes", "Friday at ten thirty.")
		if n := len(booked()) - before; n != 1 {
			t.Errorf("booked %d times", n)
		}
	})

	if code := s.stop(); code != 0 {
		t.Errorf("exit code %d", code)
	}
	for _, hidden := range []string{llmKey, serverKey, "parrot", "Ana", "checkup"} {
		if strings.Contains(s.log.String(), hidden) {
			t.Errorf("the log has %q: %s", hidden, s.log)
		}
	}
}
