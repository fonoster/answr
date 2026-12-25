// Command clinic is the booking service of the dental example: it answers its six tools, and keeps the visits in memory.
// It has no key, and only this machine can reach it.
package main

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
)

const address = "127.0.0.1:8099" // graph.json and agent.yaml have it too

func main() {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("the clinic listens on %s\n", address)
	log.Fatal(http.Serve(listener, newClinic(os.Stdout)))
}

var (
	days     = []string{"monday", "tuesday", "wednesday", "thursday", "friday"}
	services = []string{"cleaning", "checkup", "whitening"}
	times    = halfHours()
)

// halfHours are the starts of a visit, from 09:00 to 16:30.
func halfHours() []string {
	var out []string
	for hour := 9; hour < 17; hour++ {
		out = append(out, fmt.Sprintf("%02d:00", hour), fmt.Sprintf("%02d:30", hour))
	}
	return out
}

type visit struct{ service, day, time, name string }

func (v visit) String() string {
	return fmt.Sprintf("%s, %s at %s, %s", v.service, v.day, v.time, v.name)
}

type clinic struct {
	out io.Writer // a line for each visit that is booked, moved or canceled

	mu       sync.Mutex // for a whole request, so that one sent twice at once is done once
	visits   []visit
	answered map[string]reply // by Idempotency-Key
}

func newClinic(out io.Writer) http.Handler {
	c := &clinic{out: out, answered: map[string]reply{}}
	for _, time := range []string{"09:00", "09:30", "10:00"} {
		c.visits = append(c.visits, visit{day: "friday", time: time})
	}
	mux := http.NewServeMux()
	for name, tool := range map[string]func(arguments) reply{
		"check_availability": c.check,
		"first_opening":      c.first,
		"book_visit":         c.book,
		"find_visit":         c.find,
		"move_visit":         c.move,
		"cancel_visit":       c.cancel,
	} {
		mux.HandleFunc("POST /"+name, func(w http.ResponseWriter, r *http.Request) { c.serve(w, r, tool) })
	}
	return mux
}

type arguments struct {
	Service string `json:"service"`
	Day     string `json:"day"`
	Time    string `json:"time"`
	Name    string `json:"name"`
}

type fields map[string]string

type reply struct {
	status  int
	Outcome string `json:"outcome"`
	Fields  fields `json:"fields,omitzero"`
}

func say(outcome string, f fields) reply { return reply{http.StatusOK, outcome, f} }

// refuse has no outcome of the tools, so the agent hears an error.
func refuse(status int, why string) reply { return reply{status, why, nil} }

func (c *clinic) serve(w http.ResponseWriter, r *http.Request, tool func(arguments) reply) {
	var a arguments
	if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 1<<16), &a); err != nil {
		write(w, refuse(http.StatusBadRequest, "not_json"))
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := r.Header.Get("Idempotency-Key")
	answer, done := c.answered[key]
	if !done {
		answer = tool(a)
		if key != "" {
			c.answered[key] = answer
		}
	}
	write(w, answer)
}

func write(w http.ResponseWriter, r reply) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(r.status)
	json.MarshalWrite(w, r)
}

func (c *clinic) isOpen(day, time string) bool {
	return slices.Contains(days, day) && slices.Contains(times, time) &&
		!slices.ContainsFunc(c.visits, func(v visit) bool { return v.day == day && v.time == time })
}

// firstOpen is the first open time of a day from another one on, or "".
func (c *clinic) firstOpen(day, from string) string {
	for _, time := range times {
		if time >= from && c.isOpen(day, time) {
			return time
		}
	}
	return ""
}

// of finds the last visit that was booked under a name, or -1.
func (c *clinic) of(name string) int {
	for i, v := range slices.Backward(c.visits) {
		if name != "" && strings.EqualFold(v.name, name) {
			return i
		}
	}
	return -1
}

func (c *clinic) check(a arguments) reply {
	if c.isOpen(a.Day, a.Time) {
		return say("open", nil)
	}
	offer := c.firstOpen(a.Day, a.Time)
	if offer == "" {
		offer = c.firstOpen(a.Day, "")
	}
	if offer == "" {
		return say("full", nil)
	}
	return say("taken", fields{"offer_day": a.Day, "offer_time": offer})
}

func (c *clinic) first(a arguments) reply {
	if time := c.firstOpen(a.Day, ""); time != "" {
		return say("found", fields{"first_time": time})
	}
	return say("full", nil)
}

func (c *clinic) book(a arguments) reply {
	if !c.isOpen(a.Day, a.Time) || !slices.Contains(services, a.Service) || a.Name == "" {
		return refuse(http.StatusConflict, "not_booked")
	}
	v := visit{a.Service, a.Day, a.Time, a.Name}
	c.visits = append(c.visits, v)
	fmt.Fprintf(c.out, "booked: %s\n", v)
	return say("booked", nil)
}

func (c *clinic) find(a arguments) reply {
	i := c.of(a.Name)
	if i < 0 {
		return say("not_found", nil)
	}
	v := c.visits[i]
	return say("found", fields{"current_service": v.service, "current_day": v.day, "current_time": v.time})
}

func (c *clinic) move(a arguments) reply {
	i := c.of(a.Name)
	if i < 0 || !c.isOpen(a.Day, a.Time) {
		return refuse(http.StatusConflict, "not_moved")
	}
	c.visits[i].day, c.visits[i].time = a.Day, a.Time
	fmt.Fprintf(c.out, "moved: %s\n", c.visits[i])
	return say("moved", nil)
}

func (c *clinic) cancel(a arguments) reply {
	i := c.of(a.Name)
	if i < 0 {
		return refuse(http.StatusConflict, "not_canceled")
	}
	fmt.Fprintf(c.out, "canceled: %s\n", c.visits[i])
	c.visits = slices.Delete(c.visits, i, i+1)
	return say("canceled", nil)
}
