package es

import (
	"slices"
	"strings"

	"github.com/fonoster/answr/nlu/lang"
)

// Who else a visit can be for, as in "para mi esposo".
const kin = "hijo|hija|esposo|esposa|marido|mujer|mama|papa|madre|padre|hermano|hermana|abuelo|abuela|nieto|nieta|tio|tia|novio|novia|amigo|amiga|sobrino|sobrina|primo|prima|bebe|nino|nina|suegro|suegra|pareja|companero|companera"

var names = lang.Names{
	Strong: lang.NewPhrases("me llamo", "nombre completo? es", "a nombre de", "se llama", "me dicen", "puede|puedes|pueden|podes llamarme"),
	Weak:   lang.NewPhrases("habla", "soy", "es", "es para", "para", "es en realidad", "es mas bien"),
	Reach:  lang.NewPhrases("me puede|puedes|pueden|podes llamar"),
	Put:    lang.NewPhrases("me? puede|puedes|pueden|podes poner"),
	Try: lang.NewPhrases("prueba|pruebe|probar|intenta|intente|intentar con",
		"cancela|cancele|cancelar|mueve|mueva|mover|cambia|cambie|cambiar|reprograma|reprograme|reprogramar tambien? la cita|visita? de|del"),
	Booked:  lang.NewWords("cita citas visita visitas reserva reservas reservacion reservaciones pedido pedidos orden ordenes turno turnos consulta paquete entrega envio"),
	Of:      lang.NewWords("de del"),
	Theirs:  lang.NewPhrases("para"),
	Request: lang.NewWords("cancela cancele cancelar cancelen mueve mueva mover cambia cambie cambiar reprograma reprograme reprogramar anula anule anular"),
	Not:     lang.NewWords("con en al desde cerca hacia hasta por gracias hola ver a de del"),
	Moves:   lang.NewPhrases("mueve|mueva|mover|cambia|cambie|cambiar|pasa|pase|pasar|reprograma|reprograme|reprogramar a"),
	Towards: lang.NewWords("a al para"),
	Others:  lang.NewPhrases("para|de mi|nuestro|nuestra|un|una|su "+kin, "mi "+kin+" tambien? necesita|quiere|tiene", "para otra persona", "para alguien mas", "para otro|otra paciente"),
	Twins:   true,
	Most:    6,

	Everyday: lang.NewWords(`llamó a al ante bajo con contra desde durante el la lo los las un una unos unas en entre hacia hasta para por segun sin sobre
		tras y e o u ni que quien quienes cual cuales cuando cuanto cuanta cuantos cuantas donde adonde como porque pues si no sino
		aunque mientras pero yo tu usted ustedes ella ellos ellas nosotros nosotras me te se le les nos mi mis mio mia tus su sus
		suyo suya nuestro nuestra este esta esto estos estas ese esa eso esos esas aquel aquella aquello aqui aca ahi alli alla asi
		es son era eran fue fui sera seria soy somos eres esta estan estaba estoy estamos estas estar ser sea hay habia haber he ha
		han hemos tengo tiene tienen tenemos tenia tener tuve hago hace hacen hacer hice hizo haga voy va vamos ir iba vaya vengo
		viene venir vine puedo puede pueden podemos poder podria podrian pude quiero quiere quieren queremos querer quisiera queria
		necesito necesita necesitamos necesitaba necesitar debo debe deberia digo dice dicen decir dije dijo digame diga doy da dan
		dar di dio dado dame deme se sabe saber sabia creo cree pienso piensa parece entiendo entendi entiende recuerdo recuerda
		acuerdo olvide busco buscando busca llamo llama llaman llamar llame llamaron llamando llamada habla hablo hablan hablar
		hablando habl oigo oye oiga escucho escucha escuche espero espere espera esperar esperando esperen permitame permiso mire
		mira ver veo vera viendo pago paga pagar cuesta cuestan cobran cobra vale valen trabajo trabaja trabajando manejando
		conduciendo caminando saliendo llegando llego llegar llega llegue salgo sale salir entro entra puse pone poner ponga pongame
		pongala cambiar cambio cambie cancelar cancele cancelo agendar agende agenda reservar reserva reserve confirmar confirme
		confirmo mover mueva atender atienden atiende abren abre cierran cierra aceptan acepta toman toma tomar repetir repita repite
		sirve sirven funciona funcionan prefiero prefiere gustaria gusta gustan encanta importa molesta duele duelen dolor
		sangra sangrando siento siente queda quedan suena falta basta termina empieza ayuda ayudar ayudarme ayudeme bien mal mejor
		peor buenos buenas malo mala perfecto perfecta excelente genial estupendo magnifico maravilloso fantastico listo lista
		correcto correcta incorrecto incorrecta equivocado equivocada exacto exactamente cierto mentira igual mismo misma mismos otro
		otra otros otras facil dificil importante urgente urgencia emergencia raro rapido rapida lento tarde pronto posible imposible
		disponible disponibles ocupado ocupada libres muy mas menos mucho mucha muchos muchas muchisimas muchisimo poco poca pocos
		tanto tanta todo toda todos todas nada nadie algo alguien algun alguno alguna algunos ningun ninguno ninguna cualquier
		cualquiera ambos cada solo solamente tambien tampoco ademas entonces luego despues antes ahora ahorita ya aun todavia siempre
		nunca jamas quizas quiza vez veces casi apenas incluso hoy manana ayer anoche noche mediodia medianoche madrugada dia dias
		semana semanas mes meses ano anos hora horas minuto minutos segundo segundos segundito momento momentito rato tiempo lunes
		martes miercoles jueves viernes sabado sabados domingo domingos navidad cero uno dos tres cuatro cinco seis siete ocho nueve
		diez once doce trece catorce quince dieciseis diecisiete dieciocho diecinueve veinte treinta cuarenta cincuenta sesenta
		setenta ochenta noventa cien ciento mil media cuarto cuartos punto primero primera primer segunda tercero tercera ultimo
		ultima proximo proxima siguiente gracias favor perdon perdone disculpe disculpa disculpen hola adios chao bye alo mande
		adelante vale dale okay ok eh em este ay ah oh uy ups mm aja pues oiga senorita joven amiga cosa cosas problema problemas duda
		dudas pregunta preguntas respuesta razon motivo caso idea manera forma parte tipo numero numeros opcion opciones cita citas
		visita visitas turno turnos consulta consultas horario horarios paciente pacientes seguros dental dentales dentista dentistas
		doctor doctora doctores clinica consultorio oficina recepcion asistente limpieza limpiezas revision chequeo examen
		blanqueamiento empaste empastes caries brackets frenos ortodoncia endodoncia muela muelas diente dientes encia encias
		infantil radiografia tratamiento medicina medicamento cirugia infeccion receta penicilina alergico alergica alergia
		embarazada enfermo enferma nervioso nerviosa preocupado preocupada cansado cansada interesado interesada confundido
		confundida perdido perdida asustado asustada contento contenta molesto molesta hinchado hinchada diabetico diabetica plan
		planes cobertura costo costos precios pago tarjeta efectivo dinero factura banco correo telefono celular direccion
		estacionamiento parqueo trafico carro coche auto autobus escuela colegio reunion junta familia familiar hijo hija hijos hijas
		nino nina ninos ninas bebe esposo esposa marido mujer hombre madre mama padre papa hermano hermana abuelo abuela tio tia
		sobrino sobrina pareja senor senora persona personas gente nombre nombres apellido apellidos escribe escrito escribio
		deletreo deletrea letra letras tilde acento guion apostrofo mayuscula minuscula doble espanol ingles frances espanola
		mexicano mexicana dominicano dominicana privado anonimo representante operador operadora agente robot humana maquina
		complicado complicada confidencial lloviendo nevando depende dependen olvidelo olvidalo dejeme dejame dejelo digamelo digales
		oigame espereme aguarde aguanteme veras supuesto acaso ojala ajaa aja ey epa ciertamente realmente francamente sinceramente
		personalmente obviamente totalmente completamente generalmente normalmente lamentablemente desafortunadamente afortunadamente
		probablemente posiblemente definitivamente absolutamente evidentemente solamente ridiculo ridicula vergonzoso vergonzosa
		molestoso enojado enojada furioso aburrido extrano extrana raras barata doloroso dolorosa terrible horrible pesimo pesima
		necesario necesaria innecesario personal despacio lentamente claridad afuera adentro arriba abajo atras adelante lejos cerca
		lado este pais lugar zona jubilado jubilada soltero soltera divorciado divorciada viudo viuda sordo sorda estudiante maestra
		miembro cliente clientes clienta roto rota rotos partido flojo floja infectado infectada implante implantes dentadura carilla
		carillas retenedor gingivitis sensible sensibles sensibilidad extraccion valoracion presupuesto reembolso recibo expediente
		registro pagina internet mensaje buzon llamadas conexion senal volumen ruido lluvia feriado feriados vacaciones cumpleanos
		reservela reservelo reservala reservemela agendela agendelo agendala apartela apartelo apartala anotela anotelo anotala registrela
		registrelo registrala registralo confirmela confirmelo confirmala programela programelo programala apuntela apuntelo hagala hagalo
		hazla hazlo borrela borrelo borrala eliminela eliminelo anulela anulelo cambiela cambielo cambiala muevala muevalo dejela dejelo dejala
		cancelela cancelelo cancelala cancelalo cancelada cancelado confirmado entendido enterado trato listos bienvenido felicidades bendiciones regular
		basico completo completa cargo cargos tarifa poliza deducible red idioma lengua oyendo escuchando intentando tratando
		pensando planeando considerando estando siendo teniendo caminando estacionado confuso agotador atrasado pendiente dicen
		decimos servirle servirles gusto mande mandeme factura empresa compania negocio parientes vecino vecina jefa secretaria
		enfermera emergencias acompanante idea serios espacio sentido pasado pasada enseguida porfa anestesia`),
	Common: lang.NewWords(`dolores enero febrero marzo abril mayo junio julio agosto septiembre octubre noviembre diciembre bueno buena claro mayor menor
		izquierdo izquierda derecho derecha norte sur oeste calle ciudad pueblo casa corona grande chico chica pequeno pequena
		corta larga baja alta nuevo nueva viejo vieja seguro segura casado casada partida santo santa caro cara fuerte frio calor
		nieto nieta primo prima novio novia amigo jefe maestro triste feliz temprano libre medio gracioso serio grave
		corazon clase linea placa verdad precio cuenta barato humano`),
	First:     lang.NewWords("abril julio dolores"),
	Also:      lang.NewWords("domingo casa cuesta"),
	Last:      lang.NewWords("le"),
	Inside:    lang.NewWords("el"),
	Particles: lang.NewWords("de del la las los di da van von der"),
	Given:     lang.NewWords("van"),
	Titles:    lang.NewWords("senor senora senorita sr sra srta don dona doctor doctora dr dra licenciado licenciada lic ingeniero ingeniera ing"),
	Doctors:   lang.NewWords("doctor doctora dr dra"),
	Short:     lang.NewWords("sr sra srta dr dra lic ing"),
	Apart:     lang.NewWords("llamó"),
	Articles:  lang.NewWords("el la mi su"),
	Kin:       lang.NewWords("hijo hija esposo esposa marido mujer mama papa madre padre hermano hermana abuelo abuela nieto nieta tio tia novio novia amigo amiga"),
	Firms:     lang.NewWords("clinica hospital farmacia seguros dental compania servicios laboratorio laboratorios centro grupo fundacion universidad"),

	Filler: lang.NewWords("si claro no ah oh ay uy eh em este bueno pues okay ok hola perdon disculpe gracias para favor por a ver aqui buenas buenos dias tardes noches",
		"digo mire correcto exacto muchas entonces"),
	Paired:    lang.NewWords("domingo"),
	Hesitates: lang.NewWords("eh em"),
	Means:     lang.NewPhrases("quiero|quise decir", "mejor dicho", "o sea"),
	Space:     lang.NewWords("espacio"),
	Bare:      lang.NewWords("el la mi mis los primer segundo"),
	Breaks:    lang.NewWords("y pero sino"),
	Refuse:    lang.NewWords("no"),
	Fix:       lang.NewWords("no perdon digo disculpe corrijo sino"),
	Thanks:    lang.NewPhrases("gracias", "adios|chao|bye", "hasta luego|pronto"),
	Seeks: lang.NewWords("que cual cuanto cuando donde como quien problema esto eso esta este ese motivo lo hoy no idioma medico llamo tiempo",
		"todo aqui duda pregunta cosa"),
	Goes: lang.NewWords("a al con en que por porque para si sobre"),

	Labels: []lang.Label{
		{After: lang.NewPhrases("primer apellido es?"), Part: lang.FirstSurname},
		{After: lang.NewPhrases("segundo apellido es?"), Part: lang.SecondSurname},
		{After: lang.NewPhrases("apellido es?", "apellidos son?"), Part: lang.Surname},
		{After: lang.NewPhrases("primer nombre es?", "nombre de pila es?"), Part: lang.Given},
		{After: lang.NewPhrases("nombre es?", "me llamo"), Part: lang.Given, Weak: true},
	},
	Is: lang.NewWords("es son"),

	Spelling:  lang.NewWords("es con se escribe deletreo le mi el la nombre apellido asi letras letra seria espacio mayuscula y"),
	Naming:    lang.NewWords("con letra una la"),
	About:     lang.NewWords("nombre nombres apellido apellidos"),
	Spares:    lang.NewPhrases("no es? el nombre|apellido"),
	NotAbout:  lang.NewPhrases("de|del"),
	Mistake:   lang.NewWords("no mal incorrecto equivocado equivocada equivoco error erroneo errado"),
	Fine:      lang.NewWords("bien correcto correcta perfecto exacto"),
	Withheld:  lang.NewWords("dar darle doy decir decirle digo quiero tiene tienen necesita necesitan recuerdo se compartir importa di dije"),
	Pointing:  lang.NewWords("mi el la es esta eso ese esto asi lo muy todo solo primer segundo correcto bien"),
	Misspelt:  lang.NewPhrases("lo escribio|escribiste|escribieron|puso", "se? escribe asi?", "esta? escrito", "me llamo asi", "asi no me llamo"),
	OtherName: lang.NewWords("otro"),
}

