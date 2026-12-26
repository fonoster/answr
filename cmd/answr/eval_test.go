package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/internal/nlutest"
)

const dentalAgent = "../../examples/dental/agent.yaml"

// changed is the dental agent file with a change.
func changed(t *testing.T, from, to string) string {
	t.Helper()
	data := string(readFile(t, dentalAgent))
	if strings.Count(data, from) != 1 {
		t.Fatalf("%q isn't in the agent file once", from)
	}
	path := filepath.Join(t.TempDir(), "agent.yaml")
	write(t, path, []byte(strings.Replace(data, from, to, 1)))
	return path
}

func TestEval(t *testing.T) {
	embedder := nlutest.Embedder(t)
	open := func() (cli.Model, error) { return testModel{embedder}, nil }
	unused := func() (cli.Model, error) { return nil, errors.New("the model was opened") }
	bundle := pack(t, open)

	t.Run("all pass", func(t *testing.T) {
		got := run(t, open, "eval", bundle, dentalAgent)
		if got.code != 0 || strings.Contains(got.out, "FAIL") || !strings.HasSuffix(got.out, "\n45 of 45 passed\n") || got.err != "" {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("one fails, and simulations", func(t *testing.T) {
		const tuesday = "'ok what about Tuesday'\n      expected:\n        text:\n          type: CONTAINS\n          response: "
		agent := changed(t, tuesday+"'nine'", tuesday+"'ten'")
		data, err := os.ReadFile(agent)
		if err != nil {
			t.Fatal(err)
		}
		write(t, agent, []byte(strings.TrimRight(string(data), "\n")+
			"\n  simulations:\n  - {ref: hurried, caller: A student in a hurry, goal: Book a cleaning}\n"))
		got := run(t, open, "eval", bundle, agent)
		if want := (result{1, evalOutput, "evals.simulations is not supported yet: 1 weren't run\n"}); got != want {
			t.Errorf("got %+v\nwant %+v", got, want)
		}
	})
	t.Run("it can't run", func(t *testing.T) {
		for _, c := range []struct {
			args []string
			open func() (cli.Model, error)
			want string
		}{
			{[]string{"nothing.answr", dentalAgent}, unused, "nothing.answr"},
			{[]string{bundle, "nothing.yaml"}, unused, "nothing.yaml"},
			{[]string{bundle, filepath.Join(repo, "examples/dental/graph.json")}, unused, "graph.json: "},
			{[]string{bundle, changed(t, "name: Bright Smile Dental", "name: Another Clinic")}, unused,
				`agent.yaml is for the agent "Another Clinic", and the bundle has "Bright Smile Dental"` + "\n"},
			{[]string{bundle, changed(t, `"book_visit", "result"`, `"book_visits", "result"`)}, unused,
				`evals.toolResults, number 16: the agent has no tool "book_visits"` + "\n"},
		} {
			wantFailure(t, run(t, c.open, append([]string{"eval"}, c.args...)...), c.want)
		}
	})
	t.Run("misuse", func(t *testing.T) {
		for want, args := range map[string][]string{
			"-judge": {"eval", bundle, dentalAgent, "--judge", "x"},
			"eval takes one bundle and one agent file, not 1 arguments": {"eval", bundle},
		} {
			got := run(t, unused, args...)
			reason, usage, _ := strings.Cut(got.err, "\n\n")
			if got.code != 2 || got.out != "" || !strings.Contains(reason, want) || usage != evalUsage {
				t.Errorf("%v: got %+v", args, got)
			}
		}
		if got := run(t, unused, "eval", "-h"); got != (result{0, evalUsage, ""}) {
			t.Errorf("-h: got %+v", got)
		}
	})
}

// evalOutput is what a run prints when openings expects another time.
const evalOutput = `ok    book
ok    book-taken-offer-accepted
ok    correct-at-confirm
ok    fix-the-name
ok    move
ok    cancel-name-first
ok    question-in-the-middle
ok    change-of-mind
ok    nothing-to-change
ok    closed-day
FAIL  openings
      heard     ok what about Tuesday
      expected  text contains "ten"
      got       The first open time on Tuesday is nine.
ok    off-map
ok    decline-the-offer
ok    switch-at-confirm
ok    only-a-first-name
ok    last-name-asked
ok    only-the-question-after-a-detour
ok    the-same-first-name-twice
ok    only-one-name
ok    a-complaint-is-not-goodbye
ok    another-opening-at-confirm
ok    price-at-confirm
ok    another-time-after-booking
ok    take-the-first-opening
ok    book-the-first-opening
ok    ask-to-book-the-opening
ok    no-to-the-day-of-an-offer
ok    not-the-day-of-an-offer
ok    see-you-then-is-a-yes
ok    change-next-to-a-question
ok    yes-with-another-hour
ok    yes-with-an-unknown-number
ok    no-is-never-a-yes
ok    opening-in-the-morning
ok    ooh-is-not-a-name
ok    super-quick-is-not-a-name
ok    thanks-is-not-a-yes-to-a-cancel
ok    a-day-next-month
ok    delay-is-a-move
ok    a-visit-for-somebody-else
ok    wrong-day-after-the-booking
ok    a-bare-hour-at-the-end
ok    a-name-like-a-question
ok    see-you-another-day
ok    free-at-a-time
44 of 45 passed
`

func TestModelDental(t *testing.T) {
	if os.Getenv("ANSWR_MODEL_TESTS") != "1" {
		t.Skip("set ANSWR_MODEL_TESTS=1 to run it with the real model")
	}
	path := modelBundle(t, "dental")
	got := run(t, cli.OpenModel, "eval", path, dentalAgent)
	if got.code != 0 || !strings.HasSuffix(got.out, "\n45 of 45 passed\n") {
		t.Errorf("got %+v", got)
	}
}
