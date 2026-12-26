// Package en hears and says values in English.
package en

import (
	"slices"
	"strings"

	"github.com/fonoster/answr/nlu/lang"
)

// New returns English.
func New() lang.Language { return lang.New(english{}) }

type english struct{}

var (
	hours = strings.Fields("zero one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen " +
		"sixteen seventeen eighteen nineteen")
	tens     = strings.Fields("_ _ twenty thirty forty fifty")
	ordinals = strings.Fields("zeroth first second third fourth fifth sixth seventh eighth ninth tenth eleventh twelfth " +
		"thirteenth fourteenth fifteenth sixteenth seventeenth eighteenth nineteenth twentieth")
	months = strings.Fields("_ january february march april may june july august september october november december")

	visits = []string{"visit", "visits", "appointment", "appointments", "booking", "bookings", "reservation"}
	// Words between a refusal and its value: "instead of on the Monday".
	articles = []string{"on", "a", "an", "at", "the", "my", "for", "in", "this", "next", "around", "about"}
)

var (
	refusedBefore = lang.NewPhrases("not", "instead of", "rather than", "than", "over", "beats", "without", "except", "except for",
		"anything|anytime|day|time but")
	// A service has no clause to say this for it.
	unwanted = lang.NewPhrases("dont|doesnt|cant|cannot|wont|couldnt|didnt do|make|want|need|like|come it?",
		"do|can|does not make|want|need|like|do|come it?")
	invited      = lang.NewPhrases("why not") // "why not Monday" is a yes to Monday
	refusedAfter = lang.NewPhrases("wont|doesnt|dont|didnt work|do|suit", "will|does|do not work|do|suit", "isnt|arent good|great|ideal|possible|going",
		"is|are not good|great|ideal|possible|going", "is|are no good", "no good", "not good|great|ideal|possible", "is|are impossible|bad|out",
		"i cant|cannot", "i can not", "im not free|available")

	outside = lang.NewPhrases("until|till|til|before|since|through") // before a day or a time
	// A time that only starts or ends when they can: "after two", "three thirty or later".
	atLeast = lang.NewPhrases("after", "no earlier|later than", "any time|anytime past|from")
	orMore  = lang.NewPhrases("or|and later|after|earlier|before|sooner|onwards|on", "onwards")
	// Their week and their day, before the value and after it.
	dayOut = lang.NewPhrases("i|we work", "im|were|is|shes|hes working|busy|away", "in|at school|work", "have the|my kids", "have work|school|class",
		"see|to you")
	busy = lang.NewPhrases("when", "is when", "i|we work", "im|were busy|away|working", "i|we have the|my kids", "i|we have to|work|school|class|another",
		"i|we have a|an meeting|class|appointment")
	hourOut = lang.NewPhrases("class|school|meeting|job|shift is|starts|ends|finishes? at|around|about",
		"i|we|my|at|to|from|start|starts|finish|leave|have work is|starts|ends|finishes? at|around|about", // not "does it work at nine"
		"get|gets off|out work? at|around|about")
	dueBy    = lang.NewPhrases("by")
	todayOut = lang.NewPhrases("everything|all|enough|done|finished|set for?", "thats it for?", "be it for?", "how are you doing?", "help me? for?")

	wanting = lang.NewPhrases("book|schedule|make|do|need|want|like|get|prefer|booking|scheduling", "can|could|may i|we have")
	taking  = lang.NewPhrases("take|want|book|like|prefer|do")
	asking  = lang.NewPhrases("can|could|may|should|if|do")
	theirs  = lang.NewPhrases("i|we have a|an|my", "ive|weve|i|we got a|an|my")

	otherOnes = []string{"one", "ones", "time", "opening", "openings", "slot", "slots", "available", "option", "options", "visit", "appointment",
		"grade", "floor", "street", "avenue", "birthday", "thing"}
	counted = []string{"dollar", "dollars", "bucks", "cents", "percent", "%", "$", "€", "minute", "minutes", "hour", "hours", "day", "days",
		"week", "weeks", "month", "months", "year", "years", "people", "person", "persons", "guests", "adults", "children", "child", "kids", "kid",
		"visits", "appointments", "teeth", "tooth", "times", "of", "st", "nd", "rd", "th"}
	notCounted = []string{"works", "sounds", "is", "its", "seems", "suits", "does", "has", "always", "please", "thanks", "yes", "was", "this", "mondays", "tuesdays",
		"wednesdays", "thursdays", "fridays"}
	labels = []string{"number", "option", "room", "suite", "apartment", "apt", "unit", "floor", "highway", "route", "press", "$", "€"}
	filler = []string{"maybe", "um", "uh", "yes", "yeah", "yep", "ok", "okay", "how", "about", "please", "so", "well", "lets", "say", "is", "fine",
		"works", "good", "great", "then", "sure", "for", "me", "sounds", "perfect"}
)

