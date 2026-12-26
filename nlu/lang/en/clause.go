package en

import (
	"slices"
	"strings"

	"github.com/fonoster/answr/nlu/lang"
)

// What a clause does with its values is read from its verbs, not from whole sentences. A verb after the value says it first
// ("Friday works"), then a refusal, a reason, or a wish before it. Someone doing something else with a day ("my crown fell
// off on Saturday") gives a reason.

var subjects = []string{"i", "im", "ive", "id", "ill", "we", "weve", "he", "hes", "she", "shes", "they", "theyre", "it",
	"its", "you", "youre",
	"somebody", "someone", "nobody", "everyone", "everybody"}

var (
	connectors = []string{"but", "if", "because", "cause", "so", "although", "though", "unless", "while", "however",
		"otherwise", "plus"}
	// "Can I", "do you" and "I'd like" start a request, unless it hangs from what comes before: "I don't think I need Friday".
	requests = lang.NewPhrases("can|could|may|might|would|will|do|does|is|are|should i|you|we|it|there|that|they|he|she|my|anyone",
		"i want|need|prefer|would", "id like|love|prefer|rather", "how|what about", "lets")
	moment = lang.NewPhrases("before|after|when|while|once i|we|he|she|they|my|im")
	hangs  = []string{"think", "believe", "doubt", "if", "that", "know", "guess", "say", "said", "when", "sure", "how",
		"what", "where", "who", "than", "as",
		"because", "but", "so", "and", "or", "like", "see", "wondering", "is", "before", "after", "while", "once",
		"hope", "hoping", "wish"}

	denied = lang.NewPhrases("cant|cannot|dont|wont|doesnt|isnt|arent|couldnt|wouldnt|didnt|wasnt|werent|hasnt|havent|aint|shouldnt",
		"im|is|are|am|was|were|do|does|did|can|could|will|would|id|ill not", "never|unable|doubt|avoid|skip|neither",
		"not to? do|be|come|have|make|go|take", "nothing on|for|before", "no way|use|good|can", "no|not a? chance",
		"not really|so|possible|good|great|ideal|today|much", "out of the question",
		"trouble|hard|tough|tricky|difficult|complicated|impossible|unavailable",
		"too|bit|little|way|pretty|very|really|kinda early|late|soon|far|long|close|much", "wouldve been", "would have been",
		"is|are|be|looks|sounds bad|out|terrible|awful|horrible|crazy|rough|taken",
		"a no|mess|nightmare", "pushing it", "packed|slammed|hectic|swamped|tight|full",
		"a stretch")
	denies = lang.NewPhrases("no", "not") // at the end: "Monday no"
	// A negative that asks, or that turns down something else.
	allowed = lang.NewPhrases("you wouldnt have",
		"cant|couldnt|wont|dont|didnt|wouldnt|isnt|arent|doesnt|havent you|they|there|we|it|that",
		"why dont|not",
		"cant wait", "dont|doesnt|wouldnt mind|care|matter|know|worry", "im|is|its|it not urgent|picky|sure if|fussy",
		"isnt urgent|bad|a problem",
		"not only|just", "is|its not bad|a problem", "dont|havent have|got any|anything|nothing|plans", "nothing else",
		"no way around")
	asks = []string{"isnt", "arent", "wouldnt", "doesnt", "wont"} // "Isn't Friday open?"

	reasons = lang.NewPhrases("i|we|he|she|they|you|to|always|usually|also|must|gotta|ill|husband|wife|mom|dad|son|daughter work|works|worked",
		"im|were|is|shes|hes|am|are|be|been working|busy|away|gone|traveling|travelling|flying|leaving|moving|visiting|staying|seeing",
		"travel*|flight|vacation|holiday|trip|wedding|funeral|birthday|party|meeting|conference|recital|surgery",
		"out of town|state|office|country|school|work", "off work", "get|getting|having my|the _ out|off|removed|done",
		"have|has|had|gotta to|a|an|the|my|our|another|work|school|class|kids|plans|something",
		"ive|weve got|been", "supposed to", "on for", "show|shows|showing me", "got a|an|the|to",
		"im|were|is|are|am|me|us|been *ed in|for|down",
		"theres|there is|was? a|an|my|another appointment|visit|booking|cleaning|checkup",
		"my|the|your|a _ said|says|told",
		"im|were|is|was|am|are|me|been|already|all|it|us|get|shes|hes scheduled|booked|down|set|confirmed|marked",
		"im|were|is|was|am|me|been|got signed|written|penciled", "pick up", "drop off", "drive to",
		"start|starts|started|starting|began", "finish|finishes|finished|ends|ended",
		"get|gets|got|be|are out|off|back|home", "something|it|that came|comes|happened", "cancel*", "it|that was",
		"closed", "is when", "eat|leave|leaves|left", "the car")
	// "Can I have" and "to have" ask, and "I have Monday off" offers.
	asked = lang.NewPhrases("can|could|may i|we", "do|did|would|if you", "you", "like|love to", "to")
	spare = lang.NewPhrases("free", "off", "open", "available", "availability", "time", "nothing", "an opening",
		"a slot", "a preference")

	// What anybody can want, or find good. "My son would like Friday" is a wish.
	wants = lang.NewPhrases("earliest|soonest|first _? you|youve have|got", // "the earliest you have on Friday"
		"want*|like|love|prefer*|works|work|suit*|fit*", "said|says|told|asked me? to come|be", "interested",
		"keep", "*ier|safer|better|clear|doable|wide",
		"easy|simple|simpler|calmer|quieter|smart|smarter|convenient|nice|nicer|lovely|wonderful|excellent|grateful|appreciate",
		"fine|great|ok|okay|perfect|best|better|ideal|open|available|free|flexible|possible|opening*|slot*|anything|something|option|preference",
		"good", "can|could|may|might|would|should|id|lets|please|maybe|rather|instead", "i|just|already said",
		"say|mean|meant|guess|think*|thought|suppose|mind|care|matter|hoping|hope|hoped|wondering|looking",
		"choose|pick|go with|for", "need|needs", "get me|in|a|an|my|something|seen|scheduled",
		"have you|have any|friday", "do you have", "nothing",
		"how|what about", "only", "have|has|gotta|must to? be",
		"to _ for? a|an|another appointment|visit|slot|spot|time")
	// What the caller does about a visit. Done by somebody else, it is their plan: "my mom is coming on Friday".
	acts = lang.NewPhrases("take|taking|book|schedule|reschedule|come|coming|make|see|squeeze|swing|manage|do|does|try|trying|will|ill",
		"im|were|am|is|are|be|day|days off", "be|being seen", "be there", "pencil|mark",
		"switch|switching|change|changing|move|moving|bring|push|swap|shift|put|give|slip")
	wishes   = slices.Concat(wants, acts)
	mustBe   = lang.NewPhrases("have|has|gotta|must to? be")     // "it has to be Friday"
	dayOff   = lang.NewPhrases("is? my|our day off")             // an offer, unless another day is wanted
	isA      = lang.NewPhrases("is|was my|our|his|her|the|when") // "Friday is my son's birthday"
	aThing   = lang.NewPhrases("is? a|an")                       // "Friday is a brilliant idea"
	conflict = lang.NewPhrases("but i|im|we|were have|work|working|busy|away|already|got")
	// "But it'll do" takes a refusal back.
	accepted = lang.NewPhrases("but|though it|that|thats|its|ill|i|itll|thatll _? _? do|works|work|fine|ok|okay|manage",
		"but|though i can make it|do? work?")
	// Words that can follow a value without saying anything about it.
	fillers = strings.Fields("on at in the a an for with by from to of and or then too also please thanks thank instead first early late later earlier anytime sometime " +
		"around about maybe actually just or so not no yes yeah sorry right after before if when though next this that week morning afternoon evening night possibly only one ones " +
		"slot appointment visit cleaning checkup time oh um uh hmm well now again it as any all day am pm sharp o clock")
	auxiliary = lang.NewPhrases("is|are|be|would|will|could|might|should|may|seems|looks|sounds|really|probably|definitely|also|actually|just|still|kinda|always|usually|already")
	undecided = lang.NewPhrases("dont|not know|sure|decided", "wondering")
	greeting  = lang.NewPhrases("good morning|afternoon|evening|day")
	told      = lang.NewPhrases("to")
	itIs      = lang.NewPhrases("its|thats", "it|that is") // "it's Friday"

	// A clause of its own that turns down what came before: "but I can't".
	cannot = lang.NewPhrases("but? i|we really? cant|cannot|wont|couldnt make|do|come? it? then|that|there? day|time|one?",
		"but? that|it|thats|its doesnt|wont|not|isnt work|possible|good|going? for? me?", "no can do",
		"but? im|were not free|available then?")
)

