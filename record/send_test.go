package record

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fonoster/answr/providers/secret"
)

const said = "My name is Ana Perez"

type receiver func(uuid string, r *http.Request) (int, error)

func (f receiver) RoundTrip(r *http.Request) (*http.Response, error) {
	var v struct{ UUID string }
	if err := json.UnmarshalRead(r.Body, &v, json.MatchCaseInsensitiveNames(true)); err != nil {
		return nil, err
	}
	status, err := f(v.UUID, r)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://elsewhere.example/"}},
		Body: io.NopCloser(strings.NewReader(said)), Request: r}, nil
}

func sender(t *testing.T, log io.Writer, f receiver) *Sender {
	t.Helper()
	t.Setenv("ANSWR_TEST_KEY", "not-a-real-key")
	key, err := secret.Resolve("${ANSWR_TEST_KEY}")
	if err != nil {
		t.Fatal(err)
	}
	s := NewSender("https://example.com/records?token=not-a-real-token", key, slog.New(slog.NewTextHandler(log, nil)))
	s.client.Transport = f
	return s
}

func one(uuid string) VCon { return VCon{UUID: uuid, Dialog: []Dialog{{Body: said}}} }

// The tests run on the clock of synctest, so the pauses take no time.

func TestREC009_ARecordIsTriedAFewTimesWithTheSameUUID(t *testing.T) {
	down := errors.New("connection refused")
	for name, c := range map[string]struct {
		answers []any           // a status or an error. The last one repeats
		at      []time.Duration // of each try
		reason  string          // "" when it arrives
	}{
		"it arrives":           {[]any{204}, []time.Duration{0}, ""},
		"it arrives at last":   {[]any{503, down, 429, 200}, []time.Duration{0, time.Second, 6 * time.Second, 36 * time.Second}, ""},
		"it never does":        {[]any{500}, []time.Duration{0, time.Second, 6 * time.Second, 36 * time.Second}, `"HTTP 500"`},
		"nobody is there":      {[]any{down}, []time.Duration{0, time.Second, 6 * time.Second, 36 * time.Second}, `"connection refused"`},
		"the key is wrong":     {[]any{401}, []time.Duration{0}, `"HTTP 401"`},
		"it is sent elsewhere": {[]any{307}, []time.Duration{0}, `"HTTP 307"`},
		"a try takes too long": {[]any{time.Minute, 200}, []time.Duration{0, 11 * time.Second}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			synctest.Test(t, func(t *testing.T) {
				began := time.Now()
				var at []time.Duration
				s := sender(t, &log, func(uuid string, r *http.Request) (int, error) {
					at = append(at, time.Since(began))
					if uuid != "u1" || r.Header.Get("Authorization") != "Bearer not-a-real-key" || r.Header.Get("Content-Type") != "application/vcon" {
						t.Errorf("got %q with %v", uuid, r.Header)
					}
					switch answer := c.answers[min(len(at), len(c.answers))-1].(type) {
					case int:
						return answer, nil
					case time.Duration:
						<-r.Context().Done()
						return 0, r.Context().Err()
					case error:
						return 0, answer
					}
					panic("no answer")
				})
				s.Send(one("u1"))
				time.Sleep(2 * time.Minute)
				s.Stop(t.Context())
				if !slices.Equal(at, c.at) {
					t.Errorf("tried at %v, want %v", at, c.at)
				}
			})
			got := log.String()
			if c.reason == "" && got != "" || c.reason != "" && !strings.HasSuffix(got, "uuid=u1 reason="+c.reason+"\n") ||
				strings.Contains(got, "Ana") || strings.Contains(got, "not-a-real") {
				t.Errorf("logged %q", got)
			}
		})
	}
}

func TestREC010_SendNeverWaitsAndTheQueueHasALimit(t *testing.T) {
	var log bytes.Buffer
	synctest.Test(t, func(t *testing.T) {
		arrived := make(chan string, 2*maxWaiting)
		open := make(chan struct{})
		s := sender(t, &log, func(uuid string, r *http.Request) (int, error) {
			<-open
			arrived <- uuid
			return 200, nil
		})
		began := time.Now()
		for range senders {
			s.Send(one("busy"))
		}
		synctest.Wait()
		for range maxWaiting {
			s.Send(one("waits"))
		}
		s.Send(one("lost"))
		if took := time.Since(began); took != 0 {
			t.Errorf("Send took %v", took)
		}
		close(open)
		s.Stop(t.Context())
		if len(arrived) != senders+maxWaiting {
			t.Errorf("%d arrived", len(arrived))
		}
		s.Send(one("late"))
	})
	if got := log.String(); strings.Count(got, "\n") != 2 || !strings.Contains(got, `uuid=lost reason="1000 others are waiting"`) ||
		!strings.Contains(got, `uuid=late reason="the server stopped"`) {
		t.Errorf("logged %s", got)
	}
}

func TestREC011_StopSendsWhatWaitsWithinItsLimit(t *testing.T) {
	t.Run("without pauses", func(t *testing.T) {
		var log bytes.Buffer
		synctest.Test(t, func(t *testing.T) {
			tries := 0
			s := sender(t, &log, func(string, *http.Request) (int, error) {
				if tries++; tries < 4 {
					return 503, nil
				}
				return 200, nil
			})
			s.Send(one("u1"))
			time.Sleep(2 * time.Second) // it waits for the third try
			began := time.Now()
			s.Stop(t.Context())
			if took := time.Since(began); took != 0 || tries != 4 {
				t.Errorf("Stop took %v, and there were %d tries", took, tries)
			}
		})
		if log.Len() > 0 {
			t.Errorf("logged %s", &log)
		}
	})
	t.Run("a receiver that hangs", func(t *testing.T) {
		var log bytes.Buffer
		synctest.Test(t, func(t *testing.T) {
			s := sender(t, &log, func(_ string, r *http.Request) (int, error) {
				<-r.Context().Done()
				return 0, r.Context().Err()
			})
			for range 50 {
				s.Send(one("u1"))
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			began := time.Now()
			s.Stop(ctx)
			if took := time.Since(began); took != 3*time.Second {
				t.Errorf("Stop took %v", took)
			}
		})
		if n := strings.Count(log.String(), `uuid=u1 reason="the server stopped"`); n != 50 {
			t.Errorf("logged %d: %s", n, &log)
		}
	})
}
