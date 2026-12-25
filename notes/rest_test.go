package notes

import "testing"

func TestRest(t *testing.T) {
	for _, c := range [][3]string{
		{"yes", "Yes.", ""},
		{"yes", "yes, wait", "wait"},
		{"yes", "oh yeah", ""},
		{"no, yes", "No. Oh, yeah.", ""},
		{"Four Friday", "For Friday at nine, please.", "at nine, please."},
		{"Four", "For Friday", "Friday"},
		{"I want a check", "I want a checkup on Friday", "on Friday"},
		{"book it on", "book it at nine, please", "nine, please"},
		{"yes yes", "yes wait no", "wait no"},
		{"Friday or Monday", "Friday", ""},
		{"Uh huh", "Cancel my visit", ""}, // the recognizer gives another start to a sentence that is really new
		{"si", "Sí, el viernes a las nueve", "el viernes a las nueve"},
		{"sí", "Si, el viernes", "el viernes"},
		{"dia", "Día lunes", "lunes"},
		{"", "Cancel my visit", "Cancel my visit"},
	} {
		if got := rest(c[1], c[0]); got != c[2] {
			t.Errorf("%q after %q: got %q, want %q", c[1], c[0], got, c[2])
		}
	}
}