func (spanish) Names() *lang.Names { return &names }

// The names of letters are without accents, except eñe, which is told apart from ene by how it is written.
var letters = map[string]string{
	"be": "b", "ce": "c", "de": "d", "efe": "f", "ge": "g", "hache": "h", "jota": "j", "ka": "k", "ele": "l", "eme": "m", "ene": "n",
	"pe": "p", "cu": "q", "ere": "r", "erre": "r", "ese": "s", "te": "t", "uve": "v", "ve": "v", "equis": "x", "ye": "y", "zeta": "z",
	"ceta": "z", "elle": "ll", "che": "ch",
}

var (
	tall   = []string{"grande", "larga", "alta"}
	small  = []string{"chica", "corta", "baja", "pequena"}
	accent = strings.NewReplacer("a", "á", "e", "é", "i", "í", "o", "ó", "u", "ú")
)

func letter(w lang.Written, i int) string {
	raw := strings.ToLower(w.Text(i))
	if strings.ContainsAny(rawAt(w, i), "ñÑ") && (raw == "n" || raw == "ene") {
		return "ñ"
	}
	if len(raw) == 1 && raw[0] >= 'a' && raw[0] <= 'z' {
		return raw
	}
	return letters[raw]
}

func rawAt(w lang.Written, i int) string {
	if i < 0 || i >= len(w.Raw) {
		return ""
	}
	return w.Raw[i]
}

