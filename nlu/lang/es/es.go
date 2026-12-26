// Package es hears and says values in Spanish.
package es

import (
	"slices"
	"strings"

	"github.com/fonoster/answr/nlu/lang"
)

// New returns Spanish.
func New() lang.Language { return lang.New(spanish{}) }

type spanish struct{}

// Words are without accents, as lang.Parse leaves them.
var (
	weekdays = strings.Fields("lunes martes miercoles jueves viernes sabado domingo")
	numbers  = strings.Fields("cero uno dos tres cuatro cinco seis siete ocho nueve diez once doce trece catorce quince dieciseis " +
		"diecisiete dieciocho diecinueve veinte veintiuno veintidos veintitres veinticuatro veinticinco veintiseis veintisiete veintiocho veintinueve")
	tens     = strings.Fields("_ _ _ treinta cuarenta cincuenta")
	ordinals = strings.Fields("_ primero segundo tercero")
	months   = strings.Fields("_ enero febrero marzo abril mayo junio julio agosto septiembre octubre noviembre diciembre")

	visits = []string{"cita", "citas", "visita", "visitas", "turno", "turnos", "reserva", "reservacion", "consulta", "hora"}
	// Words between a refusal and its value: "en vez del lunes", "en lugar de a las nueve".
	articles = []string{"el", "la", "las", "los", "a", "al", "de", "del", "un", "una", "para", "mi", "en", "por", "este", "proximo", "dia"}
	// Words between a visit and its value: "mi cita es el jueves".
	links = []string{"el", "la", "las", "a", "al", "de", "del", "para", "es", "era", "fue", "en", "este", "proximo", "dia"}
)

var (
	refusedBefore = lang.NewPhrases("en vez", "en lugar", "excepto", "salvo", "ni", "menos", "sin", "que no sea")
	unwanted      = lang.NewPhrases("no quiero|queremos|necesito|necesitamos") // a service has no clause to say it
	about         = lang.NewPhrases("mas o menos")
	than          = lang.NewPhrases("que") // "mejor el martes que el lunes"
	no            = lang.NewPhrases("no")
	refusedAfter  = lang.NewPhrases("tampoco", "ya no", "me? es|resulta? imposible")
	noProblem     = lang.NewPhrases("no hay|tengo ningun? problema|inconveniente", "no esta|estaria mal", "no me? importa|molesta")

	outside = lang.NewPhrases("hasta", "antes", "desde", "despues") // before a day or a time
	// Their week and their day, before the value and after it.
	dayOut = lang.NewPhrases("nos vemos", "trabajo|trabajamos", "estoy|esta ocupado|ocupada|trabajando", "tengo clase|clases|trabajo|escuela|colegio",
		"tengo a los|mis ninos|hijos")
	busy = lang.NewPhrases("trabajo|trabajamos", "estoy|estamos ocupado|ocupada|ocupados|ocupadas|trabajando", "tengo que|clase|clases|trabajo|escuela|colegio|reunion",
		"tengo una|otra reunion|clase|cita", "tengo otro compromiso", "tengo a|con los|las|mi|mis ninos|ninas|hijos|hijas|hijo|hija|nietos")
	hourOut = lang.NewPhrases("clase|clases|escuela|colegio|reunion|junta es|empieza|empiezan|termina|terminan? a|como|sobre",
		"tengo|mi|al|entro|del trabajo es|empieza|termina? a|como|sobre", "salgo|salimos|entro|entra|termino del|de|a? la|el? _? a|como|sobre")
	todayOut = lang.NewPhrases("por", "todo|mas para?", "como esta|estas|estan|va|le?")

	wanting = lang.NewPhrases("agendar|agenda|agende|agendo|agendarme|reservar|reserva|reserve|reservo|programar|programa|programe|hacer|hacerme|sacar|pedir|apartar|poner",
		"quiero|quisiera|necesito|queria|prefiero|gustaria|encantaria|busco")
	taking = lang.NewPhrases("quiero|quisiera|tomo|prefiero|queria|agendo|reservo|agendar|reservar|tomar|necesito")
	theirs = lang.NewPhrases("tengo|tenemos|tenia ya? una|un|mi|la?")

	otherOnes = []string{"opcion", "horario", "visita", "cita", "piso"}
	counted   = []string{"dolar", "dolares", "peso", "pesos", "euro", "euros", "$", "€", "%", "minuto", "minutos", "hora", "dia", "dias", "semana", "semanas",
		"mes", "meses", "ano", "anos", "persona", "personas", "nino", "ninos", "nina", "ninas", "hijo", "hijos", "hija", "hijas", "adultos", "cita", "citas",
		"visitas", "veces", "vez", "dientes", "muelas"}
	notCounted = []string{"gracias", "es", "nos", "pues", "entonces", "lunes", "martes", "miercoles", "jueves", "viernes"}
	labels     = []string{"el", "del", "al", "dia", "numero", "opcion", "calle", "avenida", "carrera", "apartamento", "piso", "casa", "$", "€"}
	filler     = []string{"a", "ver", "eh", "este", "pues", "si", "ok", "okay", "bueno", "bien", "claro", "mejor", "tal", "vez", "quizas", "por", "favor",
		"seria", "entonces", "esta", "perfecto", "gracias", "digamos", "como"}
)

