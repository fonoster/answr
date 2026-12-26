package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/fonoster/answr/internal/cli"
)

const byHand = "dental/by-hand"

// TestModelByHand plays calls with the dental agent that a release has. The names are invented.
func TestModelByHand(t *testing.T) {
	if os.Getenv("ANSWR_MODEL_TESTS") != "1" {
		t.Skip("set ANSWR_MODEL_TESTS=1 to run it with the real model")
	}
	path := modelBundle(t, byHand)
	call := func(t *testing.T, says ...string) (out, log string) {
		t.Helper()
		got := runTyping(t, strings.Join(says, "\n"), cli.OpenModel, "run", path, "--tools", dentalRules)
		if got.code != 0 {
			t.Fatalf("got %+v", got)
		}
		return got.out, got.err
	}

	t.Run("the scripted calls", func(t *testing.T) {
		if got := run(t, cli.OpenModel, "eval", path, dentalAgent, "--tools", dentalRules); got.code != 0 {
			t.Errorf("got %+v", got)
		}
	})

	const want = "Would you like that one?"
	for _, c := range []struct {
		name string
		says []string
		out  []string // in this order
		log  string   // a request to a tool, or ""
	}{
		{"another time at an offered one", []string{"Is there anything open on Tuesday?", "Do you have an eleven o'clock?", "a checkup", "Ana Perez", "yes"},
			[]string{want, "a cleaning, a checkup, or whitening?", "Tuesday at eleven is open."}, `book_visit {"day":"tuesday","name":"Ana Perez","service":"checkup","time":"11:00"}`},
		{"let's do another time", []string{"Is there anything open on Tuesday?", "Okay, let's do ten o'clock.", "a checkup", "Ana Perez", "yes"},
			[]string{want, "a cleaning, a checkup, or whitening?", "Tuesday at ten is open."}, `book_visit {"day":"tuesday","name":"Ana Perez","service":"checkup","time":"10:00"}`},
		{"okay to the second opening", []string{"What's your first opening on Monday?", "What's your first opening on Tuesday?", "Okay.", "a checkup"},
			[]string{want, want, "a cleaning, a checkup, or whitening?"}, `check_availability {"day":"tuesday","time":"09:00"}`},
		{"maybe", []string{"What's your first opening on Monday?", "Maybe."}, []string{want, "You: Agent: "}, ""},
		{"yes, that works", []string{"a checkup, please", "Friday at nine thirty", "Yes, that works for me.", "Ana Perez", "yes"},
			[]string{"Would that work?", " name"}, `book_visit {"day":"friday","name":"Ana Perez","service":"checkup","time":"10:30"}`},
		{"a hello", []string{"Hi, good morning."}, []string{"You: Agent: "}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, log := call(t, c.says...)
			rest, ok := out, true
			for _, part := range c.out {
				if _, rest, ok = strings.Cut(rest, part); !ok {
					t.Errorf("no %q", part)
				}
			}
			if !strings.Contains(log, c.log) || strings.Contains(log, "off_map") || c.log == "" && strings.Contains(out, "Sure") {
				t.Errorf("want %s", c.log)
			}
			if t.Failed() {
				t.Logf("%s\n%s", out, log)
			}
		})
	}

	// They were written before the phrasings that made them work. What still fails is mostly a bare hour, or a time alone.
	t.Run("unseen", func(t *testing.T) {
		booked := 0
		for says, at := range unseenTimes {
			_, log := call(t, "What's your first opening on Tuesday?", says, "a checkup", "Ana Perez", "yes")
			if regexp.MustCompile(`book_visit .*"tuesday".*"` + at + `"`).MatchString(log) {
				booked++
			}
		}
		if t.Logf("%d of %d", booked, len(unseenTimes)); booked < 17 {
			t.Errorf("only %d of %d are booked at the right time", booked, len(unseenTimes))
		}
	})
}

// unseenTimes are said when nine was named as the first open time.
var unseenTimes = map[string]string{
	"Is eleven free?":        "11:00",
	"What about ten thirty?": "10:30",
	"Could you do one in the afternoon, like two thirty?": "14:30",
	"I'd rather come at eleven.":                          "11:00",
	"Hmm, do you have anything at ten?":                   "10:00",
	"Nine is too early. How about noon?":                  "12:00",
	"Okay, let's go with eleven thirty.":                  "11:30",
	"Can I get ten thirty instead?":                       "10:30",
	"No, three PM.":                                       "15:00",
	"Ten would be better for me.":                         "10:00",
	"Eleven o'clock, please.":                             "11:00",
	"Would four be possible?":                             "16:00",
	"Let's do one thirty.":                                "13:30",
	"Actually, make it ten.":                              "10:00",
	"Any chance of eleven?":                               "11:00",
	"I can only make it at three thirty.":                 "15:30",
	"Put me down for ten thirty.":                         "10:30",
	"Is there something at one?":                          "13:00",
	"Do you have a four PM?":                              "16:00",
	"I was hoping for ten in the morning.":                "10:00",
	"Sure.":                                               "09:00",
	"That works.":                                         "09:00",
	"Yes, that works for me.":                             "09:00",
	"I'll take it.":                                       "09:00",
	"Perfect, nine it is.":                                "09:00",
	"Okay.":                                               "09:00",
	"Yeah, let's do that one.":                            "09:00",
	"Great, book it.":                                     "09:00",
}
