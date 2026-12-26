package main

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fonoster/answr/providers/fake"
)

const recordsKey = "not-a-real-records-key"

// receiver takes records as an app would: by uuid, so one that comes twice counts once.
type receiver struct {
	url string

	mu     sync.Mutex
	tries  int
	answer func(try int) int // the status, after as long as it likes. The record is kept anyway
	byUUID map[string]recorded
}

type recorded struct {
	UUID   string `json:"uuid"`
	Dialog []struct {
		Body string `json:"body"`
	} `json:"dialog"`
	Analysis []struct {
		Body struct {
			Status string `json:"status"`
		} `json:"body"`
	} `json:"analysis"`
}

func receiveRecords(t *testing.T) *receiver {
	t.Helper()
	t.Setenv("ANSWR_TEST_RECORDS", recordsKey)
	r := &receiver{byUUID: map[string]recorded{}, answer: func(int) int { return http.StatusNoContent }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		data, err := io.ReadAll(req.Body)
		var v recorded
		if err != nil || json.Unmarshal(data, &v) != nil || v.UUID == "" || len(v.Analysis) != 1 {
			t.Errorf("got %s (%v)", data, err)
			return
		}
		if req.Method != http.MethodPost || req.URL.Path != "/records" || req.Header.Get("Authorization") != "Bearer "+recordsKey {
			t.Errorf("got %s %s with %v", req.Method, req.URL, req.Header)
		}
		r.mu.Lock()
		r.byUUID[v.UUID] = v
		r.tries++
		try := r.tries
		r.mu.Unlock()
		w.WriteHeader(r.answer(try))
		w.Write(data) // a careless receiver repeats it, and it must not reach the log
	}))
	t.Cleanup(server.Close)
	r.url = server.URL
	return r
}

func (r *receiver) config() string {
	return "\nrecords: { url: \"" + r.url + "/records\", key: \"${ANSWR_TEST_RECORDS}\" }\n"
}

func (r *receiver) count() (records, tries int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.byUUID), r.tries
}

// byStatus gives what was said in each record.
func (r *receiver) byStatus(t *testing.T) map[string][][]string {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string][][]string{}
	for _, v := range r.byUUID {
		var said []string
		for _, d := range v.Dialog {
			said = append(said, d.Body)
		}
		status := v.Analysis[0].Body.Status
		out[status] = append(out[status], said)
	}
	return out
}