// Days are named, relative or of the month.
func (spanish) Days(s lang.Sentence, c lang.Calendar) []lang.Mention {
	var out []lang.Mention
	add := func(from, to, weekday int, date bool) {
		if end := s.Forth(to, "de", "la", "proxima", "que", "viene", "semana"); s.After(to, nextWeek) {
			weekday, to = c.NextWeek(weekday), end
		} else if s.Before(from, nextWeekOn) {
			weekday = c.NextWeek(weekday)
		}
		if s.After(to, dayPart) {
			to += 3
		}
		if s.After(to, coming) {
			to += 2
		}
		habit := s.Is(from-1, "los") || s.Is(from, "sabados", "domingos")
		out = append(out, lang.Mention{Kind: lang.Day, From: from, To: to, Weekday: weekday, Date: date, Habit: habit})
	}
	relative := func(from, to, days int) {
		if weekday, ok := c.In(days); ok {
			add(from, to, weekday, false)
		}
	}
	for i := 0; i < len(s); i++ {
		if d := weekday(s, i); d >= 0 {
			add(i, i+1, d, false)
			continue
		}
		switch {
		case s.Is(i, "hoy"):
			relative(i, i+1, 0)
		case s.Is(i, "pasado") && s.Is(i+1, "manana"):
			relative(i, i+2, 2)
			i++
		case s.Is(i, "manana") && !(s.Stop(i) == 0 && s.Is(i-1, "la", "esta")): // "la mañana" is the morning
			relative(i, i+1, 1)
		default:
			day, month, digits, to := date(s, i)
			if to == 0 {
				continue
			}
			if weekday, ok := c.On(day, month, digits || afterDay(s, i)); ok {
				add(i, to, weekday, true)
			}
			i = to - 1
		}
	}
	return c.Place(s, lang.MergeDays(s, out, "el", "dia"), far)
}

// afterDay says that the date at i is of the weekday before it: "el lunes primero".
func afterDay(s lang.Sentence, i int) bool {
	start := s.Back(i, "el", "dia")
	return s.Stop(start) == 0 && weekday(s, start-1) >= 0
}

