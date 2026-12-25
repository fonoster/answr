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
	Links: lang.NewPhrases("y", "o", "digo", "es que"),
	Objects: lang.NewPhrases("excepto", "salvo", "a menos que", "mal", "equivocado|equivocada|incorrecto|incorrecta",
		"otro|otra dia|hora|fecha|horario", "solo|nomas cambie|cambiar", "cambiar|cambie|cambiarle el|la|mi dia|hora|fecha|nombre|servicio|horario"),
	Turns:      lang.NewPhrases("pero", "no espere|espera"),
	TurnsFirst: lang.NewPhrases("espere|espera|espereme|esperame|esperese|esperate", "mejor", "aunque", "en realidad", "de hecho"),
	// "Si, no puedo ir" says why, and takes nothing back.
	Stays: lang.NewPhrases("no puedo|podre|podemos|voy|vamos|alcanzo a? poder? ir|asistir|llegar|venir|estar", "no esta mal", "nada mal", "mejor asi",
		"no hay|tengo mas? preguntas|dudas|cambios|problema|problemas|inconveniente", "sin cambios", "no necesito|quiero|falta nada", "no necesito|quiero cambiar nada"),
	Approves: lang.NewPhrases("asi? esta|es? todo? muy? bien|mejor|perfecto|correcto|excelente", "asi", "me parece bien|perfecto"),
	Stressed: lang.NewWords("si se"),

	Unsure: lang.NewPhrases("no lo? se", "no estoy muy? seguro|segura", "ni idea", "no tengo ni? idea", "no sabria decirle|decirte?",
		"como usted? quiera|prefiera|diga", "lo que usted? quiera|prefiera|diga", "me da igual"),
	Hanging: lang.NewWords(`el la los las un una unos unas mi mis tu su sus nuestro nuestra este esta estos estas ese esa esos esas a al de del en con
		por para sin sobre entre desde hasta hacia como que cuando donde porque pero y e o u ni aunque mientras me te se le les nos lo
		es son era soy estoy voy quiero quisiera queria necesito tengo puedo llamo eh em pues bueno quizas solo ademas`),
	Stalls: lang.NewPhrases("dejeme|dejame ver|pensar|revisar|checar|mirar|consultar?", "vamos? a ver", "un momento|momentito|segundo|segundito|minuto|minutito",
		"permitame|espereme|esperame|espere|espera tantito?", "me gustaria", "podria", "podriamos", "querria", "tal vez", "saber|ver|se si"),
	Ends: lang.NewPhrases("si|asi|eso|esa|ese|esta|ya|cual es|son|era|soy|estoy|voy", "no puedo|quiero", "no no es",
		"lo|la|los|las quiero|necesito|tengo|puedo", "a? la una", "asi me llamo",
		"esta bueno"),

	Aside: lang.NewPhrases("un momento|momentito|segundo|segundito|minuto|minutito", "espereme|esperame|permitame|aguarde|aguanteme|aguantame", "espere|espera tantito|por"),
	// "Lista de espera" is for us.
	AsideAlone: lang.NewPhrases("espere|espera"),
	FirstName:  lang.NewPhrases("primer nombre", "nombre de pila"),
}

func (spanish) Talk() *lang.Talk { return &talk }