func TestServeRecords(t *testing.T) {
	open, bundle := dentalBundle(t)
	var fakes *fake.Providers
	begin := func(t *testing.T, patience time.Duration, answer func(int) int) (*server, *receiver, func(session string) *conversation) {
		t.Helper()
		fakes = startFakes(t)
		r := receiveRecords(t)
		if answer != nil {
			r.answer = answer
		}
		cmd := serveCommand(open)
		cmd.patience = patience
		s := startServe(t, cmd, "--config", writeConfig(t,
			anyPort+ownLLM(fakes)+r.config()+"agents: { front-desk: "+unpackLive(t, bundle, ownModel)+" }\n"))
		if want := "Records of calls are sent to " + strings.TrimPrefix(r.url, "http://"); s.lines[len(s.lines)-1] != want {
			t.Errorf("got %q, want %q", s.lines, want)
		}
		return s, r, func(session string) *conversation {
			return &conversation{server: s, session: session, tools: clinicTools(t)}
		}
	}
	book := func(t *testing.T, c *conversation) {
		t.Helper()
		c.says(t, checkup, tenThirty)
		c.says(t, "yes please", "What's your first and last name?")
		c.says(t, "Ana Perez", "Shall I book it?")
		c.says(t, "yes", "Friday at ten thirty.")
		c.says(t, "bye", "Have a great day!")
	}
	silent := func(t *testing.T, s *server) {
		t.Helper()
		for _, hidden := range []string{recordsKey, "checkup", "parrot", "Ana", "Bright Smile"} {
			if strings.Contains(s.log.String(), hidden) {
				t.Errorf("the log has %q: %s", hidden, s.log)
			}
		}
	}

	t.Run("a receiver that fails after it took the record", func(t *testing.T) {
		s, r, call := begin(t, 20*time.Second, func(try int) int {
			if try == 1 {
				return http.StatusInternalServerError
			}
			return http.StatusOK
		})
		book(t, call("call-1"))
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if _, tries := r.count(); tries == 2 {
				break
			}
		}
		if records, tries := r.count(); records != 1 || tries != 2 {
			t.Errorf("got %d records in %d tries", records, tries)
		}
		if got := r.byStatus(t)["ended"]; len(got) != 1 || len(got[0]) < 11 || !slices.Contains(got[0], "Ana Perez") {
			t.Errorf("got %q", got)
		}
		if code := s.stop(); code != 0 || strings.Contains(s.log.String(), "level=ERROR") {
			t.Errorf("exit code %d: %s", code, s.log)
		}
		silent(t, s)
	})

	t.Run("a slow receiver delays no reply and stopping sends what waits", func(t *testing.T) {
		release := make(chan struct{})
		s, r, call := begin(t, 20*time.Second, func(int) int { <-release; return http.StatusOK })
		for _, id := range []string{"1", "2", "3", "4", "5", "6"} { // more than are sent at once
			call(id).says(t, "bye", "Have a great day!")
		}
		call("open").says(t, checkup, tenThirty)
		if records, _ := r.count(); records > 4 {
			t.Errorf("%d were sent at once", records)
		}
		time.AfterFunc(200*time.Millisecond, func() { close(release) })
		if code := s.stop(); code != 0 || !strings.Contains(s.log.String(), "stopped with 1 open call") {
			t.Errorf("exit code %d: %s", code, s.log)
		}
		if got := r.byStatus(t); len(got["ended"]) != 6 || len(got["open"]) != 1 || got["open"][0][1] != checkup {
			t.Errorf("got %q", got)
		}
		silent(t, s)
	})

	t.Run("a turn that is cut doesn't take the other records with it", func(t *testing.T) {
		s, r, call := begin(t, 400*time.Millisecond, nil)
		call("idle").says(t, checkup, tenThirty)
		fakes.LLM.Set(fake.Behavior[fake.Reply]{DelayMs: 3000, Script: []fake.Reply{{Content: "Sure."}}})
		go func() {
			if resp, err := http.DefaultClient.Do(call("cut").next("can I bring my parrot?").http(t.Context(), s.url)); err == nil {
				resp.Body.Close()
			}
		}()
		for len(fakes.LLM.Requests()) == 0 {
			time.Sleep(time.Millisecond)
		}
		if code := s.stop(); code != 1 || !strings.Contains(s.log.String(), `msg="a call has no record: its turn didn't end in time" session=cut`) {
			t.Errorf("exit code %d: %s", code, s.log)
		}
		if got := r.byStatus(t); len(got["open"]) != 1 || len(got) != 1 {
			t.Errorf("got %q", got)
		}
		silent(t, s)
	})

	t.Run("a receiver that hangs doesn't hold up the stop", func(t *testing.T) {
		release := make(chan struct{})
		s, _, call := begin(t, 300*time.Millisecond, func(int) int { <-release; return http.StatusOK })
		defer close(release)
		call("1").says(t, "bye", "Have a great day!")
		began := time.Now()
		if code := s.stop(); code != 0 || time.Since(began) > 5*time.Second {
			t.Errorf("exit code %d after %v: %s", code, time.Since(began), s.log)
		}
		if log := s.log.String(); strings.Count(log, `msg="a record was not sent" uuid=`) != 1 || !strings.Contains(log, `reason="the server stopped"`) {
			t.Errorf("got the log %s", log)
		}
		silent(t, s)
	})
}