var far = lang.Far{
	Always: lang.NewPhrases("del|el proximo|otro mes|ano", "del|el mes|ano que viene|entra", "del|el mes|ano proximo|siguiente",
		"en|dentro de? dos|tres|cuatro|cinco|seis|2|3|4|5|6 semanas|meses", "en|dentro de? una|un semana|mes", "en|dentro de? unas|unos semanas|meses",
		"en|dentro de? quince|15 dias", "despues de las|la|el? fiestas|vacaciones|pascua|verano|reyes", "despues del verano", "no este|esta",
		"en primavera|verano|otono"),
	Months: months,
	In:     lang.NewPhrases("en|de"),
	Feasts: []lang.Feast{
		{After: lang.NewPhrases("despues de la? navidad"), Month: 12, Day: 25},
		{After: lang.NewPhrases("despues del? ano nuevo", "despues de ano nuevo"), Month: 1, Day: 1},
	},
	Around: lang.NewWords("a la las el un los por de en manana tarde noche am pm para primer pero sino"),
	Number: isNumber,
}

var (
	dayPart = lang.NewPhrases("por|en|a|de la manana|tarde|noche")
	coming  = lang.NewPhrases("que viene")

	nextWeek   = lang.NewPhrases("de la proxima semana", "de la semana que viene|entra", "de la semana proxima", "la proxima semana")
	nextWeekOn = lang.NewPhrases("la proxima semana el?", "la semana que viene el?")
)

func weekday(s lang.Sentence, i int) int {
	if s.Is(i, "sabados", "domingos") {
		return slices.Index(weekdays, strings.TrimSuffix(s.Text(i), "s"))
	}
	return slices.Index(weekdays, s.Text(i))
}

// date reads "25" after "el", "del", "al", "día" or a weekday, "25 de diciembre" or "diciembre 25", at i. When there is none, to is 0.
func date(s lang.Sentence, i int) (day, month int, digits bool, to int) {
	if month = monthAt(s, i); month > 0 {
		day, digits, to = dayNumber(s, i+1)
		if to == 0 || s.Stop(i+1) != 0 || day > 31 || countedAt(s, to) || s.After(to, timeAfter) {
			return 0, 0, false, 0
		}
		return day, month, digits, to
	}
	if day, digits, to = dayNumber(s, i); to == 0 || day > 31 {
		return 0, 0, false, 0
	}
	if s.Stop(to) == 0 {
		next := to
		if s.Is(next, "de") {
			next++
		}
		if month = monthAt(s, next); month > 0 {
			return day, month, digits, next + 1
		}
		if s.After(to, nextMonth) {
			return day, lang.NextMonth, digits, to + 3
		}
	}
	if s.Stop(i) != 0 || slices.Contains(ordinals, s.Text(i)) && !afterDay(s, i) || countedAt(s, to) || s.Stop(to) == 0 && s.Is(to, otherOnes...) {
		return 0, 0, false, 0 // "el primero" points at an option
	}
	switch {
	case s.Is(i-1, "el", "del", "al", "dia"), slices.Contains(ordinals, s.Text(i)):
	case weekday(s, i-1) >= 0 && day > 12 && !s.After(to, timeAfter): // "el viernes 10" can be an hour, and "el viernes 25" can't
	default:
		return 0, 0, false, 0
	}
	return day, 0, digits, to
}

var (
	timeAfter = lang.NewPhrases("y", "horas|h|hs|hrs", "en punto", "am|pm", "de la manana|tarde|noche")
	nextMonth = lang.NewPhrases("del proximo mes", "del mes que viene", "del mes proximo")
)

func monthAt(s lang.Sentence, i int) int {
	if s.Is(i, "setiembre") {
		return 9
	}
	return slices.Index(months, s.Text(i))
}

// dayNumber reads "25", "veinticinco" or "primero" at i. When there is none, to is 0.
func dayNumber(s lang.Sentence, i int) (day int, digits bool, to int) {
	if n, ok := s.Number(i); ok {
		return n, true, i + 1
	}
	if n := slices.Index(ordinals, s.Text(i)); n > 0 {
		return n, false, i + 1
	}
	if day, to = numberWord(s, i); day < 1 {
		return 0, false, 0
	}
	return day, false, to
}