// Opens is a connector or the start of a request.
func (english) Opens(s lang.Sentence, i int, all []lang.Mention) bool {
	switch {
	case s.Is(i, connectors...):
		return true
	case s.Is(i, "and"):
		return s.Is(i+1, subjects...) || s.Is(i+1, "my") || s.After(i+1, requests)
	case s.Is(i, "since"):
		return s.Is(i+1, subjects...) || s.Is(i+1, "my", "the", "our")
	case s.After(i, moment):
		return !(s.Is(i-1, "is", "was") || strings.HasSuffix(s.Text(i-1), "days"))
	}
	// In "Friday is my birthday", Friday is what the verb is about.
	about := s.Is(i, "is", "are", "does", "do", "will", "would") && slices.ContainsFunc(all, func(m lang.Mention) bool { return m.To == i })
	return s.After(i, requests) && !about && !s.Is(i-1, hangs...) && !s.Is(i-1, "not", "dont", "really", "only", "also", "to")
}

// Splits puts the words between two values with the first one, from its verb on, except a subject and what leads to the second.
func (english) Splits(s lang.Sentence, a, b lang.Mention) int {
	if s.Only(a.To, b.From, "or", "and", "nor", "to", "through", "thru", "till", "until", "on", "at", "the", "over", "than", "instead", "rather", "of", "for", "from", "a", "next", "this", "beats") &&
		b.From > a.To {
		return 0
	}
	lead := s.Back(b.From, "on", "at", "the", "a", "for", "from", "by", "to", "this", "next", "around", "about", "how",
		"what", "maybe", "say", "or", "and", "but",
		"not", "just", "never", "only", "no", "until", "till", "since", "before", "after", "even", "except", "actually",
		"sorry", "than", "over", "beats", "rather", "instead", "of")
	lead = max(lead, a.To)
	if s.Is(lead, "than", "over", "beats", "rather", "instead") {
		return 0
	}
	for i := a.To; i < lead; i++ {
		if s.Is(i, subjects...) || s.Is(i, "my", "our") {
			// "Monday I can't Tuesday I can": the first subject belongs to Monday when Tuesday has its own.
			if i == a.To && s.Is(b.To, subjects...) {
				return lead
			}
			return i
		}
	}
	return lead
}

