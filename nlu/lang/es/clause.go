package es

import (
	"slices"

	"github.com/fonoster/answr/nlu/lang"
)

// What a clause does with its values is read from its verbs, not from whole sentences. A verb after the value says it first
// ("el viernes puedo"), then a refusal, a reason, or a wish before it. Spanish leaves out who does it, so a clause that
// starts with an unknown verb ("llamé el lunes") gives a reason.

var (
	// "Puedo" and "quiero" start a request, unless they hang from what comes before: "no creo que pueda", "el lunes puedo".
	requests = lang.NewPhrases("puedo|podria|podemos|pueden|puede|tienen|hay|habra|quiero|quisiera|necesito|prefiero|digamos",
		"me gustaria", "que tal", "no me? pueden|tienen|hay")
	hangs = []string{"no", "que", "si", "me", "se", "nos", "te", "les", "lo", "la", "yo", "ya", "tambien", "solo",
		"solamente", "nunca", "creo", "y", "cuando", "donde", "como",
		"tampoco", "ahi", "no", "pero", "porque", "casi", "siempre", "sino", "aunque", "nada", "siempre"}

	denied = lang.NewPhrases("no|nunca|tampoco|jamas", "imposible", "dudo", "dificil", "complica*|complicado", "evit*",
		"muy|demasiado|poco|bastante|super|tan|ya|es temprano|tarde|pronto|justo|lejos",
		"mal|malo|lejos|peor|fatal|horrible|pesimo", "un caos|lio",
		"hubiera|habria *ado|*ido", "ni pensarlo|hablar|loca|loco|modo", "imposibilitad*")
	// A "no" that asks, that turns down something else, or that only corrects.
	allowed = lang.NewPhrases("no me|nos|se|te|les? pueden|tienen|tiene|tendran|tendra|tendria|tendrian|hay|habra|habria|podrian",
		"no te|le|les queda|quedan",
		"no hay|importa|molesta", "no es urgente|problema|molestia",
		"no tengo nada|problema|inconveniente|preferencia|apuro|prisa",
		"no puedo esperar", "no me? importa|molesta", "no esta|estaria|es mal|problema|urgente",
		"no el|la|las|los|a|al|mejor|perdon|digo|dije|espera|espere|quiero decir?",
		"no se si?", "si no", "por que no", "no solo|solamente", "sin problema", "muy bien")
	statement = lang.NewPhrases("no le|les queda|quedan bien", "no tendria|tendrian tiempo", "no puede|podria ser",
		"no quiero|quiere", "no es opcion|posible", "no hay forma|manera|modo")

	reasons = lang.NewPhrases("tengo|tenemos que|clase|clases|trabajo|escuela|reunion|cita|turno|boda|viaje|visita|visitas|planes|algo|examen|examenes|compromiso|fiesta|a",
		"tengo|tenemos un|una|otro|otra|mi|el|la|los|mucho|mucha|unos|unas _", "mi|mis|su|el|la|los|las _ tiene|tienen",
		"necesita|necesitan el|la|los|las|mi|su",
		"estoy|estamos|esta|estan|estare|estaremos|estuve|estuvo|ando de|en|fuera|ocupad*|trabajando|viajando|cerrad*|anotad*|agendad*|programad*|apuntad*|citad*|esperando|llen*|con|ahi|alla|aca",
		"me|nos|la|lo|estoy|quede|tienen|tiene|tengo|tenemos anot*|agendad*|agendaron|agendo|programad*|programaron|apunt*|citad*|citaron|dieron",
		"habia|habiamos|he|hemos|ha|han _", "se? suponia", "trabajo|trabajamos|trabaja|trabajan",
		"viajo|viajamos|viaja|viajan|vuelo|volamos", "vacaciones|boda|funeral|cumpleanos|feriado|festivo",
		"salgo|salimos|salen de|a|del|para", "iba|ibamos|volvia|volviamos|regresaba|regresabamos",
		"vuelvo|volvemos|vuelve|regreso|regresamos|regresa", "sale de|del", "a mi|su nombre",
		"movieron|cambiaron|pasaron", "me|nos tiene|tienen", "mi|el|la|su|tu _ dice|decia|dijo|indica", "cancel*",
		"me|nos|le toca", "oper*", "termino|terminamos|termina|terminan",
		"empiezo|empieza|empezamos|empiezan|empezo|empece|comienz*|comenz*",
		"recog*|recojo", "almuerzo|almorzamos|desayuno|ceno|cenamos", "llevo|llevamos a|al", "cumplo|cumple",
		"me|se|nos opera|operan|operaron|casa|caso|muda|mudo|mudamos",
		"voy|vamos|va|van a|al|de", "me|nos voy|vamos", "cierran", "nos vemos")
	willing = lang.NewPhrases("me|nos voy|vamos con|por", "voy|vamos a ir|querer|poder|necesitar|tomar|agendar|preferir|elegir",
		"voy|vamos a estar libre|libres|disponible|disponibles")
	offers = lang.NewPhrases("libre|libres", "disponible|disponibles", "disponibilidad", "tiempo", "chance", "espacio",
		"cupo", "ganas")

	// What anybody can want, or find good. "Mi mamá quiere el viernes" is a wish.
	wants = lang.NewPhrases("quiero|quiere|quieren|quisiera|quisieramos|queremos|queria|gustaria|encantaria|prefiero|preferiria|preferimos",
		"necesito|necesitamos|necesitaba", "necesita|necesitan un|una|cita|que|ir|venir",
		"puedo|podria|podemos|podriamos|puede|pueden|podrian|pueda|podre|podra",
		"agend*|reserv*|program*|apart*|pong*|ponga*|ponme|deme|denme|dame|anote*",
		"para *ar|*er|*ir un|una|otro|otra _",
		"*game|*eme|*dame|*same|*tame|*neme", "tenga|tengan|vamonos|vayamos|diria|diriamos|conform*", "como ve|ves",
		"dejel*|dejem*", "es|esta mas _", "acomoda*|cuadra*|calza*|encaja*|agrada*|agradec*",
		"facil|sencillo|tranquilo|maravilla",
		"sirve|sirven|funciona|funcionan|conviene|convienen|queda|quedan|quedaria", "me|nos|te|le|les va|van|viene|vienen",
		"bien|perfecto|mejor|ideal|excelente|genial|libre|libres|disponible|disponibles|posible|conveniente",
		"hay|habra|habria|tienen|tiene|tendran|tendra|tendria|tendrian",
		"ser|seria|sea|fuera|digamos|digo|dije|decia|creo|supongo|pienso",
		"me|nos despiert*", "que tal", "esperaba|pensaba|buscaba|busco", "tomo|quedo|elijo|escojo", "apunt*",
		"si|claro|dale|vale|ok|okay|bueno",
		"me|nos dijo|dijeron que viniera|volviera|fuera", "gusta|gustan|molesta|importa", "quise|quiero decir",
		"por favor", "solo|solamente|unicamente", "siempre",
		"tengo nada|tiempo|chance|espacio", "parece", "ahi estare|estaremos", "estare|estaremos ahi",
		"algo|alguna|algun|cualquier")
	// What the caller does about a visit. Done by somebody else, it is their plan: "mi mamá viene el viernes".
	acts = lang.NewPhrases("va|van|voy|vamos|ire|iria|iriamos", "ir|venir|atender*|pasar|verme|vean|ven",
		"me|nos da|das|dan", "cambi*|muev*|mover*|pase|paseme|pasame|pasar*|reprogram*|reagend*|adelant*",
		"volver|volviera|vuelva|viniera|venga")
	wishes = slices.Concat(wants, acts)
	// What only the office does. "Llaman el lunes" can be anybody.
	office = lang.NewPhrases("abren|atienden|trabajan", "esta|estan|sigue|siguen abiert*",
		"el|la doctor|doctora|dentista viene|esta|atiende|trabaja")
	dayOff = lang.NewPhrases("es mi|nuestro dia libre") // an offer, unless another day is wanted
	// Words that start a clause without being its verb.
	fillers = append([]string{"un", "una", "unos", "para", "por", "de", "del", "al", "a", "en", "con", "y", "e", "o",
		"ni", "no", "pero", "entonces", "asi", "que", "cual", "cuando", "como", "tal", "vez", "quizas",
		"quiza", "tambien", "mas", "menos", "casi", "temprano", "tarde", "ahora", "este", "esta", "ese", "esa",
		"proximo", "proxima", "algo", "nada", "primero", "hola", "oiga", "oye", "mire", "disculpe", "disculpa",
		"perdon", "gracias", "buenos", "buenas", "buen", "dia", "dias", "tardes", "noches", "eh", "este", "pues",
		"bueno", "ay", "ah", "aja", "aunque", "sea", "desde", "hasta", "entre", "sobre", "tipo", "es", "seria",
		"aqui", "ahi", "o", "medio", "cada", "todos", "todas", "ambos", "ambas", "cuarto", "faltan", "espere", "espera",
		"sin", "excepto", "salvo", "sino", "lugar", "horario", "turno", "cita", "consulta", "visita", "hora",
		"dentista", "doctor", "doctora", "semana", "mes", "mismo", "eso", "igual", "sale", "vale",
		"despues", "navidad", "ano", "nuevo", "fiestas"}, slices.Concat(numbers, months)...)
	owners = []string{"mi", "mis", "el", "la", "los", "las", "su", "nuestro", "nuestra", "alguien", "nadie", "yo",
		"ella", "ellos", "ustedes", "me", "se", "nos", "te", "le", "les", "lo"}

	// "Pero está bien" takes a refusal back.
	accepted = lang.NewPhrases("pero si|igual? esta bien", "pero me? si? sirve|funciona|acomoda|conviene",
		"pero si? puedo", "pero puedo ir")
	undecided = lang.NewPhrases("no se si?", "no estoy segura|seguro")
	conflict  = lang.NewPhrases("pero ya? trabajo|trabajamos",
		"pero ya? tengo que|clase|trabajo|planes|algo|otra|otro|un|una", "pero estoy|estamos|estare|voy _")

	// A clause of its own that turns down what came before: "pero no puedo".
	cannot = lang.NewPhrases("pero? no puedo|podria|podemos|podre ir|venir|hacerlo|llegar? ese? dia|hora?",
		"pero? no me? sirve|conviene|funciona|queda|va|viene bien?", "pero? me|se? es|queda? imposible",
		"pero? ese dia no puedo?", "pero? a? esa hora no puedo?")
)