// numberWord reads a number up to 59 at i. When there is none, to is 0.
func numberWord(s lang.Sentence, i int) (n, to int) {
	if n = slices.Index(numbers, s.Text(i)); n >= 0 {
		return n, i + 1
	}
	if ten := slices.Index(tens, s.Text(i)); ten > 0 {
		if one := slices.Index(numbers, s.Text(i+2)); s.After(i+1, and) && one > 0 && one < 10 {
			return ten*10 + one, i + 3
		}
		return ten * 10, i + 1
	}
	return 0, 0
}

var and = lang.NewPhrases("y")

// countedAt says that the number before i is of something: "2 personas" or "10 por ciento".
func countedAt(s lang.Sentence, i int) bool {
	return s.Stop(i) == 0 && s.Is(i, counted...) || s.After(i, percent)
}

var percent = lang.NewPhrases("por ciento")

// Times have a marker, or are a bare number.
func (spanish) Times(s lang.Sentence, days []lang.Mention) []lang.Mention {
	return s.Corrected(lang.ScanTimes(s, days, timeAt), corrections...)
}

// Words that change a time for another: "a las nueve, perdón, diez".
var corrections = []string{"perdon", "perdona", "perdone", "no", "espera", "espere", "digo", "mejor", "quiero", "decir", "disculpa", "disculpe", "bueno", "eh", "ay", "o"}

// timeAt reads the time at i. A To beyond i without a time says how much isn't one.
func timeAt(s lang.Sentence, i int) (lang.Mention, bool) {
	// Days leaves out a date it can't place, and its number is still not a time.
	if _, _, _, to := date(s, i); to > 0 {
		return lang.Mention{To: to}, false
	}
	m := lang.Mention{Kind: lang.Time, From: i, To: i + 1}
	if s.Is(i, "mediodia") || s.Is(i, "medio") && s.Is(i+1, "dia") {
		m.Hour, m.Half = 12, lang.Afternoon
		if s.Is(i, "medio") {
			m.To++
		}
		return m, true
	}
	if hour, minute, to := toTheHour(s, i); to > 0 {
		m.Hour, m.Minute, m.To = hour, minute, to
		return half(s, m), true
	}
	hour, minute, to := hourAt(s, i)
	if to == 0 {
		return lang.Mention{}, false
	}
	m.Hour, m.Minute, m.To = hour, minute, to
	article := s.Stop(i) == 0 && s.Is(i-1, "la", "las")
	lead := i
	if article {
		lead--
		m.From--
	}
	marked := s.Stop(lead) == 0 && (article && s.Is(lead-1, "a", "para", "sobre", "hacia", "tipo", "como") || s.Is(lead-1, "tipo") ||
		s.Is(lead-1, "a") && slices.ContainsFunc(s[:lead], moves))
	said := strings.Contains(s.Text(i), ":") // more than a bare number
	_, _, compact := s.Compact(i, "en", "desde")
	if minute, to, sure := minuteAfter(s, m.To, article); to > 0 && !said && !compact && !s.Before(m.From, between) {
		if minute < 0 {
			minute += 60
			m.Hour = (hour+10)%12 + 1
		}
		m.Minute, m.To, said = minute, to, sure
	}
	minutes := m.To > i+1
	if s.After(m.To, sharp) {
		m.To += 2
		said = true
	}
	if s.After(m.To, inHours) {
		if !article && hour < 13 { // "dos horas" is how long
			return m, false
		}
		m.To++
		said = true
	}
	m = half(s, m)
	m.Weak = !marked && !said && m.Half == lang.NoHalf
	switch {
	// Three more numbers around it make it a piece of something longer, such as a phone number.
	case m.Weak && (s.Is(i-1, counters...) || s.Before(m.From, ofThem) || article && hour <= 4 && s.After(m.To, plural)):
		return m, false // "cualquiera de los dos", "las dos me sirven"
	case hour < 1 || hour > 23, s.Stop(i) == 0 && s.Is(i-1, labels...), countedAt(s, m.To), s.Extra(i, m.To, isNumber) >= 3:
		return m, false
	case s.Is(i, "una") && !article && !minutes: // "una limpieza"
		m.Weak = m.Weak || m.To == i+1
		return m, s.Alone(i, m.To, filler...)
	case s.Is(i, "una") && article:
		m.Weak = false
	case m.Weak && s.Stop(m.To) == 0 && strings.HasSuffix(s.Text(m.To), "s") && !s.Is(m.To, notCounted...):
		return m, false // "dos cosas"
	}
	return m, true
}