// Stance reads the verbs of a clause.
func (english) Stance(s lang.Sentence, c lang.Clause, in []lang.Mention, things []lang.Sentence) (lang.Stance, int) {
	if len(in) == 0 {
		if s.Whole(c, cannot) || s.Find(c.From, c.From+3, conflict) == c.From {
			return lang.Turned, c.From
		}
		if s.Whole(c, accepted) {
			return lang.Wanted, c.From
		}
		return lang.Open, 0
	}
	first, last := in[0].From, in[len(in)-1].To
	if at := refuses(s, c.From, first); at >= 0 {
		return lang.Turned, at
	}
	if s.Is(c.From, "if", "unless") {
		if len(in) > 1 && s.Before(c.From, undecided) {
			return lang.Because, c.From // "I don't know if Monday or Tuesday"
		}
		return lang.Supposed, c.From
	}
	if unknown(s, last, c.To) {
		if described(s, last, c.To) {
			return lang.Supposed, last
		}
		return lang.Because, last
	}
	for i := in[0].To; i < c.To; i++ {
		if i < last && slices.ContainsFunc(in, func(m lang.Mention) bool { return m.From <= i && i < m.To }) {
			continue
		}
		switch {
		case refuses(s, i, i+1) == i || i == last && c.To == i+1 && s.Find(i, c.To, denies) == i:
			return lang.Turned, i
		case i == last && s.Stop(i) == 0 && s.Find(i, c.To, dayOff) == i:
			return lang.Supposed, i
		case s.Find(i, c.To, reasons) == i && !spares(s, i, c),
			i == last && s.Stop(i) == 0 && s.Find(i, c.To, isA) == i && s.Find(i, c.To, wishes) < 0 && refuses(s, i, c.To) < 0:
			return lang.Because, i
		case i == last && s.Stop(i) == 0 && s.Find(i, c.To, aThing) == i && s.Find(i, c.To, reasons) < 0 &&
			s.Find(i, c.To, wishes) < 0 && refuses(s, i, c.To) < 0:
			return lang.Supposed, i
		case s.Is(i, "like") && !s.Is(i-1, "i", "id", "we", "wed", "would", "you", "do", "really", "also", "still", "might"): // "Friday I sleep like the dead"
		case s.Find(i, c.To, wishes) == i, i == last && s.Is(i, "off"):
			// "Ten would be too early": the word that decides comes after the auxiliary.
			if at := refuses(s, i+1, c.To); at >= 0 && s.Is(i, "can", "could", "may", "might", "would", "should", "will", "do", "does") {
				return lang.Turned, at
			}
			return lang.Wanted, i
		}
	}
	for i := c.From; i < first; i++ {
		if s.Find(i, c.To, reasons) == i && !spares(s, i, c) {
			return lang.Because, i
		}
	}
	wish := s.Find(c.From, first, wishes)
	if wish >= 0 && s.Find(wish, wish+2, greeting) == wish {
		wish = s.Find(wish+2, first, wishes)
	}
	if s.Is(wish, "needs", "need") && s.Is(wish+1, "the") { // "my husband needs the car"
		wish = -1
	}
	switch {
	case asksYou(s, c) && s.Find(c.From+2, first, wishes) < 0:
		if i := subject(s, c.From+2, first, things); i >= 0 { // "do you remember I called on Monday"
			return lang.Because, i
		}
		return lang.Wanted, c.From
	case other(s, c.From, first, things) >= 0 && s.Find(c.From, first, wants) < 0 && !s.Is(first-1, "take") && !s.Is(c.From, "is", "are", "do", "does", "will"):
		return lang.Because, c.From
	case wish >= 0:
		return lang.Wanted, wish
	case s.Whole(lang.Clause{From: c.From, To: s.Back(first, "on", "at", "the", "for", "around", "about", "this", "next")}, itIs):
		return lang.Open, 0
	}
	if i := subject(s, c.From, first, things); i >= 0 {
		return lang.Because, i
	}
	return lang.Open, 0
}

