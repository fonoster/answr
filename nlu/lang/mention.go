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
// NextMonth. Any other day is NoWeekday when it is certainly a day: it has a month, or it was said in digits. Otherwise it
// is none, since "the fifth" can be an option.
func (c Calendar) On(day, month int, digits bool) (weekday int, ok bool) {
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
	return NoWeekday, digits || month != 0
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