// Opens is a connector or the start of a request.
func (spanish) Opens(s lang.Sentence, i int, all []lang.Mention) bool {
	switch {
	case s.Is(i, "si") && follows(all, i), s.Is(i, "pero", "porque", "entonces", "aunque", "sino"), s.Is(i, "asi", "ya", "puesto") && s.Is(i+1, "que"), s.Is(i, "o") && s.Is(i+1, "sea"):
		return true
	case s.Is(i, "y"):
		return s.After(i+1, requests) || s.Is(i+1, "nadie", "me", "se", "mi", "tengo", "estoy", "voy")
	}
	return s.After(i, requests) && !s.Is(i-1, hangs...) && !follows(all, i)
}

// follows says that a value ends right before i.
func follows(all []lang.Mention, i int) bool {
	return slices.ContainsFunc(all, func(m lang.Mention) bool { return m.To == i })
}

// Splits puts the words between two values with the first one, from its verb on, except what leads to the second.
func (spanish) Splits(s lang.Sentence, a, b lang.Mention) int {
	if !s.Only(a.To, b.From, "el", "la", "las", "los") && s.Only(a.To, b.From, "o", "y", "ni", "a", "al", "el", "la", "las", "los", "para", "hasta", "que", "del", "de", "en", "vez", "lugar", "antes", "sino") {
		return 0
	}
	lead := s.Back(b.From, "el", "la", "las", "los", "a", "al", "de", "del", "para", "por", "no", "ni", "pero", "y",
		"o", "mejor", "hasta", "desde", "antes", "como", "solo", "tambien", "que", "tal", "en", "este",
		"dia", "sino", "perdon", "digo", "es", "seria", "vez", "lugar")
	lead = max(lead, a.To)
	if s.Is(a.To, "no") && lead == a.To { // "el lunes no el martes"
		lead++
	}
	// "El viernes tengo una boda el lunes" can be either of the two, so both stay with the reason.
	if s.Find(a.To, a.To+1, reasons) == a.To && s.Stop(b.To) != 0 && s.Find(b.From-2, b.From, lang.NewPhrases("no")) < 0 {
		return 0
	}
	return lead
}

