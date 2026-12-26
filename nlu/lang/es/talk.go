package es

import (
	"regexp"
	"strings"

	"github.com/fonoster/answr/nlu/lang"
)

var talk = lang.Talk{
	Small: lang.NewWords(`eh em este ah oh ay hola sí si ok okay vale bueno pues claro por favor gracias muchas muy bien perfecto señor señorita es está esta eso esa ese el la los las
		un una y a de del en con para que me mi yo se le lo al quiero quisiera gustaría qué tal olvídelo olvídalo puedo puede podría entonces solo también creo adiós aquí ahí hay ser tengo buenos buenas días tardes noches día`),
	Clock:  lang.NewWords("uno dos tres cuatro cinco seis siete ocho nueve diez once doce quince treinta media cuarto mediodía punto horas hora am pm m eso menos"),
	Days:   lang.NewWords("hoy mañana pasado próximo próxima que viene este"),
	Parts:  lang.NewWords("mañana tarde noche"),
	Limits: lang.NewWords("o después despues antes hasta excepto salvo entre temprano mañanas tardes noches"),
	Within: lang.NewWords("la"),
	Since: lang.NewPhrases("duele|doliendo|dolia|molesta|molestando? desde ayer|anoche|antier|anteayer|hoy", "duele|doliendo|dolia|molesta|molestando? desde el lunes|martes|miercoles|jueves|viernes|sabado|domingo|fin",
		"duele|doliendo|dolia|molesta|molestando? desde esta manana|tarde|noche|semana", "duele|doliendo|dolia|molesta|molestando? desde hace un|una|dos|tres|cuatro|unos|unas dia|dias|semana|semanas|mes|meses"),
	Refuses: lang.NewPhrases("solo|solamente|unicamente|nada|excepto|salvo|sin|si|nunca|tampoco|ni|pero"),
	Needs:   lang.NewPhrases("puedo|puede|pueden|podemos|podria|podrian|podriamos|debo|debe", "necesito|necesita|necesitamos|quiero|quiere|queremos|quisiera", "me gustaria", "tengo|tiene|tenemos que", "hace falta"),
	Greets:  lang.NewWords("buenos buenas buen buena"),
	Called:  lang.NewWords("nombre apellido apellidos llamo nombre soy deletreo doble"),
	Cuts:    []string{"y", "pero"},
	Ors:     []string{"o", "u"},
	Details: lang.NewPhrases("cuanto|cuanta|cuantos|cuantas", "precio|precios|costo|costos|cuesta|cuestan|cobran|dura|duran|horario|horarios|caro|cara|explicar|explicarme"),
	About:   lang.NewPhrases("que|cual|cuales|cuando|donde|como|quien", "por|a que", "abren|abre|cierran|cierra|atienden|aceptan", "estan abiertos", "hay"),
	Maybe:   lang.NewPhrases("que tal", "que quise|queria decir", "que le|les parece", "que|a? dia|hora puedo|podria|podemos", "cuando|como puedo|podria|podemos", "hay algo|lugar|espacio|cupo|disponibilidad|cita|citas|turno|turnos"),
	Takes:   lang.NewPhrases("reservar|agendar|apartar|tomar|hacer|reservo|agendo|aparto|tomo|hagamos|reserveme|agendeme|aparteme|deme|dame|quiero|quisiera|necesito|prefiero"),
	That: lang.NewPhrases("una|uno", "eso|esa|ese", "lo|la|el mismo|misma", "la|lo quiero|tomo|reservo|agendo|aparto", "reservarla|reservarlo|agendarla|agendarlo|apartarla|apartarlo|tomarla|tomarlo|hacerla|hacerlo",
		"reservela|reservelo|agendela|agendelo|apartela|apartelo|reservemela|agendemela|apartemela"),
	After:   lang.NewWords("para el a tambien mejor entonces gracias y pero hoy manana este esta"),
	Openers: lang.NewWords("ah oh ay uy eh em este bueno pues mm okay ok vale hola perdon disculpe"),
	Yes:     lang.NewPhrases("si", "claro", "claro que si", "correcto", "asi es", "por supuesto", "por supuesto que si"),
	No:      lang.NewPhrases("no", "claro que no", "por supuesto que no"),
	Agree: lang.NewPhrases("okay|ok", "vale", "dale", "de acuerdo", "esta bien", "perfecto", "adelante",
		"por mi esta? bien|perfecto", "esta? bien|perfecto por|para mi", "me parece bien|perfecto", "me? suena bien|perfecto"),
	Polite: lang.NewPhrases("por favor", "muchas? gracias", "muy amable"),
	// "No" also goes before a verb, where it answers nothing: "no le escucho".
	Neither: lang.NewPhrases("no hay problema|prisa|cuidado", "no se|te preocupe|preocupes", "no pasa nada", "no importa", "no lo? se",
		"no me|te|le|lo|la|los? oigo|oi|escucho|escuche|entiendo|entendi", "no me? recuerdo|acuerdo", "no estoy seguro|segura", "no tengo idea"),
	Links: lang.NewPhrases("y", "o", "digo", "es que", "porque", "ademas", "tambien"),
	Joins: lang.NewPhrases("y"),
	Objects: lang.NewPhrases("excepto", "salvo", "menos", "a menos que", "solo si", "mal", "equivocado|equivocada|incorrecto|incorrecta", "depende", "tal vez", "quizas|quiza",
		"otro|otra dia|hora|fecha|horario", "prefiero|preferiria|prefiriera", "que|algo|algun|alguna mas|otra|otro", "que tal", "en vez|lugar", "no estoy seguro|segura",
		"dejeme|dejame", "tengo|necesito|quiero que? preguntar|preguntarle|revisar|consultar|pensar|pensarlo|checar|ver|hablar", "muy|demasiado caro|cara", "antes"),
	When: lang.NewPhrases("muy|mas|demasiado tarde|temprano|pronto|lejos", "tarde|manana|noche", "proxima semana", "semana|mes que viene"),
	Reasons: lang.NewPhrases("no podre|llegare|alcanzare|alcanzo|ire", "no puedo|podre|podemos|voy|vamos|alcanzo a? poder? ir|asistir|llegar|venir|estar ese|esa|a? dia|hora|esa|ahi?", "no puedo ese|esa|a dia|hora|esa hora?",
		"no me queda|conviene|sirve bien?", "ya no la|lo? necesito|quiero", "me surgio algo", "estoy|ando enfermo|enferma|ocupado|ocupada", "tengo que trabajar", "llamo|llamare|agendo|reservo luego|despues",
		"luego|despues llamo|agendo|reservo"),
	Changes:    lang.NewPhrases("solo|nomas cambie|cambiar", "cambiar|cambie|cambiarle el|la|mi dia|hora|fecha|nombre|servicio|horario|cita"),
	Turns:      lang.NewPhrases("pero", "no espere|espera"),
	TurnsFirst: lang.NewPhrases("espere|espera|espereme|esperame|esperese|esperate", "mejor", "aunque", "en realidad", "de hecho", "solo", "si"),
	Stays: lang.NewPhrases("no esta mal", "nada mal", "mejor asi", "no es|esta muy? tarde|temprano",
		"no hay|tengo ningun|ninguna|mas? preguntas|pregunta|dudas|duda|cambios|cambio|problema|problemas|inconveniente", "sin cambios|problema|problemas",
		"no necesito|quiero|falta nada mas?", "no necesito|quiero cambiar nada", "no me molesta|importa"),
	Approves: lang.NewPhrases("asi? esta|es? todo? muy? bien|mejor|perfecto|correcto|excelente", "asi", "me parece bien|perfecto"),
	Harmless: lang.NewPhrases("una cita", "me? quedo con esa|ese|eso", "la|lo tomo", "tomemos esa|ese|eso", "me suena bien|perfecto", "todo|eso|asi? me? esta|es|son|parece|suena todo? muy|mucho? bien|mejor|perfecto|correcto|excelente", "todo|asi queda todo? muy|mucho? bien|mejor|perfecto|correcto|excelente", "eso|es es? lo que yo? quiero|queria|necesito", "eso es todo?",
		"confirmela|hagalo|confirmelo",
		"para mi", "muy amable", "muchas? gracias", "gracias por todo|su|la ayuda?", "senorita|senor|senora", "eso es todo", "no se preocupe", "claro", "nada mas", "adelante"),
	Coming: lang.NewPhrases("reservela|reservemela|agendela|agendemela|apartela|reservelo|agendelo|reserve|agende",
		"puede|puedes reservarla|reservarlo|agendarla|agendarlo|apartarla|apartarlo", "apunteme|anoteme", "cuente conmigo", "ahi estare|estaremos", "eso|esa? me? queda|viene|va|funciona|sirve muy? bien|perfecto|excelente?", "puedo ir|asistir|llegar? ese|a? dia|hora|esa?"),
	Around: lang.NewWords("es son para el la los las a de con en por mi nombre y cita quiero quisiera bien perfecto"),
	Asks:   lang.NewPhrases("que", "cual|cuales|cuanto|cuanta|cuantos|cuantas|donde|cuando|como|quien", "a que hora", "hay|tienen|aceptan|puedo|se puede"),
	Holds:  lang.NewPhrases("algun|un|una? costo|cargo|multa|penalizacion|deposito", "me|nos cobran|cobraran|cobrarian|cuesta", "tengo que pagar", "pierdo el|mi|la"),

	Firm: lang.NewPhrases("adelante", "hagalo|hazlo|hagamoslo", "reservela|reservala|agendela|agendala|confirmela|confirmala|muevala|cancelela"),
	Conditions: lang.NewPhrases("si", "siempre que|y", "siempre y cuando", "a menos", "a no ser", "con tal", "condicion|condiciones", "mientras", "solo si|que|cuando", "en caso", "en cuanto", "hasta que",
		"despues|antes de? que", "cuando me|nos|sepa|hable|consulte|confirme|tenga|pueda", "suponiendo", "depende|dependiendo", "excepto|salvo|sin", "segun",
		"garantiza|garantizan|garantizado|prometa|promete|asegure|asegura|asegurese"),
	Doubts: lang.NewPhrases("solo|solamente|unicamente", "no", "nunca|nada|tampoco|ni", "supongo", "espero|ojala", "creo|pienso|quizas|quiza|probablemente|posiblemente", "tal|a vez|lo mejor", "pero|aunque|sino", "en realidad", "mejor",
		"espere|espera", "primero", "cambio|cambiar|cambiarla|cambiarlo|cambie", "cancelo|cancelar|cancele", "otro|otra|otros|otras|diferente", "verdad|cierto|correcto|bien", "todavia|aun", "por ahora", "porque|ya que",
		"costo|costos|cuesta|cuestan|costaria|precio|precios|pagar|pago|pagan|cobro|cobra|cobran|cobrar|cobrarme|cobrarian|cargo|cargos|tarifa|dinero|deposito|anticipo|reembolso|reembolsan|devuelven|devolucion|pesos|caro|extra|gratis",
		"cuanto es|sale|seria|va"), // money is settled before a write
	Points: lang.NewPhrases("esa|ese|eso|esas|esos|aquella", "es|fue|era esta|este|esto", "la|lo mia|mio|suya|suyo|nuestra|de", "mia|mio|suya|suyo", "cual|cuales", "de|para quien", "lugar|lugares|cupo|cupos|espacio", "cancelacion|cancelaciones",
		"la|lo|las|los toma|tome|tomar|lleva|lleve|usa|use|usar|puede|puedo|tiene|tenia", "tomarla|tomarlo|llevarla|usarla|usarlo|darsela|darselo|pasarsela", "tambien|ambas|ambos|seguro|segura|alguien|todo|todas|dos|sigue", "por que", "que dia|dias|fecha|fechas|nombre|nombres|servicio|servicios"),
	Wishes:  lang.NewPhrases("quiero|quisiera|necesito|prefiero|queremos|necesitamos|tengo|tenemos", "tiene|debe|deben|debera", "tienen que", "me gustaria", "puede|puedes|podria|podrias|podemos|podriamos|puedo", "que sea|haya|tenga|venga|me|no", "dejeme|dejame|digame|dime"),
	Reports: lang.NewPhrases("saber|sabe|sabes|decirme|digame|dime|preguntar|pregunto si", "puedo llevar|traer|estacionar|estacionarme|comer|beber|tomar|manejar|ir|venir"),

	// The pronoun is part of the verb: "cancelela". Or it comes before: "la puede cancelar".
	Requests: lang.NewPhrases("*ala|*ela|*alo|*elo|*arla|*arlo|*erla|*erlo|*irla|*irlo|*alas|*elas|*alos|*elos|*anla|*anlo|*enla|*enlo|*osla|*oslo|hazla|hazlo|ponla|ponlo",
		"la|lo quiero|quisiera|puede|puedes *ar|*er|*ir"),
	Alter: lang.NewPhrases("cambi*|modific*|corrig*|corregi*|ajust*", "me? la|lo? quiero|quisiera|puede|puedes? cambi*|modific*|corrig*|corregi*|ajust*"),
	Keeps: lang.NewPhrases("dej*|manten*|conserv*", "la|lo quiero|quisiera|puede|puedes? dej*|manten*|conserv*"),
	Wants: lang.NewPhrases("quiero|quisiera", "me gustaria", "puede|puedes"),
	Offers: lang.NewPhrases("y|entonces? me|te|se|le|les|nos? la|lo|las|los?",
		"y|entonces? quiere|quieres|desea|deseas|le|te? gustaria? que? me|te|se|le|les|nos? la|lo|las|los?",
		"esta bien si me|te|se|le|les|nos? la|lo|las|los?", "le|te parece bien? si me|te|se|le|les|nos? la|lo|las|los?", "puedo|procedo a?"),
	Verb: verbs, Does: lang.NewWords("hag"),
	Leads: lang.NewPhrases("quiero|quisiera|necesito|puede|puedes|podemos|podria|podrias|podriamos|prefiero", "me? la|lo? puede|puedes|podemos|podria|podrias|podriamos|quiero", "me gustaria", "vamos a"),
	Change: lang.NewPhrases("cambi*|muev*|mov*|pas*|pong* al", "cambi*|muev*|mov*|pas*|pong* a|para",
		"muevelo|muevela|muevalo|muevala|moverlo|moverla|pasalo|pasala|paselo|pasela|pasarlo|pasarla|ponlo|ponla|pongalo|pongala|ponerlo|ponerla",
		"mejor el|la|las"),
	Part:     lang.NewPhrases("cambi* el|la|mi dia|hora|fecha|nombre|servicio", "cambi*|muev*|mov*|pas* algo", "mejor otro|otra _"),
	Rest:     lang.NewPhrases("mas tarde|temprano", "mejor", "deje|deja|dejar|dejando|mantenga|mantener|conserve|conservar"),
	Another:  lang.NewPhrases("quiero|necesito|prefiero? otro|otra dia|hora|fecha|horario"),
	Suits:    lang.NewPhrases("me|nos? va|viene|queda|sirve|funciona|parece muy? bien|mejor|perfecto|excelente?", "esta|es|seria muy? bien|perfecto|excelente para? mi?"),
	Near:     lang.NewWords("el la las los a de para y en"),
	Farewell: lang.NewPhrases("adios", "hasta luego", "chao|chau|bye", "que tenga|tengas? un? buen|buena dia|tarde|noche"),
	Then:     lang.NewPhrases("ahi? nos vemos entonces|ahi"),
	Notes:    lang.NewPhrases("ah|bueno? okay|ok|vale|bueno|bien|perfecto|listo|dale|esta muy? bien? pues|entonces? muchas? gracias", "muchas? gracias"),
	SameDay:  lang.NewPhrases("el|ese? mismo dia", "deje|deja|dejar|mantener|mantenga el dia"),
	SameTime: lang.NewPhrases("la|esa? misma hora", "el? mismo horario", "deje|deja|dejar|mantener|mantenga la hora"),
	Nots:     lang.NewWords("no ni"),
	Bare:     lang.NewPhrases("dije|digo|quise|queria|quiero|prefiero|quisiera|necesito decir?", "que tal", "mejor|sino|entonces|seria|es|era|para|que|puede|ser|solo|tal|vez|quizas"),
	Meet:     lang.NewPhrases("ahi? nos vemos entonces|pronto|luego|ahi?", "hasta entonces|pronto|manana"),
	Done:     lang.NewPhrases("eso|esto es|seria todo", "es todo", "nada mas", "creo que eso es todo", "ya esta|termine|terminamos", "eso era todo", "ha sido muy amable", "todo bien|listo|perfecto", "asi? esta? todo? bien"),
	Fine:     lang.NewPhrases("todo esta? muy? bien|perfecto|correcto|listo"),
	Stressed: lang.NewWords("si se"),

	Unsure: lang.NewPhrases("no lo? se", "no estoy muy? seguro|segura", "ni idea", "no tengo ni? idea", "no sabria decirle|decirte?",
		"como usted? quiera|prefiera|diga", "lo que usted? quiera|prefiera|diga", "me da igual"),
	Hanging: lang.NewWords(`el la los las un una unos unas mi mis tu su sus nuestro nuestra este esta estos estas ese esa esos esas a al de del en con
		por para sin sobre entre desde hasta hacia como que cuando donde porque pero y e o u ni aunque mientras me te se le les nos lo
		es son era soy estoy voy quiero quisiera queria necesito tengo puedo llamo eh em pues bueno quizas solo ademas`),
	Stalls: lang.NewPhrases("dejeme|dejame ver|pensar|revisar|checar|mirar|consultar?", "vamos? a ver", "un momento|momentito|segundo|segundito|minuto|minutito",
		"permitame|espereme|esperame|espere|espera tantito?", "me gustaria", "podria", "podriamos", "querria", "tal vez", "saber|ver|se si"),
	Opens: lang.NewPhrases("o sea", "tengo una|otra pregunta|duda", "una pregunta", "me preguntaba", "mi "+kin, "usted? puede|podria|puedes|podrias", "creo", "sabe|sabes"),
	Ends: lang.NewPhrases("con esa|ese|eso", "lo que quiero|necesito", "si|asi|eso|esa|ese|esta|ya|cual es|son|era|soy|estoy|voy", "no puedo|quiero", "no no es",
		"lo|la|los|las quiero|necesito|tengo|puedo", "a? la una", "asi me llamo",
		"esta bueno"),

	Aside: lang.NewPhrases("un momento|momentito|segundo|segundito|minuto|minutito", "espereme|esperame|permitame|aguarde|aguanteme|aguantame", "espere|espera tantito|por"),
	// "Lista de espera" is for us.
	AsideAlone: lang.NewPhrases("espere|espera"),
	FirstName:  lang.NewPhrases("primer nombre", "nombre de pila"),
	Again: lang.NewPhrases("otra vez", "de nuevo", "una vez mas", "repetir|repetirme|repite|repita|repites|repetis|repiteme|repitame", "que me? dijo|dijiste|dijeron",
		"no lo|la|le|te? escuche|oi|entendi|escucho|oigo|entiendo", "no alcance a oir|escuchar|entender"),
	Pardon: lang.NewPhrases("perdon", "perdone|perdona", "disculpe|disculpa"),
}