// Letter reads "s", "ese", "efe de Francisco", "be grande" or "doble ele".
func (spanish) Letter(w lang.Written, i int) (string, int) {
	next := w.Stop(i+1) == 0
	switch {
	case w.Is(i, "apostrofo", "apostrofe"):
		return "'", i + 1
	case w.Is(i, "guion"):
		return "-", i + 1
	case w.Is(i, "doble") && next && w.Is(i+1, "u", "uve", "ve"), w.Is(i, "uve", "ve", "u") && next && w.Is(i+1, "doble"):
		return "w", i + 2
	case w.Is(i, "doble") && next && letter(w, i+1) != "":
		return letter(w, i+1) + letter(w, i+1), i + 2
	case w.Is(i, "i", "y") && next && w.Is(i+1, "griega"):
		return "y", i + 2
	case w.Is(i, "i") && next && w.Is(i+1, "latina"):
		return "i", i + 2
	case w.Is(i, "y") && i > 0 && letter(w, i-1) != "" && !w.Is(i-1, "y") && w.Stop(i) != 0 && next && letter(w, i+1) != "" &&
		(w.Stop(i+2) != 0 || letter(w, i+2) == ""): // "i, y a" is an i and an a, but "b o, y l e" has a y
		return "", i + 1
	}
	said := letter(w, i)
	if said == "" {
		return "", 0
	}
	to := i + 1
	labial := said == "b" || said == "v"
	switch {
	case labial && next && w.Is(to, tall...):
		return "b", to + 1
	case labial && next && w.Is(to, small...):
		return "v", to + 1
	case next && w.Is(to, "con") && w.Is(to+1, "acento", "tilde"):
		return accent.Replace(said), to + 2
	}
	// "Efe de Francisco", but in "ene, de, e" it is a letter.
	word := to + 1
	if w.Is(to, "como") && w.Is(word, "en") {
		word++
	}
	if w.Is(to, "de", "como") && w.Stop(word) == 0 && len(w.Text(word)) > 2 && letter(w, word) == "" {
		if first := w.Text(word)[:1]; labial && slices.Contains([]string{"b", "v"}, first) { // they sound the same
			said = first
		}
		to = word + 1
	}
	return said, to
}