// Stance reads the verbs of a clause.
func (spanish) Stance(s lang.Sentence, c lang.Clause, in []lang.Mention, things []lang.Sentence) (lang.Stance, int) {
	if len(in) == 0 {
		if s.Whole(c, cannot) || s.Find(c.From, c.To, conflict) == c.From {
			return lang.Turned, c.From
		}
		if s.Whole(c, accepted) {
			return lang.Wanted, c.From
		}
		return lang.Open, 0
	}
	first, last := in[0].From, in[len(in)-1].To
	if at := refuses(s, c, c.From, first); at >= 0 {
		return lang.Turned, at
	}
	if at := s.Find(c.From, first, undecided); at >= 0 && len(in) > 1 && in[0].Kind == in[1].Kind {
		return lang.Because, at // "no sé si el lunes o el martes"
	}
	if s.Is(c.From, "si") && first > c.From+1 && !s.Is(c.From+1, "no") {
		return lang.Supposed, c.From
	}
	for i := in[0].To; i < c.To; i++ {
		if i < last && slices.ContainsFunc(in, func(m lang.Mention) bool { return m.From <= i && i < m.To }) {
			continue
		}
		switch {
		case refuses(s, c, i, i+1) == i:
			return lang.Turned, i
		case i == last && s.Stop(i) == 0 && s.Find(i, c.To, dayOff) == i:
			return lang.Supposed, i
		case i == last && s.Stop(i) == 0 && s.Find(i, c.To, office) == i && !s.Is(i+1, owners...): // "¿el lunes abren?"
			return lang.Wanted, i
		case i == last && s.Stop(i) == 0 && described(s, i, c):
			return lang.Supposed, i
		case because(s, i, c), i == last && s.Stop(i) == 0 && says(s, i, c):
			return lang.Because, i
		case s.Find(i, c.To, wishes) == i:
			// "Las diez puede ser muy temprano": the word that decides comes after the auxiliary.
			if at := refuses(s, c, i+1, c.To); at >= 0 && s.Is(i, "puede", "podria", "va", "van", "seria", "queda", "quedan", "quedaria", "me") {
				return lang.Turned, at
			}
			return lang.Wanted, i
		}
	}
	if asksYou(s, c.From, first) {
		return lang.Wanted, c.From
	}
	for i := c.From; i < first; i++ {
		if because(s, i, c) {
			return lang.Because, i
		}
	}
	if other(s, c.From, first, things) && s.Find(c.From, first, wants) < 0 {
		return lang.Because, c.From
	}
	if at := s.Find(c.From, first, wishes); at >= 0 {
		return lang.Wanted, at
	}
	if at := verb(s, c.From, first, things); at >= 0 {
		return lang.Because, at
	}
	if last < c.To && s.Stop(last) == 0 && !s.Is(last, fillers...) && !named(s, last, things) { // "el lunes llega mi hermana"
		return lang.Because, last
	}
	return lang.Open, 0
}