// attached are the pronouns at the end of a verb: "cancélela", "resérvenosla".
var attached = regexp.MustCompile(`^(.+[aeiournz])(?:me|te|se|no|nos)?(?:la|lo|las|los)$`)

// verbs are the stems that a word can have, as a verb or as the noun of one, with and without its pronouns: "cancel" for
// "cancelo", "cancélela" and "cancelación".
func verbs(word string) []string {
	forms := []string{word}
	for m := attached.FindStringSubmatch(word); m != nil; m = attached.FindStringSubmatch(m[1]) {
		forms = append(forms, m[1], strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(m[1], "me"), "se"), "no"))
	}
	var out []string
	for _, form := range forms {
		stem := form
		if form == "haz" {
			stem = "hag"
		}
		for _, ending := range []string{"aciones", "acion", "ar", "er", "ir", "an", "en", "as", "es", "a", "e", "o"} {
			if cut, ok := strings.CutSuffix(form, ending); ok {
				stem = cut
				break
			}
		}
		// The spelling changes with the vowel, and some verbs change theirs: "busco" and "busque", "muevo" and "mover".
		for _, change := range [][2]string{{"qu", "c"}, {"gu", "g"}, {"hac", "hag"}, {"muev", "mov"}, {"pong", "pon"}, {"pid", "ped"}} {
			if cut, ok := strings.CutSuffix(stem, change[0]); ok {
				stem = cut + change[1]
			}
		}
		if len(stem) > 2 {
			out = append(out, stem)
		}
	}
	return out
}

func (spanish) Talk() *lang.Talk { return &talk }
