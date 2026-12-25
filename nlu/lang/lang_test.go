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

func TestADateIsNeverATime(t *testing.T) {
	for language, texts := range map[string][]string{
		"en": {"December 10", "December ten", "10 December", "10 of December", "December 10th", "the 10th"},
		"es": {"10 de diciembre", "diez de diciembre", "diciembre 10", "el 10", "el día 10"},
	} {
		l := languages()[language]
		e := entities(t, "entities", language)["time"]
		for _, date := range []string{"", "2026-12-04", "2026-12-23"} {
			for _, text := range texts {
				if got, ok := l.Hear(text, e, lang.Hint{Date: date, Expected: true}); ok {
					t.Errorf("%q on the date %q is the time %+v", text, date, got)
				}
			}
		}
	}
}

// At the end of the year, the first days of January are among the next seven.
func TestTheFirstOfTheNextMonth(t *testing.T) {
	for language, texts := range map[string][]string{
		"en": {"the first of January", "January first", "January 1st", "the first of next month", "the 1st of next month"},
		"es": {"el primero de enero", "primero de enero", "el uno de enero", "1 de enero", "el primero del próximo mes"},
	} {
		l := languages()[language]
		for _, text := range texts {
			got, _ := l.Hear(text, entities(t, "entities", language)["day"], lang.Hint{Date: "2026-12-28"})
			if got.Value != "friday" {
				t.Errorf("%q is %+v", text, got)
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
		"it's sofia not safia", "my last name is d'", "s o f i a - -", "double", "s as in", "not", "o apostrophe b r i e n", "Mrs.", "J. R.",
		"my first name is ana my last name is", "mi apellido es de la", "ese o efe de", "be grande e te o con acento", "de", "no me llamo", "ñ ñ ñ",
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
			for _, before := range []string{"", "Safía Bennett", "Juan de la Cruz", text} {
				v, ok := l.Correct(text, lang.Correction{Before: before, Expected: expected})
				if !ok && v != (lang.Value{}) || ok && (v.Value == nil) != (v.Problem == spec.ProblemInvalid) || v.Problem == spec.ProblemPartial || v.Value == "" {
					t.Errorf("%s corrects %q with %q: %+v %t", name, before, text, v, ok)
				}
			}
		}
	})
}

func TestRequest(t *testing.T) {
	for _, c := range []struct {
		language, text, want string
	}{
		{"en", "Can I get a cleaning?", "cleaning"},
		{"en", "And could we do Friday at nine", "Friday at nine"},
		{"en", "I'd like the whitening, please", "whitening please"},
		{"en", "I'll take Friday", "Friday"},
		{"en", "Okay, I need a checkup", "checkup"},
		{"en", "Give me ten thirty", "ten thirty"},
		{"en", "Let's do on Monday", "Monday"},
		{"en", "Sorry, I meant a checkup", "checkup"},
		{"en", "I said Friday", "Friday"},
		{"en", "It's a checkup", "checkup"},
		{"en", "Actually, nine", "nine"},
		{"en", "Sorry, how much is a cleaning?", "how much is a cleaning"},
		{"en", "How much is a cleaning?", ""},
		{"en", "Can I park there?", ""},
		{"en", "A cleaning", ""},
		{"es", "¿Me da una limpieza?", "limpieza"},
		{"es", "Deme el lunes", "lunes"},
		{"es", "Pues quiero una revisión", "revisión"},
		{"es", "¿Puede ser el jueves?", "jueves"},
		{"es", "¿Podemos el viernes?", "viernes"},
		{"es", "Y ¿puedo tener una limpieza?", "limpieza"},
		{"es", "Perdón, quise decir el lunes", "lunes"},
		{"es", "Dije el jueves", "jueves"},
		{"es", "En realidad, es una limpieza", "limpieza"},
		{"es", "¿Cuánto cuesta una limpieza?", ""},
		{"es", "¿Puedo pagar con tarjeta?", ""},
		{"es", "El lunes", ""},
	} {
		if got := languages()[c.language].Request(c.text); got != c.want {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
}

func TestPointsBack(t *testing.T) {
	for _, c := range []struct {
		language, text string
		task           bool
		rest           string
		want           bool
	}{
		{"en", "I'd like to book one for Friday", true, "I'd like to for Friday", true},
		{"en", "Let's do that", false, "", true},
		{"en", "Okay, great, let's do it", false, "Okay great", true},
		{"en", "Can I get that one on Monday?", false, "Can I get on Monday", true},
		{"en", "I'll have the same", false, "I'll have", true},
		{"en", "So when can I get one?", true, "So when can I get", true},
		{"en", "When can I get one?", false, "", false},
		{"en", "I don't want to book one", true, "", false},
		{"es", "No quiero reservarla", true, "", false},
		{"en", "I'd like one o'clock", false, "", false},
		{"en", "I'd like to book that day", true, "", false},
		{"en", "I have one question", false, "", false},
		{"en", "Make it Friday", false, "", false},
		{"en", "I want to cancel it", true, "", false},
		{"en", "I'd like to book a checkup", true, "", false},
		{"es", "Quiero una para el viernes", true, "para el viernes", true},
		{"es", "Me gustaría reservarla", true, "Me gustaría", true},
		{"es", "Lo mismo para mí", false, "para mí", true},
		{"es", "Tomo esa", false, "", true},
		{"es", "Quiero una revisión", true, "", false},
		{"es", "A la una", false, "", false},
	} {
		if rest, ok := languages()[c.language].PointsBack(c.text, c.task); rest != c.rest || ok != c.want {
			t.Errorf("%q: got %q %v, want %q %v", c.text, rest, ok, c.rest, c.want)
		}
	}
}

func TestPossible(t *testing.T) {
	for _, c := range []struct {
		language, text, want string
	}{
		{"en", "Does Friday work?", "Friday"},
		{"en", "Would Monday at ten be okay for you guys?", "Monday at ten"},
		{"en", "Is a cleaning okay?", "cleaning"},
		{"en", "What about a checkup?", "checkup"},
		{"en", "Do you guys have anything on Monday morning?", "Monday morning"},
		{"en", "Do you have Tuesday at two?", "Tuesday at two"},
		{"en", "Is there an opening at three?", "three"},
		{"en", "Is nine too early?", "nine"},
		{"en", "Do you close at four?", ""},
		{"en", "Are you open on Fridays?", ""},
		{"en", "Is a whitening expensive?", ""},
		{"es", "¿Qué tal el viernes?", "viernes"},
		{"es", "¿El viernes está bien?", "El viernes"},
		{"es", "¿Tienen algo el lunes?", "lunes"},
		{"es", "¿Hacen limpiezas?", "limpiezas"},
		{"es", "¿Abren los viernes?", ""},
		{"es", "¿Cuánto cuesta una limpieza?", ""},
	} {
		if got := languages()[c.language].Possible(c.text); got != c.want {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
}
