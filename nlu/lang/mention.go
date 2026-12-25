package lang

import (
	"slices"
	"time"
)

// Weekdays are the canonical days.
var Weekdays = [7]string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

// NoWeekday is a day that can't be one of the next seven, such as "the 5th" on the 23rd.
const NoWeekday = -1

// Kind is what a Mention is about.
type Kind int

// The kinds of mentions.
const (
	Day Kind = iota
	Time
	Choice
)

// Half is the half of the day the caller said.
type Half int

// The halves. Night is an afternoon whose twelve is midnight.
const (
	NoHalf Half = iota
	Morning
	Afternoon
	Night
)

// Mention is a value in a sentence, in the words from From up to To.
type Mention struct {
	Kind     Kind
	From, To int

	Weekday int  // of a Day: an index of Weekdays, or NoWeekday
	Habit   bool // a Day of every week, such as "Fridays": the visit is on one only when the clause wants it
	Date    bool // a Day said as a day of the month

	Hour, Minute int // of a Time, as said: "two thirty" is 2 and 30
	Half         Half
	Weak         bool // a bare number, a time only when we just asked for one

	choice string
}

// hours are the hours of the 24-hour clock it can be, the likeliest first.
func (m Mention) hours() []int {
	if m.Hour > 12 {
		return []int{m.Hour}
	}
	early := m.Hour % 12
	switch {
	case m.Half == Morning, m.Half == Night && early == 0:
		return []int{early}
	case m.Half != NoHalf:
		return []int{early + 12}
	}
	return []int{early, early + 12}
}

// Calendar knows the days around the call.
type Calendar struct {
	today time.Time
	known bool
}

func newCalendar(date string) Calendar {
	today, err := time.Parse(time.DateOnly, date)
	return Calendar{today, err == nil}
}

// In is the weekday some days from now. False when the date of the call isn't known.
func (c Calendar) In(days int) (weekday int, ok bool) {
	return index(c.today.AddDate(0, 0, days)), c.known
}

// NextWeek is a weekday of the week that starts next Monday. It is NoWeekday when that is more than seven days away.
func (c Calendar) NextWeek(weekday int) int {
	if c.known && 7-index(c.today)+weekday > 7 {
		return NoWeekday
	}
	return weekday
}

// NextMonth is the month after the one of the call: "the 1st of next month".
const NextMonth = -1

// On is the weekday of a day of the month, today or in the next seven days. The month is 1 to 12, 0 when none was said, or
// NextMonth. Any other day is NoWeekday when it is certainly a day: it has a month, was said in digits or comes after its
// weekday. Otherwise it is none, since "the fifth" can be an option.
func (c Calendar) On(day, month int, certain bool) (weekday int, ok bool) {
	if !c.known || day < 1 || day > 31 {
		return 0, false
	}
	if month == NextMonth {
		month = int(c.today.Month())%12 + 1
	}
	for i := range 8 {
		if d := c.today.AddDate(0, 0, i); d.Day() == day {
			if month != 0 && month != int(d.Month()) {
				return NoWeekday, true
			}
			return index(d), true
		}
	}
	return NoWeekday, certain || month != 0
}

// has says that one of the days from now to a week from now is that weekday and suits.
func (c Calendar) has(weekday int, suits func(d time.Time) bool) bool {
	for i := range 8 {
		if d := c.today.AddDate(0, 0, i); index(d) == weekday && suits(d) {
			return true
		}
	}
	return false
}

// Far is how a language says that a day isn't one of the next seven. It counts right before a day and right after it, so
// "I'm away next month, Monday at ten" is about this week.
type Far struct {
	Always Phrases  // "next month"
	Months []string // from 1 to 12
	In     Phrases  // before a month: "in"
	Feasts []Feast  // a day after one can still be close: "Monday after Christmas"
	Around Words    // can come between the day and those: "at"
	Number func(word string) bool
}

// Feast is a day with a name, and the phrases for "after it".
type Feast struct {
	After      Phrases
	Month, Day int
}

// Place makes NoWeekday of each day that the words around it put further away: "Monday next month".
func (c Calendar) Place(s Sentence, days []Mention, far Far) []Mention {
	for i, d := range days {
		if c.known && !d.Date && d.Weekday != NoWeekday && c.isFar(s, d, far) {
			days[i].Weekday = NoWeekday
		}
	}
	return days
}

func (c Calendar) isFar(s Sentence, d Mention, far Far) bool {
	between := func(i int) bool { return far.Around[s.Text(i)] || far.Number(s.Text(i)) }
	for i := d.To; s.Stop(i) == 0; i++ {
		month := 0
		if s.After(i, far.In) {
			month = slices.Index(far.Months, s.Text(i+1))
		}
		if c.beyond(d.Weekday, month, far, func(ps Phrases) bool { return s.After(i, ps) }) {
			return true
		}
		if !between(i) {
			break
		}
	}
	for i := d.From; s.Stop(i) == 0; i-- {
		month := 0
		if s.Before(i-1, far.In) {
			month = slices.Index(far.Months, s.Text(i-1))
		}
		if c.beyond(d.Weekday, month, far, func(ps Phrases) bool { return s.Before(i, ps) }) {
			return true
		}
		if !between(i - 1) {
			break
		}
	}
	return false
}

// beyond says that what was said of a weekday, a month or one of the phrases, fits none of the next seven days.
func (c Calendar) beyond(weekday, month int, far Far, said func(ps Phrases) bool) bool {
	if said(far.Always) {
		return true
	}
	for _, f := range far.Feasts {
		if said(f.After) {
			return !c.has(weekday, func(d time.Time) bool {
				for i := range 7 { // the feast is in the week before the day
					if before := d.AddDate(0, 0, -i-1); int(before.Month()) == f.Month && before.Day() == f.Day {
						return true
					}
				}
				return false
			})
		}
	}
	return month > 0 && !c.has(weekday, func(d time.Time) bool { return int(d.Month()) == month })
}

func index(d time.Time) int { return (int(d.Weekday()) + 6) % 7 }

// MergeDays makes one day of a weekday and its date: "Friday the 25th". Between them there can only be one of the words.
func MergeDays(s Sentence, days []Mention, between ...string) []Mention {
	slices.SortFunc(days, func(a, b Mention) int { return a.From - b.From })
	var out []Mention
	for _, d := range days {
		if n := len(out) - 1; n >= 0 && d.Date && !out[n].Date && s.Only(out[n].To, d.From, between...) {
			out[n].To, out[n].Weekday, out[n].Date = d.To, d.Weekday, true
			continue
		}
		out = append(out, d)
	}
	return out
}

// ScanTimes reads a time at every word that isn't of a day. Read returns how far it got even when there is no time, so
// that nothing inside is read again.
func ScanTimes(s Sentence, days []Mention, read func(s Sentence, i int) (Mention, bool)) []Mention {
	var out []Mention
	for i := 0; i < len(s); i++ {
		if slices.ContainsFunc(days, func(d Mention) bool { return d.From <= i && i < d.To }) {
			continue
		}
		m, ok := read(s, i)
		if ok {
			out = append(out, m)
		}
		i = max(i, m.To-1)
	}
	return out
}

func clock(text string) (hour, minute int, ok bool) {
	t, err := time.Parse("15:04", text)
	return t.Hour(), t.Minute(), err == nil
}