// unknown says that what follows a value is about something this package doesn't know: "Monday clashes with work", "Friday
// she flies to Denver". Then it isn't a wish.
func unknown(s lang.Sentence, i, to int) bool {
	start := i
	for i < to && s.Find(i, to, auxiliary) == i {
		i++
	}
	if i >= to || refuses(s, start, to) >= 0 || s.Find(i, to, reasons) == i || s.Whole(lang.Clause{From: start, To: to}, itIs) { // "Tuesday it is"
		return false
	}
	if s.Is(i, subjects...) || s.Is(i, "my", "our") {
		// "Friday at nine I have a toothache" is still a Friday.
		return s.Find(i, to, wishes) < 0 && !s.Is(i+1, "have", "need", "got") && !s.Is(i, "ive", "id")
	}
	return s.Find(i, to, wishes) != i && !s.Is(i, fillers...) && !s.Is(i, notCounted...) && (i > start || inflected(s.Text(i)))
}

// described says that a value is something, in a word this package doesn't know: "Friday is awesome". It can be praise.
func described(s lang.Sentence, i, to int) bool {
	is := s.Is(i, "is", "are", "looks", "sounds", "seems")
	for i < to && s.Find(i, to, auxiliary) == i {
		i++
	}
	return is && !s.Is(i, subjects...) && !s.Is(i, "my", "our", "his", "her", "the", "when") &&
		!slices.ContainsFunc(s[i:to], func(w lang.Word) bool { return strings.HasSuffix(w.Text, "ing") || strings.HasSuffix(w.Text, "ed") })
}

// inflected says that a word can be a verb about someone: "clashes", "offered".
func inflected(word string) bool {
	return len(word) > 3 && (strings.HasSuffix(word, "s") && !strings.HasSuffix(word, "ss") || strings.HasSuffix(word, "ed"))
}