var (
	counters = []string{"los", "esos", "estos", "esas", "estas", "ambos", "ambas", "somos", "son", "otros", "otras", "vamos"}
	ofThem   = lang.NewPhrases("cualquiera|ninguna|una|alguna|ambas|primera|segunda|ultima|otra de")
	plural   = lang.NewPhrases("me|nos|te|le? quedan|sirven|van|vienen|estan|son|funcionan|gustan|convienen")
	between  = lang.NewPhrases("entre") // "entre las 9 y 11" is not 9:11
	sharp    = lang.NewPhrases("en punto")
	inHours  = lang.NewPhrases("horas|h|hs|hrs")
	toHour   = lang.NewPhrases("para la|las")
)

// hourAt reads an hour in words or digits at i. When there is none, to is 0.
func hourAt(s lang.Sentence, i int) (hour, minute, to int) {
	if h, m, ok := s.Clock(i); ok {
		return h, m, i + 1
	}
	if h, m, ok := s.Compact(i, "en", "desde"); ok {
		return h, m, i + 1
	}
	if n, ok := s.Number(i); ok {
		return n, 0, i + 1
	}
	if s.Is(i, "una") {
		return 1, 0, i + 1
	}
	if n := slices.Index(numbers, s.Text(i)); n > 1 && n < 24 {
		return n, 0, i + 1
	}
	return 0, 0, 0
}

// toTheHour reads "cuarto para las tres" and "diez para las tres" at i. When there is none, to is 0.
func toTheHour(s lang.Sentence, i int) (hour, minute, to int) {
	if !s.After(i+1, toHour) || !s.Is(i, "cuarto", "cinco", "diez", "veinte", "veinticinco") || s.Is(i-1, "la", "las", "el", "y") {
		return 0, 0, 0
	}
	hour, _, to = hourAt(s, i+3)
	if to == 0 || hour < 1 || hour > 12 {
		return 0, 0, 0
	}
	minute = 45
	if n := slices.Index(numbers, s.Text(i)); n > 0 {
		minute = 60 - n
	}
	return (hour+10)%12 + 1, minute, to
}

// minuteAfter reads the minutes that follow an hour at i, below zero for "menos cuarto". When there are none, to is 0.
// Sure is false for minutes that don't make it a time by themselves, since "dos y diez" can be two numbers.
func minuteAfter(s lang.Sentence, i int, article bool) (minute, to int, sure bool) {
	if s.Stop(i) != 0 {
		return 0, 0, false
	}
	joined := s.Is(i, "y", "con", "menos")
	at := i
	if joined {
		at++
		if s.Stop(at) != 0 {
			return 0, 0, false
		}
	}
	n, to := numberWord(s, at)
	digits := false
	if d, ok := s.Number(at); ok {
		n, to, digits = d, at+1, true
	}
	switch {
	case s.Is(i, "y") && s.Is(at, "media"):
		return 30, at + 1, true
	case joined && s.Is(at, "cuarto"):
		n, to = 15, at+1
	case !joined && s.Is(i, "cero"):
		if n, to = numberWord(s, i+1); to == 0 || n > 9 {
			return 0, 0, false
		}
		return n, to, true
	case to == 0 || n < 1 || n > 59 || countedAt(s, to):
		return 0, 0, false
	case !joined && (n < 10 || !article && (n%5 != 0 || digits && n%15 != 0)): // "diez once doce" is a list
		return 0, 0, false
	case s.Is(i, "menos") && n > 30, joined && !article && n%5 != 0:
		return 0, 0, false
	}
	if s.Is(i, "menos") {
		n = -n
	}
	return n, to, !joined || article || s.Is(at, "cuarto") || n >= 15
}

