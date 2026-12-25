package es

import "github.com/fonoster/answr/nlu/lang"

var talk = lang.Talk{
	Openers: lang.NewWords("ah oh ay uy eh em este bueno pues mm okay ok vale hola perdon disculpe"),
	Yes:     lang.NewPhrases("si", "claro", "claro que si", "correcto", "asi es", "por supuesto", "por supuesto que si"),
	No:      lang.NewPhrases("no", "claro que no", "por supuesto que no"),
	Agree:   lang.NewPhrases("okay|ok", "vale", "dale", "de acuerdo", "esta bien", "perfecto", "adelante"),
	Polite:  lang.NewPhrases("por favor", "muchas? gracias"),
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
	Harmless: lang.NewPhrases("una cita", "me? quedo con esa|ese|eso", "la|lo tomo", "tomemos esa|ese|eso", "me suena bien|perfecto", "puede|puedes reservarla|reservarlo|agendarla|agendarlo|apartarla|apartarlo", "todo|eso|asi? me? esta|es|son|parece|queda|suena todo? muy|mucho? bien|mejor|perfecto|correcto|excelente", "eso|es es? lo que yo? quiero|queria|necesito", "eso es todo?",
		"reservela|reservemela|agendela|agendemela|apartela|confirmela|hagalo|reservelo|agendelo|confirmelo|reserve|agende", "me? queda|viene|va|funciona|sirve muy? bien|perfecto|excelente?",
		"para mi", "ahi estare|estaremos", "ahi nos vemos", "muy amable", "muchas? gracias", "gracias por todo|su|la ayuda?", "senorita|senor|senora", "eso es todo", "no se preocupe", "claro", "nada mas",
		"puedo ir|asistir|llegar? ese|a? dia|hora|esa?", "adelante"),
	Around:   lang.NewWords("es son para el la los las a de con en por mi nombre y cita quiero quisiera bien perfecto"),
	Asks:     lang.NewPhrases("que", "cual|cuales|cuanto|cuanta|cuantos|cuantas|donde|cuando|como|quien", "a que hora", "hay|tienen|aceptan|puedo|se puede"),
	Stressed: lang.NewWords("si se"),

	Unsure: lang.NewPhrases("no lo? se", "no estoy muy? seguro|segura", "ni idea", "no tengo ni? idea", "no sabria decirle|decirte?",
		"como usted? quiera|prefiera|diga", "lo que usted? quiera|prefiera|diga", "me da igual"),
	Hanging: lang.NewWords(`el la los las un una unos unas mi mis tu su sus nuestro nuestra este esta estos estas ese esa esos esas a al de del en con
		por para sin sobre entre desde hasta hacia como que cuando donde porque pero y e o u ni aunque mientras me te se le les nos lo
		es son era soy estoy voy quiero quisiera queria necesito tengo puedo llamo eh em pues bueno quizas solo ademas`),
	Stalls: lang.NewPhrases("dejeme|dejame ver|pensar|revisar|checar|mirar|consultar?", "vamos? a ver", "un momento|momentito|segundo|segundito|minuto|minutito",
		"permitame|espereme|esperame|espere|espera tantito?", "me gustaria", "podria", "podriamos", "querria", "tal vez", "saber|ver|se si"),
	Ends: lang.NewPhrases("con esa|ese|eso", "lo que quiero|necesito", "si|asi|eso|esa|ese|esta|ya|cual es|son|era|soy|estoy|voy", "no puedo|quiero", "no no es",
		"lo|la|los|las quiero|necesito|tengo|puedo", "a? la una", "asi me llamo",
		"esta bueno"),

	Aside: lang.NewPhrases("un momento|momentito|segundo|segundito|minuto|minutito", "espereme|esperame|permitame|aguarde|aguanteme|aguantame", "espere|espera tantito|por"),
	// "Lista de espera" is for us.
	AsideAlone: lang.NewPhrases("espere|espera"),
	FirstName:  lang.NewPhrases("primer nombre", "nombre de pila"),
}

func (spanish) Talk() *lang.Talk { return &talk }