// because says that a reason starts at i, and not a plan to come or some free time.
func because(s lang.Sentence, i int, c lang.Clause) bool {
	return s.Find(i, c.To, reasons) == i && s.Find(i, c.To, offers) < 0 && s.Find(i, c.To, willing) != i
}

// says reads a verb right after a value that is about something else: "el lunes es mi aniversario", or "el viernes viene mi
// mamá", where who does it comes after the verb.
func says(s lang.Sentence, i int, c lang.Clause) bool {
	return s.Stop(i+1) == 0 && s.Is(i+1, owners...) &&
		(s.Is(i, "viene", "vienen", "va", "van") || s.Is(i, "es", "son") && s.Find(i, c.To, wishes) < 0 && refuses(s, c, i, c.To) < 0)
}

// described says that a value is something, in a word this package doesn't know: "el lunes es buenísimo". It can be praise.
func described(s lang.Sentence, i int, c lang.Clause) bool {
	return s.Is(i, "es", "son") && s.Stop(i+1) == 0 && !s.Is(i+1, owners...) && s.Find(i, c.To, reasons) < 0 &&
		s.Find(i, c.To, wishes) < 0 && refuses(s, c, i, c.To) < 0
}

// asksYou says that a clause asks what the office does, which Spanish says without "ustedes": "¿abren el lunes?".
func asksYou(s lang.Sentence, from, to int) bool {
	for from < to && (s.Is(from, fillers...) || s.Is(from, "ustedes", "me", "nos")) && s.Find(from, to, office) != from {
		from++
	}
	return s.Find(from, to, office) == from
}