var (
	halfAfter = lang.NewPhrases("de|en|por la manana|tarde|noche|madrugada")
	halfDay   = lang.NewPhrases("de|en|por la _")
	atNoon    = lang.NewPhrases("del mediodia")
	halfThat  = lang.NewPhrases("la|esta _")
)

// half reads the half of the day around a time: "las 2 de la tarde", "las 9 del viernes por la mañana", "por la tarde a las 2".
func half(s lang.Sentence, m lang.Mention) lang.Mention {
	at := m.To
	switch {
	case s.Stop(at) == 0 && s.Is(at, "am"):
		m.Half, m.To = lang.Morning, at+1
		return m
	case s.Stop(at) == 0 && s.Is(at, "pm"), s.After(at, atNoon):
		m.Half, m.To = lang.Afternoon, at+1
		if s.Is(at, "del") {
			m.To++
		}
		return m
	case s.After(at, halfAfter):
		m.Half, m.To = partOfDay(s.Text(at+2)), at+3
		return m
	}
	if s.Stop(at) == 0 {
		if s.Is(at, "del", "el", "de") && s.Stop(at+1) == 0 {
			at++
		}
		if (weekday(s, at) >= 0 || s.Is(at, "manana")) && s.After(at+1, halfDay) {
			m.Half = partOfDay(s.Text(at + 3))
		}
	}
	if before := s.Back(m.From, "a", "como", "sobre"); m.Half == lang.NoHalf && s.Before(before, halfThat) {
		m.Half = partOfDay(s.Text(before - 1))
	}
	return m
}

func partOfDay(word string) lang.Half {
	switch word {
	case "manana", "madrugada":
		return lang.Morning
	case "tarde":
		return lang.Afternoon
	case "noche":
		return lang.Night
	}
	return lang.NoHalf
}

func isNumber(word string) bool {
	return slices.Contains(numbers, word) || slices.Contains(tens, word)
}

// moves says that a word is about changing a visit.
func moves(w lang.Word) bool {
	return slices.ContainsFunc([]string{"cambi", "reprogram", "reagend", "adelant", "atras", "pospon", "aplaz"},
		func(stem string) bool { return strings.HasPrefix(w.Text, stem) }) || shifts(w)
}

// shifts says that a word is about moving a visit to somewhere, which it needs to say: "pasar mi cita del jueves a las 11".
func shifts(w lang.Word) bool {
	return strings.HasPrefix(w.Text, "mover") || strings.HasPrefix(w.Text, "muev") ||
		slices.Contains([]string{"pasar", "pasarla", "pasarme", "pasa", "pase", "pasamos", "correr", "correrla"}, w.Text)
}

// Refused is a value the caller turns down. A "no" does it from behind, and from the front only with a "sino".
func (spanish) Refused(s lang.Sentence, m lang.Mention) (before, after bool) {
	start := s.Back(m.From, articles...)
	before = s.Before(start, refusedBefore) && !s.Before(start, about) ||
		m.Kind == lang.Choice && (s.Before(start, unwanted) || s.Is(m.From-1, "no") && s.Stop(m.From) == 0 && start > 1) ||
		s.Before(start, than) && slices.ContainsFunc(s[:start], prefers) ||
		s.Before(start, no) && (s.Stop(start-1) != 0 && start > 1 || said(s, start-1)) ||
		s.Before(start, no) && slices.ContainsFunc(s[m.To:], func(w lang.Word) bool { return w.Text == "sino" })
	if s.After(m.To, refusedAfter) {
		return before, true
	}
	if !s.Is(m.To, "no") {
		return before, false
	}
	if s.Stop(m.To) == 0 {
		return before, !s.After(m.To, noProblem)
	}
	// "El lunes. No tengo seguro" is another sentence, and "el lunes, ¿no?" asks for a yes.
	return before, s.Stop(m.To+1) != 0 && s[m.To].Stop != '?'
}

