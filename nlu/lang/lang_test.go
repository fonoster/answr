package lang_test

import (
	"strings"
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

func TestAsksAbout(t *testing.T) {
	for _, c := range []struct {
		language, text, before string
		want                   bool
	}{
		{"en", "How much is a cleaning?", "", true},
		{"en", "Okay, so do you close at four?", "", true},
		{"en", "Are you open Monday at nine?", "", true},
		{"en", "I'd like to know how much a cleaning is", "I'd like to know", true},
		{"en", "Whitening cost", "Whitening", true},
		{"en", "I'd like a cleaning if it doesn't cost too much", "I'd like a cleaning if it doesn't", true},
		{"en", "Is Monday at nine open?", "", false},
		{"en", "Do you have anything on Friday?", "", false},
		{"en", "Is there an opening at three?", "", false},
		{"en", "What about a checkup?", "", false},
		{"en", "How early can I get a cleaning?", "", false},
		{"en", "Why don't we do Friday?", "", false},
		{"en", "Can I just get a checkup?", "", false},
		{"en", "What if we did Friday?", "", false},
		{"en", "Why not Friday?", "", false},
		{"en", "Do you want to do Friday?", "", false},
		{"en", "Do you think you could do Friday?", "", false},
		{"en", "What I meant was Friday", "", false},
		{"en", "When could I come on Friday?", "", false},
		{"en", "Are you able to do Friday?", "", false},
		{"en", "What time can I come on Friday?", "", false},
		{"en", "What times do you have on Friday?", "", false},
		{"en", "Are you guys free on Friday?", "", false},
		{"en", "Is there parking on Friday?", "", true},
		{"es", "¿Cuánto cuesta una limpieza?", "", true},
		{"es", "¿Abren los viernes?", "", true},
		{"es", "Limpieza, cuánto", "Limpieza", true},
		{"es", "¿Qué tal el viernes?", "", false},
		{"es", "¿Cuándo puedo ir por una limpieza?", "", false},
		{"es", "¿Hay lugar el lunes?", "", false},
		{"es", "Me gustaría una limpieza", "", false},
		{"es", "Ponme el viernes", "", false},
		{"es", "¿Dónde están?", "", true},
		{"es", "¿A qué hora cierran el viernes?", "", true},
		{"es", "¿Están abiertos el viernes?", "", true},
		{"es", "¿Hay estacionamiento el viernes?", "", true},
		{"es", "Limpieza, precio", "Limpieza", true},
		{"es", "¿Qué le parece el viernes?", "", false},
		{"es", "¿Qué día puedo ir por una limpieza?", "", false},
		{"es", "Qué quise decir, el viernes", "", false},
	} {
		if before, _, ok := languages()[c.language].AsksAbout(c.text); before != c.before || ok != c.want {
			t.Errorf("%q: got %q %v, want %q %v", c.text, before, ok, c.before, c.want)
		}
	}
}

// What can follow a choice, so that "I'll take that in writing" isn't one.
func TestPointsBackBefore(t *testing.T) {
	for language, c := range map[string]struct{ choice, after string }{
		"en": {"I'll take that", "for on at too also instead then please thanks and but today tomorrow this monday tuesday wednesday thursday friday saturday sunday"},
		"es": {"Quiero una", "para el a también mejor entonces gracias y pero hoy mañana este esta"},
	} {
		for _, after := range strings.Fields(c.after) {
			if text := c.choice + " " + after + " x"; !languages()[language].PointsBack(text, false) {
				t.Errorf("%q: got false, want true", text)
			}
		}
	}
}

func TestPointsBack(t *testing.T) {
	for _, c := range []struct {
		language, text string
		task           bool
		want           bool
	}{
		{"en", "I'd like to book one for Friday", true, true},
		{"en", "Let's do that", false, true},
		{"en", "Okay, great, let's do it", false, true},
		{"en", "Can I get that one on Monday?", false, true},
		{"en", "I'll have the same", false, true},
		{"en", "So when can I get one?", true, true},
		{"en", "When can I get one?", false, false},
		{"en", "I don't want to book one", true, false},
		{"es", "No quiero reservarla", true, false},
		{"en", "I'd like one o'clock", false, false},
		{"en", "I'd like to book that day", true, false},
		{"en", "I need that in writing", false, false},
		{"en", "I need one", false, true},
		{"en", "I think I need one", false, true},
		{"en", "I want one for Friday", false, true},
		{"en", "Let's do that one next time", false, false},
		{"en", "Sign me up for that", false, true},
		{"en", "Let's go with that", false, true},
		{"en", "I'll take one of those", false, true},
		{"en", "I'll have those", false, true},
		{"es", "La quiero", false, true},
		{"es", "Resérvemela", false, true},
		{"en", "I have one question", false, false},
		{"en", "Make it Friday", false, false},
		{"en", "I want to cancel it", true, false},
		{"en", "I'd like to book a checkup", true, false},
		{"es", "Quiero una para el viernes", true, true},
		{"es", "Me gustaría reservarla", true, true},
		{"es", "Lo mismo para mí", false, true},
		{"es", "Tomo esa", false, true},
		{"es", "Quiero una revisión", true, false},
		{"es", "A la una", false, false},
	} {
		if got := languages()[c.language].PointsBack(c.text, c.task); got != c.want {
			t.Errorf("%q: got %v, want %v", c.text, got, c.want)
		}
	}
}