// other says that somebody else does what the clause says: "mi mamá viene el viernes".
func other(s lang.Sentence, from, to int, things []lang.Sentence) bool {
	if s.Is(from, "porque") {
		from++
	}
	at := verb(s, from, to, things)
	return at >= 0 && (s.Is(at, "ella", "ellos", "alguien", "nadie") || at-2 >= from && s.Is(at-2, owners...) && !s.Is(at, "era"))
}

// refuses finds a refusal whose first word is in the range.
func refuses(s lang.Sentence, c lang.Clause, from, to int) int {
	for i := from; i < to; i++ {
		if s.Find(i, c.To, denied) != i || s.Is(i, "no") && i+1 >= c.To { // Refused reads the "no" at the end
			continue
		}
		start := i
		for start > c.From && s.Is(start-1, "si", "por", "que") {
			start--
		}
		if s.Find(start, i+1, allowed) >= 0 && s.Find(i, c.To, statement) != i || s.Find(i, c.To, allowed) == i && s.Find(i, c.To, statement) != i {
			continue
		}
		return i
	}
	return -1
}

// verb finds a verb this package doesn't know: a word at the start that isn't a small one, or one after who does it, as in
// "mi hija canta el jueves".
func verb(s lang.Sentence, from, to int, things []lang.Sentence) int {
	start := from
	for start < to && s.Is(start, fillers...) && !s.Is(start, "un", "una", "para", "con", "de") {
		start++
	}
	lead := s.Back(to, "el", "la", "las", "los", "a", "al", "de", "del", "para", "por", "en", "este", "como")
	does := start + 2 // "mi hija llega", or "el avión de mi hija llega"
	if s.Is(does, "de", "del") {
		does += 2
		if s.Is(does-1, owners...) {
			does++
		}
	}
	switch {
	case start >= lead || s.Is(start, fillers...) || named(s, start, things) || named(s, start+1, things):
		return -1
	case !s.Is(start, owners...):
		return start
	case start+1 < lead && s.Is(start, "me", "se", "nos", "te", "le", "les", "lo", "alguien", "nadie", "yo", "ella", "ellos", "ustedes"):
		return start
	case does < lead && (!s.Is(does, fillers...) || s.Is(does, "sale")): // "mi hija sale", but "sale, a las tres"
		return start + 2
	}
	return -1
}

// named says that the word at i starts the name of a visit or of what it is for.
func named(s lang.Sentence, i int, things []lang.Sentence) bool {
	return s.Is(i, visits...) || slices.ContainsFunc(things, func(t lang.Sentence) bool {
		return len(t) > 0 && s.Is(i, t[0].Text, t[0].Text+"s", t[0].Text+"es")
	})
}