// said says that a value came before a "no" that isn't about it: "el martes pero no el lunes". In "el lunes no el martes",
// the "no" is about Monday.
func said(s lang.Sentence, no int) bool {
	return s.Is(no-1, "pero", "y", "si", "bien", "perfecto", "solo")
}

// outranked is a value that another one leaves without a say: the end of a range ("de lunes a viernes"), or what is less liked
// ("prefiero el lunes al viernes"). "Del lunes al martes" moves a visit, unless it says when they are free.
func outranked(s lang.Sentence, m lang.Mention, all []lang.Mention) bool {
	for _, o := range all {
		a, b := o, m
		if m.From < o.From {
			a, b = m, o
		}
		if o == m || o.Kind != m.Kind || a.To >= b.From && !(m.Kind == lang.Time && a.To == b.From-1) {
			continue
		}
		start := s.Back(a.From, "el", "la", "las", "a", "de", "del")
		if s.Is(a.To, "y") && s.Only(a.To, b.From, "y", "el", "las", "la") && s.Before(start, between) {
			return true
		}
		if !s.Is(a.To, "a", "al") || !s.Only(a.To, b.From, "a", "al", "el", "las", "la") {
			continue
		}
		if slices.ContainsFunc(s[:a.From], prefers) {
			return b == m
		}
		moved := slices.ContainsFunc(s[:a.From], moves) || slices.ContainsFunc(s[:a.From], func(w lang.Word) bool { return w.Text == "mi" })
		if moved || m.Kind == lang.Day && s.Is(a.From-1, "del") && s.Find(0, a.From, ranges) < 0 {
			continue
		}
		return s.Is(a.From-1, "de", "del") || m.Kind == lang.Day
	}
	return false
}

var ranges = lang.NewPhrases("cualquier*", "libre|libres", "disponible|disponibles", "disponibilidad", "todos|todas|todo", "abren|atienden|abierto", "algo")

func prefers(w lang.Word) bool {
	return slices.Contains([]string{"mejor", "prefiero", "preferiria", "preferimos", "antes", "mas"}, w.Text)
}

// Elsewhere is a visit they have, or their own life.
func (e spanish) Elsewhere(s lang.Sentence, m lang.Mention, all []lang.Mention, things []lang.Sentence) bool {
	start := s.Back(m.From, "el", "la", "las", "a", "al", "de", "del")
	if s.Before(start, outside) || s.After(m.To, busy) || m.Kind == lang.Time && (s.Before(start, atLeast) || s.After(m.To, orMore)) {
		return true
	}
	if m.Kind == lang.Day {
		if s.Before(s.Back(m.From, "el", "los"), dayOut) || s.Is(m.From, "hoy") && s.Before(m.From, todayOut) {
			return true
		}
	} else {
		if s.Before(m.From, hourOut) {
			return true
		}
		for _, d := range all { // "las 10 al viernes a las 11": the new time can only come after the new day
			if d.Kind == lang.Day && d.From > m.From && s.Is(d.From-1, "al") {
				return true
			}
		}
	}
	return outranked(s, m, all) || e.visit(s, m, things)
}

var (
	// A time that only starts or ends when they can.
	atLeast = lang.NewPhrases("a partir de", "a partir")
	orMore  = lang.NewPhrases("o mas tarde|temprano", "o despues|antes", "en adelante")
	mine    = lang.NewPhrases("mi")
)