// Days are named, relative or of the month.
func (english) Days(s lang.Sentence, c lang.Calendar) []lang.Mention {
	var out []lang.Mention
	add := func(from, to, weekday int, date bool) {
		if s.After(to, nextWeek) || s.Before(from, nextWeekOn) {
			weekday = c.NextWeek(weekday)
		}
		for s.Stop(to) == 0 && (s.Is(to, "morning", "afternoon", "evening", "night") || s.After(to, nextWeek) || s.Is(to, "week") && s.Is(to-1, "next")) {
			to++
		}
		out = append(out, lang.Mention{Kind: lang.Day, From: from, To: to, Weekday: weekday, Date: date, Habit: habit(s, from)})
	}
	relative := func(from, to, days int) {
		if weekday, ok := c.In(days); ok {
			add(from, to, weekday, false)
		}
	}
	for i := 0; i < len(s); i++ {
		if d := slices.Index(lang.Weekdays[:], strings.TrimSuffix(s.Text(i), "s")); d >= 0 {
			add(i, i+1, d, false)
			continue
		}
		switch {
		case s.After(i, weekFrom) && (s.Is(i+2, "today", "tomorrow") || slices.Contains(lang.Weekdays[:], s.Text(i+2))):
			relative(i, i+3, 7)
			if n := len(out); n > 0 && !s.Is(i+2, "today") {
				out[n-1].Weekday = lang.NoWeekday
			}
			i += 2
		case s.Is(i, "todays", "tomorrows") && (s.Is(i+1, visits...) || s.Is(i-1, "is")): // "is today's schedule full"
		case s.Is(i, "today", "todays"):
			relative(i, i+1, 0)
		case s.Is(i, "tomorrow", "tomorrows") && !s.Is(i-1, "after"):
			relative(i, i+1, 1)
		case s.Is(i, "day") && s.Is(i+1, "after") && s.Is(i+2, "tomorrow"):
			relative(i, i+3, 2)
			i += 2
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
	return c.Place(s, lang.MergeDays(s, out, "the"), far)
}

// afterDay says that the date at i is of the weekday before it: "Monday the fourth".
func afterDay(s lang.Sentence, i int) bool {
	return s.Stop(i) == 0 && s.Is(i-1, "the") && s.Stop(i-1) == 0 && slices.Contains(lang.Weekdays[:], s.Text(i-2))
}

var far = lang.Far{
	Always: lang.NewPhrases("next month|year", "month|week after next?", "after next", "in|for? two|three|four|five|six|2|3|4|5|6 weeks|months",
		"in a week|month", "in a couple|few of? weeks|months", "in one week|month", "weeks from|after|on?", "a|one week|month on|from|after",
		"after the? holidays|vacation|summer|winter|break|easter|thanksgiving", "not this one|coming|week", "in|for the? spring|summer|fall|autumn"),
	Months: months,
	In:     lang.NewPhrases("in|of"),
	Feasts: []lang.Feast{
		{After: lang.NewPhrases("after the? christmas|xmas day?"), Month: 12, Day: 25},
		{After: lang.NewPhrases("after the? new year|years day?", "in the new year"), Month: 1, Day: 1},
	},
	Around: lang.NewWords(`at on a the in of morning afternoon evening night noon am pm oclock early late later sometime around about like maybe
		beginning end start middle but first please`),
	Number: isNumber,
}

var (
	nextWeek   = lang.NewPhrases("of? next week")
	nextWeekOn = lang.NewPhrases("next week on?")
	weekFrom   = lang.NewPhrases("week from")
)

// habit is "Fridays", and also the "Wednesday's" of "Wednesday's when I have the kids".
func habit(s lang.Sentence, i int) bool {
	return slices.Contains(lang.Weekdays[:], strings.TrimSuffix(s.Text(i), "s")) && strings.HasSuffix(s.Text(i), "s")
}

// date reads "25th", "fifth", "25th of December" or "December the 25th" at i. When there is none, to is 0.
func date(s lang.Sentence, i int) (day, month int, digits bool, to int) {
	if month = slices.Index(months, s.Text(i)); month > 0 {
		next := i + 1
		if s.Is(next, "the") {
			next++
		}
		if day, digits, to = ordinal(s, next); to > 0 {
			return day, month, digits, to
		}
		day, to = cardinal(s, next)
		// "May 25" is a day. "May 2 people", "may 9 am" and "may ten" can be the verb.
		if to == 0 || s.Is(to, counted...) || s.Is(to, "am", "pm", "oclock") || s.Is(i, "may") && !isDigits(s, next) {
			return 0, 0, false, 0
		}
		return day, month, true, to
	}
	if day, digits, to = ordinal(s, i); to > 0 {
		if month, end := monthAfter(s, to); end > 0 {
			return day, month, digits, end
		}
		// Without a month, "the first" points at an option.
		if !digits && !afterDay(s, i) && (day <= 3 || day < 21 && !s.Is(i-1, "the")) || s.Is(to, otherOnes...) {
			return 0, 0, false, 0
		}
		return day, 0, digits, to
	}
	if day, to = cardinal(s, i); to > 0 {
		if month, end := monthAfter(s, to); end > 0 {
			return day, month, true, end
		}
	}
	return 0, 0, false, 0
}

// monthAfter reads the month that follows a day at i: "of January", "January" or "of next month". When there is none, to is 0.
func monthAfter(s lang.Sentence, i int) (month, to int) {
	if s.Stop(i) != 0 {
		return 0, 0
	}
	if s.After(i, nextMonth) {
		return lang.NextMonth, i + 3
	}
	of := s.Is(i, "of")
	if of {
		i++
	}
	// "The 25th may work" has no month.
	if month = slices.Index(months, s.Text(i)); month < 1 || !of && s.Is(i, "may") {
		return 0, 0
	}
	return month, i + 1
}

var nextMonth = lang.NewPhrases("of next month")

func isDigits(s lang.Sentence, i int) bool {
	_, ok := s.Number(i)
	return ok
}

// cardinal reads the number of a day next to its month: "December 25" or "December twenty five". When there is none, to is 0.
func cardinal(s lang.Sentence, i int) (day, to int) {
	if s.Stop(i) != 0 && i > 0 {
		return 0, 0
	}
	day, ok := s.Number(i)
	to = i + 1
	if !ok {
		day, to = minuteWord(s, i)
	}
	if day < 1 || day > 31 || s.Is(i, "one") { // "in December one of us"
		return 0, 0
	}
	return day, to
}

// ordinal reads "25th", "fifth" or "twenty fifth" at i. When there is none, to is 0.
func ordinal(s lang.Sentence, i int) (day int, digits bool, to int) {
	if n, ok := s.Number(i); ok {
		if s.Is(i+1, "st", "nd", "rd", "th") {
			return n, true, i + 2
		}
		return 0, false, 0
	}
	if s.Is(i, "thirtieth") {
		return 30, false, i + 1
	}
	if n := slices.Index(ordinals, s.Text(i)); n > 0 {
		return n, false, i + 1
	}
	if ten := slices.Index(tens, s.Text(i)); ten == 2 || ten == 3 {
		if n := slices.Index(ordinals, s.Text(i+1)); n > 0 && n < 10 {
			return ten*10 + n, false, i + 2
		}
	}
	return 0, false, 0
}

// Times have a marker, or are a bare number.
func (e english) Times(s lang.Sentence, days []lang.Mention) []lang.Mention {
	return s.Corrected(lang.ScanTimes(s, days, e.timeAt), corrections...)
}

// Words that change a time for another: "nine, sorry, ten".
var corrections = []string{"sorry", "no", "wait", "actually", "i", "mean", "meant", "make", "that", "scratch", "oh", "oops", "rather", "better", "say", "um", "uh", "well", "if", "not"}

// timeAt reads the time at i. A To beyond i without a time says how much isn't one.
func (e english) timeAt(s lang.Sentence, i int) (lang.Mention, bool) {
	// Days leaves out a date it can't place, and its number is still not a time.
	if _, _, _, to := date(s, i); to > 0 {
		return lang.Mention{To: to}, false
	}
	m := lang.Mention{Kind: lang.Time, From: i, To: i + 1}
	if s.Is(i, "noon", "midday") {
		m.Hour, m.Half = 12, lang.Afternoon
		return m, true
	}
	if hour, minute, to := past(s, i); to > 0 {
		m.Hour, m.Minute, m.To = hour, minute, to
		return half(s, m), true
	}
	hour, ok := number(s, i)
	minutes := false
	if h, minute, isClock := s.Clock(i); isClock {
		hour, m.Minute, ok, minutes = h, minute, true, true
	}
	compact := false
	if h, minute, isCompact := s.Compact(i, "in", "since"); isCompact {
		hour, m.Minute, ok, compact = h, minute, true, true
	}
	if !ok {
		return lang.Mention{}, false
	}
	marked := s.Stop(i) == 0 && (s.Is(i-1, "at", "around", "about", "say") || s.Is(i-1, "it") && s.Is(i-2, "make") ||
		s.Is(i-1, "to", "for") && slices.ContainsFunc(s[:i], moves))
	if compact {
		marked = s.Stop(i) == 0 && s.Is(i-1, "at") // "about 1200" is an amount
	} else if !minutes {
		if minute, to := minuteAfter(s, m.To, marked); to > 0 {
			m.Minute, m.To, minutes = minute, to, true
		}
	}
	m.Hour = hour
	oclock := s.Stop(m.To) == 0 && s.Is(m.To, "oclock", "oclocks")
	if oclock {
		m.To++
	} else if s.After(m.To, oClock) {
		oclock = true
		m.To += 2
	}
	m = half(s, m)
	m.Weak = !marked && !minutes && !oclock && m.Half == lang.NoHalf &&
		!(hour <= 12 && s.Is(i-1, "like", "do") && s.Whole(s.Phrase(i, func(i int) bool { return e.Opens(s, i, nil) }), proposed))
	switch {
	// Three more numbers around it make it a piece of something longer, such as a phone number.
	case m.Weak && (s.Is(i-1, counters...) || s.Before(i, ofThe) || s.Is(i-1, "the") && s.After(m.To, both)), s.After(m.To, address):
		return m, false // "either of the two", "at 12 Main Street"
	case hour < 1 || hour > 23, s.Is(i-1, labels...), s.Stop(m.To) == 0 && s.Is(m.To, counted...), s.Extra(i, m.To, isNumber) >= 3:
		return m, false
	case m.Weak && s.Is(i-1, "shes", "hes"):
		return m, false // "she's five"
	case s.Is(i, "ones") && !s.Is(i-1, "at") && s.Stop(s.Back(i, filler...)) == 0:
		return m, false // "the first one's fine"
	case m.Weak && s.Is(i, "one"):
		return m, (s.Before(i, goFor) || s.Stop(s.Back(i, filler...)) != 0) && s.Stop(s.Forth(m.To, filler...)) != 0 // not "the first one"
	case m.Weak && s.Stop(m.To) == 0 && strings.HasSuffix(s.Text(m.To), "s") && !s.Is(m.To, notCounted...):
		return m, false // "two things"
	}
	return m, true
}

var (
	oClock   = lang.NewPhrases("o clock")
	counters = []string{"those", "these", "all", "any", "both", "other", "of", "were", "are", "us"}
	ofThe    = lang.NewPhrases("of the|those|these|your")
	both     = lang.NewPhrases("both|work|are|sound")
	proposed = lang.NewPhrases("like _ instead?", "but? can|could we do _ instead?") // "can we do two visits" is no time
	goFor    = lang.NewPhrases("go|going with|for", "take|say")
	address  = lang.NewPhrases("_ _? street|road|avenue|drive|lane|boulevard|court|place", "street|road|avenue|drive|lane|boulevard|court|place")
)

// past reads "half past ten", "half ten", "quarter to three" or "five to ten" at i. When there is none, to is 0.
func past(s lang.Sentence, i int) (hour, minute, to int) {
	if s.Is(i, "half") && s.Stop(i+1) == 0 {
		to = i + 1
		if s.Is(to, "past") {
			to++
		}
		if hour, ok := number(s, to); ok && hour >= 1 && hour <= 12 {
			return hour, 30, to + 1
		}
		return 0, 0, 0
	}
	at := i + 1
	if s.Is(i, "quarter") {
		minute = 15
	} else if minute, at = minuteWord(s, i); !slices.Contains([]int{5, 10, 20, 25}, minute) {
		return 0, 0, 0
	}
	hour, ok := number(s, at+1)
	if !ok || hour < 1 || hour > 12 || s.Stop(at) != 0 || s.Stop(at+1) != 0 {
		return 0, 0, 0
	}
	quarter := s.Is(i, "quarter")
	switch {
	case s.Is(at, "past") || quarter && s.Is(at, "after"):
		return hour, minute, at + 2
	// "From ten to three" is a range, and "I prefer ten to eleven" a choice.
	case quarter && s.Is(at, "to", "till", "til", "of", "before"),
		s.Is(at, "to", "till", "til") && !s.Is(i-1, "from", "between", "my") && !slices.ContainsFunc(s[:i], moves) && s.Find(0, i, ranges) < 0:
		return (hour+10)%12 + 1, 60 - minute, at + 2
	}
	return 0, 0, 0
}

func number(s lang.Sentence, i int) (int, bool) {
	if n, ok := s.Number(i); ok {
		return n, true
	}
	n := slices.Index(hours, strings.TrimSuffix(strings.TrimSuffix(s.Text(i), "ish"), "s")) // "tenish", "two's good"
	return n, n > 0 && n <= 12
}

// minuteAfter reads the minutes that follow an hour at i. When there are none, to is 0.
func minuteAfter(s lang.Sentence, i int, marked bool) (minute, to int) {
	if s.Stop(i) != 0 {
		return 0, 0
	}
	if n, ok := s.Number(i); ok {
		if n == 15 || n == 30 || n == 45 || marked && n >= 10 && n < 60 {
			return n, i + 1
		}
		return 0, 0
	}
	if s.Is(i, "oh", "o", "zero") {
		if n := slices.Index(hours, s.Text(i+1)); n > 0 && n < 10 {
			return n, i + 2
		}
		return 0, 0
	}
	minute, to = minuteWord(s, i)
	if to == i+2 && s.Is(i+1, "one") && !marked { // "the ten thirty one" is the one at 10:30
		minute, to = minute-1, to-1
	}
	// "Ten eleven twelve" is a list. "At nine twelve" is a time.
	if minute < 10 || minute < 13 && minute%5 != 0 && !marked {
		return 0, 0
	}
	return minute, to
}

func minuteWord(s lang.Sentence, i int) (minute, to int) {
	if n := slices.Index(hours, s.Text(i)); n > 0 {
		return n, i + 1
	}
	if ten := slices.Index(tens, strings.TrimSuffix(s.Text(i), "s")); ten > 1 {
		if n := slices.Index(hours, s.Text(i+1)); s.Stop(i+1) == 0 && n > 0 && n < 10 {
			return ten*10 + n, i + 2
		}
		return ten * 10, i + 1
	}
	return 0, 0
}

var (
	halfAfter  = lang.NewPhrases("in the")
	dayBetween = append(slices.Clone(lang.Weekdays[:]), "tomorrow")
)

// half reads the half of the day around a time: "9 in the morning", "9 on Friday morning", "tomorrow afternoon at 2".
func half(s lang.Sentence, m lang.Mention) lang.Mention {
	at := m.To
	if s.Stop(at) == 0 {
		switch {
		case s.Is(at, "am"):
			m.Half, m.To = lang.Morning, at+1
			return m
		case s.Is(at, "pm"):
			m.Half, m.To = lang.Afternoon, at+1
			return m
		case s.After(at, halfAfter) && partOfDay(s.Text(at+2)) != lang.NoHalf:
			m.Half, m.To = partOfDay(s.Text(at+2)), at+3
			return m
		case s.Is(at, "at", "this") && partOfDay(s.Text(at+1)) != lang.NoHalf:
			m.Half, m.To = partOfDay(s.Text(at+1)), at+2
			return m
		case s.Is(at, "tonight"):
			m.Half, m.To = lang.Night, at+1
			return m
		}
		if s.Is(at, "on") {
			at++
		}
		if s.Is(at, dayBetween...) && s.Stop(at+1) == 0 {
			m.Half = partOfDay(s.Text(at + 1))
		}
	}
	if before := s.Back(m.From, "at", "around", "about"); m.Half == lang.NoHalf && s.Stop(before) == 0 && !s.Is(before-2, "good") {
		m.Half = partOfDay(s.Text(before - 1))
	}
	return m
}

func partOfDay(word string) lang.Half {
	switch word {
	case "morning":
		return lang.Morning
	case "afternoon", "evening":
		return lang.Afternoon
	case "night", "tonight":
		return lang.Night
	}
	return lang.NoHalf
}

func isNumber(word string) bool {
	return slices.Contains(hours, word) || slices.Contains(tens, word)
}

// moves says that a word is about changing a visit.
func moves(w lang.Word) bool {
	return slices.ContainsFunc([]string{"mov", "chang", "switch", "push", "resched", "swap", "bring", "shift"},
		func(stem string) bool { return strings.HasPrefix(w.Text, stem) })
}

// Refused is a value the caller turns down.
func (english) Refused(s lang.Sentence, m lang.Mention) (before, after bool) {
	start := s.Back(m.From, articles...)
	before = s.Before(start, refusedBefore) && !s.Before(start, invited) ||
		(m.Kind == lang.Choice || m.Habit) && s.Is(m.From-1, "no") && s.Stop(m.From) == 0 || m.Kind == lang.Choice && s.Before(start, unwanted) // "a cleaning, no whitening", "no Mondays"
	after = s.After(m.To, refusedAfter) || s.Stop(m.To) == '?' && s.Is(m.To, "no", "nope") && s.Stop(m.To+1) != 0
	return before, after
}

// Elsewhere is a visit they have, or their own life.
func (e english) Elsewhere(s lang.Sentence, m lang.Mention, all []lang.Mention, things []lang.Sentence) bool {
	start := s.Back(m.From, "on", "for", "at", "is", "the", "this", "next", "around", "about")
	if s.Before(s.Back(m.From, "the", "this", "next", "around", "about"), outside) || s.After(m.To, busy) {
		return true
	}
	if m.Kind == lang.Day {
		if s.Before(start, after) || s.Before(s.Back(m.From, "on"), dayOut) || s.Is(m.From, "today") && s.Before(m.From, todayOut) {
			return true
		}
		if s.Before(start, fromOrOne) && !s.Before(s.Back(start, "from"), aWeek) {
			return true
		}
	} else {
		if s.Before(s.Back(m.From, "like", "around", "about", "maybe"), atLeast) || s.After(m.To, orMore) {
			return true
		}
		if s.Before(m.From, dueBy) || s.Before(m.From, hourOut) || s.Is(m.From-1, "from") && s.Is(m.To, "to") {
			return true
		}
		for _, d := range all { // "my 10 o'clock to Friday at 11": the new time can only come after the new day
			if d.Kind == lang.Day && d.From > m.From && s.Is(d.From-1, "to") {
				return true
			}
		}
	}
	return outranked(s, m, all) || s.Before(start, my) && !s.Before(start-1, wanting) || e.visit(s, m, start, things)
}

var (
	my        = lang.NewPhrases("my")
	have      = lang.NewPhrases("i|we have|got", "ive|weve got")
	gone      = lang.NewPhrases("is|was gone|off|canceled|cancelled|out")
	after     = lang.NewPhrases("after")
	aWeek     = lang.NewPhrases("week")
	fromOrOne = lang.NewPhrases("from", "the one on")
)

var (
	ranges   = lang.NewPhrases("any", "anytime", "free", "available", "availability", "open", "between", "everything", "every", "all", "prefer*", "hours")
	chosen   = lang.NewPhrases("prefer*")
	between  = lang.NewPhrases("between")
	fromHere = lang.NewPhrases("from")
)

// outranked is a value that another one leaves without a say: the end of a range ("Monday to Friday"), or what is less liked
// ("I prefer Monday to Friday"). "From Monday to Tuesday" moves a visit, unless it says when they are free.
func outranked(s lang.Sentence, m lang.Mention, all []lang.Mention) bool {
	for _, o := range all {
		a, b := o, m
		if m.From < o.From {
			a, b = m, o
		}
		if o == m || o.Kind != m.Kind || a.To >= b.From {
			continue
		}
		start := s.Back(a.From, "the", "on", "at")
		if s.Is(a.To, "and") && s.Only(a.To, b.From, "and", "the", "on", "at") && s.Before(start, between) {
			return true
		}
		if !s.Is(a.To, "to", "through", "thru", "till", "til", "until") || !s.Only(a.To, b.From, "to", "through", "thru", "till", "til", "until", "the", "on", "at") {
			continue
		}
		if s.Find(0, a.From, chosen) >= 0 && s.Is(a.To, "to") {
			return b == m
		}
		moved := slices.ContainsFunc(s[:a.From], moves) || slices.ContainsFunc(s[:a.From], func(w lang.Word) bool { return w.Text == "my" })
		if s.Is(a.To, "to") && (moved || m.Kind == lang.Day && s.Before(start, fromHere) && s.Find(0, a.From, ranges) < 0) {
			continue
		}
		return true
	}
	return false
}

// visit says that the value names a visit they have: "my cleaning on Thursday" or "the Thursday visit".
func (english) visit(s lang.Sentence, m lang.Mention, start int, things []lang.Sentence) bool {
	if s.Stop(start) == 0 {
		for from := start - 1; from >= 0 && from >= start-6; from-- {
			if !(s.Is(from, visits...) && start == from+1 || s.Named(from, start, things)) {
				continue
			}
			if s.Before(from, theirs) {
				return !s.Before(s.Back(from, "i", "we", "have", "got", "a", "an", "my"), asking)
			}
			for owner := from - 1; owner >= 0 && owner >= from-3; owner-- { // "my next cleaning", "my son's cleaning"
				if s.Stop(owner+1) != 0 || s.Is(owner, "a", "an", "the", "and", "for", "to") {
					break
				}
				if s.Is(owner, "my") {
					return !s.Before(owner, wanting)
				}
			}
		}
	}
	if m.Kind == lang.Day && s.Stop(start) == 0 && s.Before(start, have) { // "change a cleaning I have on Thursday"
		at := s.Back(start, "i", "we", "have", "got", "ive", "weve") - 1
		if s.Is(at, visits...) || s.Named(at, at+1, things) {
			return true
		}
	}
	if s.Stop(m.To) != 0 || !s.Is(m.From-1, "the") {
		return false
	}
	changes := slices.ContainsFunc(s[:m.From], func(w lang.Word) bool { return moves(w) || strings.HasPrefix(w.Text, "cancel") })
	if s.Is(m.To, "one") {
		return changes || s.After(m.To+1, gone)
	}
	named := false
	for to := m.To + 1; to <= min(m.To+5, len(s)); to++ {
		named = named || (s.Is(m.To, visits...) && to == m.To+1 || s.Named(m.To, to, things))
	}
	return named && (changes || m.Kind == lang.Day && !s.Before(m.From-1, taking))
}

// Joined is a list: "not Monday or Tuesday".
func (english) Joined(s lang.Sentence, a, b lang.Mention) bool {
	return s.Is(a.To, "or", "and", "nor") && s.Only(a.To, b.From, append([]string{"or", "and", "nor"}, articles...)...)
}

// Linked is one moment: "my 10 o'clock on Thursday".
func (english) Linked(s lang.Sentence, a, b lang.Mention, _ bool) bool {
	return s.Only(a.To, b.From, "on", "at", "the", "around", "about")
}

// SayDay writes "Monday".
func (english) SayDay(day string) string { return strings.ToUpper(day[:1]) + day[1:] }

// SayTime writes "nine", "nine oh five" or "nine forty-five".
func (english) SayTime(hour, minute int) string {
	if hour == 12 && minute == 0 {
		return "noon"
	}
	text := hours[(hour+11)%12+1]
	switch {
	case minute == 0:
		return text
	case minute < 10:
		return text + " oh " + hours[minute]
	case minute < 20:
		return text + " " + hours[minute]
	case minute%10 == 0:
		return text + " " + tens[minute/10]
	}
	return text + " " + tens[minute/10] + "-" + hours[minute%10]
}
