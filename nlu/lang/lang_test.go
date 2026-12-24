package lang_test

import (
	"testing"

	"github.com/fonoster/answr/nlu/lang"
	"github.com/fonoster/answr/spec"
)

func TestHearWithoutADate(t *testing.T) {
	named := map[string]string{"en": "Friday", "es": "el viernes"}
	for language, texts := range map[string][]string{
		"en": {"tomorrow", "today", "the day after tomorrow", "the 25th", "the 5th", "December 25th"},
		"es": {"mañana", "hoy", "pasado mañana", "el 25", "el 5", "el 25 de diciembre"},
	} {
		l := languages()[language]
		day := entities(t, "entities", language)["any_day"]
		for _, date := range []string{"", "tomorrow", "2026-13-45", "23/12/2026"} {
			for _, text := range texts {
				if got, ok := l.Hear(text, day, lang.Hint{Date: date, Expected: true}); ok {
					t.Errorf("%q on the date %q is %+v", text, date, got)
				}
			}
			if got, ok := l.Hear(named[language], day, lang.Hint{Date: date}); !ok || got.Value != "friday" {
				t.Errorf("%q on the date %q is %+v", named[language], date, got)
			}
		}
	}
}

func TestOtherTypes(t *testing.T) {
	for language, l := range languages() {
		if got, ok := l.Hear("30", spec.Entity{Type: "integer"}, lang.Hint{Expected: true}); ok {
			t.Errorf("%s hears an integer: %+v", language, got)
		}
		if got, ok := l.Hear("9:00 am", spec.Entity{Type: "time"}, lang.Hint{Expected: true}); ok {
			t.Errorf("%s hears a time in an open entity: %+v", language, got)
		}
		if got := l.Say(spec.Entity{Type: "integer"}, 30.0); got != "30" {
			t.Errorf("%s says 30 as %q", language, got)
		}
	}
}

func FuzzHear(f *testing.F) {
	for _, text := range []string{
		"", "'", "$", "a.m.", "move my 10 o'clock on Thursday to Friday at 11", "the twenty", "half past", "december the", "nine oh", "no",
		"cambiar mi cita de las 10 al viernes a las 11", "el lunes, ¿no?", "cuarto para las", "treinta y", "la", "mañana por la", "9:99", "99:99 12/25",
		"\xff\u0301İ", "la una y", "las 3 menos", "tengo una cita el",
	} {
		f.Add(text, "2026-12-23", true)
		f.Add(text, "", false)
	}
	languages := languages()
	all := map[string]map[string]spec.Entity{"en": entities(f, "entities", "en"), "es": entities(f, "entities", "es")}
	f.Fuzz(func(t *testing.T, text, date string, expected bool) {
		for name, l := range languages {
			for id, e := range all[name] {
				v, ok := l.Hear(text, e, lang.Hint{Expected: expected, Date: date, Things: things(all[name])})
				if !ok && v != (lang.Value{}) || ok && (v.Value == nil) != (v.Problem == spec.ProblemInvalid) {
					t.Errorf("%s %s in %q: %+v %t", name, id, text, v, ok)
				}
			}
		}
	})
}