// visit says that the value names a visit they have: "mi cita del jueves", "la cita de las 10" or "tengo una cita el jueves".
func (spanish) visit(s lang.Sentence, m lang.Mention, things []lang.Sentence) bool {
	start := s.Back(m.From, links...)
	if s.Before(m.From, mine) {
		return !s.Before(m.From-1, wanting)
	}
	has := func(words ...string) bool {
		return slices.ContainsFunc(s[start:m.From], func(w lang.Word) bool { return slices.Contains(words, w.Text) })
	}
	changes := slices.ContainsFunc(s[:m.From], moves)
	cancels := slices.ContainsFunc(s[:m.From], func(w lang.Word) bool { return strings.HasPrefix(w.Text, "cancel") })
	towards := has("al", "para") || has("a") || m.Kind == lang.Time && s.Is(m.From-1, "a")
	if towards && changes {
		return false // "cambiar mi cita al viernes"
	}
	of := s.Is(m.From-1, "de", "del") || s.Is(m.From-2, "de") && s.Is(m.From-1, "el")
	if of && (changes || cancels) && s.Is(s.Back(m.From, "de", "del", "el")-1, "la") {
		return true // "cambiar la del jueves"
	}
	end := start
	if s.Is(end-1, "dental", "medica", "programada", "agendada", "anterior", "actual") {
		end--
	}
	for _, to := range []int{start, end} {
		if s.Stop(start) != 0 {
			break // "Tengo turno. El miércoles."
		}
		for from := to - 1; from >= 0 && from >= to-6; from-- {
			if !(s.Is(from, visits...) && to == from+1 || s.Named(from, to, things)) {
				continue
			}
			if s.Before(from, theirs) {
				return true
			}
			owner := from - 1
			if s.Stop(from) == 0 && !s.Is(owner, "mi", "la", "una") {
				owner-- // "mi próxima cita"
			}
			if s.Stop(owner+1) != 0 || s.Stop(from) != 0 {
				continue
			}
			if s.Is(owner, "mi", "mis", "nuestra") {
				return !s.Before(owner, wanting)
			}
			if s.Is(owner, "la") && of {
				return changes || cancels || m.Kind == lang.Day && !s.Before(owner, taking)
			}
		}
	}
	return false
}

// Joined is a list: "no puedo el lunes ni el martes".
func (spanish) Joined(s lang.Sentence, a, b lang.Mention) bool {
	return s.Is(a.To, "o", "y", "ni") && s.Only(a.To, b.From, append([]string{"o", "y", "ni"}, articles...)...)
}

// Linked is one moment: "mi cita del jueves a las 10".
func (spanish) Linked(s lang.Sentence, a, b lang.Mention, last bool) bool {
	if !s.Only(a.To, b.From, "a", "de", "del", "el") {
		return false
	}
	return !(last && b.Kind == lang.Time && s.Is(b.From-1, "a") && slices.ContainsFunc(s[:a.From], shifts))
}

// SayDay writes "lunes".
func (spanish) SayDay(day string) string {
	return strings.Fields("lunes martes miércoles jueves viernes sábado domingo")[slices.Index(lang.Weekdays[:], day)]
}

// SayTime writes "las nueve", "la una y cuarto" or "las dos y media".
func (spanish) SayTime(hour, minute int) string {
	text := "las " + numbers[(hour+11)%12+1]
	if hour%12 == 1 {
		text = "la una"
	}
	switch minute {
	case 0:
		return text
	case 15:
		return text + " y cuarto"
	case 30:
		return text + " y media"
	}
	return text + " y " + minuteWords(minute)
}

func minuteWords(n int) string {
	if n < 30 {
		return strings.NewReplacer("dieciseis", "dieciséis", "veintidos", "veintidós", "veintitres", "veintitrés", "veintiseis", "veintiséis").Replace(numbers[n])
	}
	text := tens[n/10]
	if n%10 > 0 {
		text += " y " + numbers[n%10]
	}
	return text
}