// named says that the word at i ends the name of what a visit is for.
func named(s lang.Sentence, i int, things []lang.Sentence) bool {
	return slices.ContainsFunc(things, func(t lang.Sentence) bool {
		_, ok := s.Name(i-len(t)+1, t)
		return ok && i-len(t)+1 >= 0
	})
}

// refuses finds a refusal whose first word is in the range.
func refuses(s lang.Sentence, from, to int) int {
	for i := from; i < to; i++ {
		if s.Find(i, len(s), denied) != i || s.Find(i, len(s), allowed) == i || i > 0 && s.Find(i-1, len(s), allowed) == i-1 {
			continue
		}
		// "Isn't Friday open?" asks, and "Friday isn't open" doesn't.
		if s.Is(i, asks...) && (s.Stop(i) != 0 || s.Is(i-1, "so", "but")) && slices.Contains(lang.Weekdays[:], s.Text(i+1)) {
			continue
		}
		if s.Is(i, "nothing") && s.Is(i-1, "got", "have") { // "I've got nothing on Tuesday"
			continue
		}
		return i
	}
	return -1
}

// asksYou says that a clause asks what the office does: "are you open", "you wouldn't have ten".
func asksYou(s lang.Sentence, c lang.Clause) bool {
	return s.Is(c.From, "are", "do", "will") && s.Is(c.From+1, "you") ||
		s.Is(c.From, "you") && s.Is(c.From+1, "wouldnt") && s.Is(c.From+2, "have")
}

// spares says that a "have" or a "get off" is about free time, or asks for something.
func spares(s lang.Sentence, i int, c lang.Clause) bool {
	if s.Is(i, "got") && s.Is(i-1, "you", "youve") || i == c.From+1 && s.Is(i+1, "work") && asksYou(s, c) {
		return true
	}
	if s.Is(i+1, "interested") || s.Is(i+2, "said", "says", "told") && s.Find(i+3, i+5, told) >= 0 { // "the dentist said to come in on Monday"
		return true
	}
	if s.Is(i, "me") && s.Is(i-1, "put", "mark", "pencil", "get", "write") { // "put me down for Monday"
		return true
	}
	if !s.Is(i, "have", "has", "had", "ive", "weve", "get") {
		return false
	}
	if at := s.Find(i, c.To, mustBe); at == i {
		return true
	}
	return s.Is(i, "have", "get") && s.Before(i, asked) && !s.Is(i+1, "to", "me", "off", "out") || !s.Is(i, "get") && s.Find(i, c.To, spare) >= 0
}

// subject finds someone or something that does what the clause says: "I", "we're", or somebody else.
func subject(s lang.Sentence, from, to int, things []lang.Sentence) int {
	for i := from; i < to; i++ {
		if s.Is(i, subjects...) || s.Is(i, "were") && !s.Is(i+1, "you", "they", "there", "it") {
			return i
		}
	}
	return other(s, from, to, things)
}

// other finds somebody else who does what the clause says: "she", or "my parents" in "my parents arrive".
func other(s lang.Sentence, from, to int, things []lang.Sentence) int {
	end := s.Back(to, "on", "at", "in", "by", "for", "around", "about", "this", "next", "the")
	for i := from; i < end; i++ {
		if s.Is(i, "he", "hes", "she", "shes", "they", "theyre", "somebody", "someone", "nobody", "everyone", "everybody") {
			return i
		}
		if !s.Is(i, "my", "our", "your", "the", "his", "her") || i > from+1 || s.Is(i-1, "for", "with", "about", "of", "put", "book", "schedule", "squeeze") {
			continue
		}
		visit := false
		for j := i + 1; j < end; j++ {
			visit = visit || s.Is(j, visits...) || named(s, j, things)
			// After "my parents" or "the kids" any word is what they do. "The first available" has no verb.
			if j > i+1 && !visit && (s.Is(i, "my", "our", "his", "her") || strings.HasSuffix(s.Text(i+1), "s") || inflected(s.Text(j))) ||
				s.Is(j, "is", "was", "has", "had", "got", "gets", "says", "began", "left", "gave", "came", "comes", "went", "goes", "fell", "broke", "hurts", "needs") {
				return i
			}
		}
	}
	return -1
}
