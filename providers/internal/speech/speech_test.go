package speech

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/providers/secret"
)

const fakeKey = "not-a-real-key"

func ask(t *testing.T, ctx context.Context, rate int, h http.HandlerFunc) (io.ReadCloser, error) {
	t.Helper()
	t.Setenv("ANSWR_TEST_KEY", fakeKey)
	key, err := secret.Resolve("${ANSWR_TEST_KEY}")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	p, err := New("voice", server.URL, key)
	if err != nil {
		t.Fatal(err)
	}
	return p.Speak(ctx, rate, Request{
		Path: "say", Body: "hello", KeyHeader: "Authorization", RequestIDHeader: "X-Id",
		WrongAudio:  func(string) string { return "" },
		ReadFailure: func(data []byte) (string, string) { return string(data), "from-body " + fakeKey },
	})
}

func TestStatuses(t *testing.T) {
	for status, want := range map[int]providers.Kind{
		301: providers.KindBadAnswer, 204: providers.KindBadAnswer, 400: providers.KindBadRequest, 401: providers.KindAuth,
		402: providers.KindBadRequest, 403: providers.KindAuth, 404: providers.KindBadRequest, 408: providers.KindTimeout,
		413: providers.KindBadRequest, 429: providers.KindUnavailable, 500: providers.KindUnavailable, 504: providers.KindTimeout,
	} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			requests := 0
			_, err := ask(t, t.Context(), 8000, func(w http.ResponseWriter, r *http.Request) {
				requests++
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(status)
				io.WriteString(w, "your key is "+fakeKey)
			})
			got, ok := errors.AsType[*providers.Error](err)
			if !ok || got.Kind != want || got.Status != status || got.RequestID != "from-body [secret]" {
				t.Fatalf("got %v, want %s", err, want)
			}
			if strings.Contains(err.Error(), fakeKey) || want == providers.KindAuth && got.Message != "" {
				t.Errorf("the error says too much: %v", err)
			}
			if requests != 1 {
				t.Errorf("%d requests", requests)
			}
		})
	}
}

func TestAudio(t *testing.T) {
	for _, c := range []struct {
		name  string
		serve http.HandlerFunc
		bytes int
		kind  providers.Kind // "" is a good end
	}{
		{"whole", func(w http.ResponseWriter, _ *http.Request) { w.Write(make([]byte, 1000)) }, 1000, ""},
		{"empty", func(http.ResponseWriter, *http.Request) {}, 0, providers.KindBadAnswer},
		{"half a sample", func(w http.ResponseWriter, _ *http.Request) { w.Write(make([]byte, 7)) }, 7, providers.KindBadAnswer},
		{"too long", func(w http.ResponseWriter, _ *http.Request) { w.Write(make([]byte, maxSeconds*2+100)) }, maxSeconds * 2, providers.KindBadAnswer},
		{"cut off", func(w http.ResponseWriter, _ *http.Request) {
			w.Write(make([]byte, 10))
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}, 10, providers.KindUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			pcm, err := ask(t, t.Context(), 1, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Id", "r1")
				c.serve(w, r)
			})
			if err != nil {
				t.Fatal(err)
			}
			defer pcm.Close()
			data, err := io.ReadAll(iotest.HalfReader(pcm))
			got, _ := errors.AsType[*providers.Error](err)
			switch {
			case len(data) != c.bytes:
				t.Errorf("%d bytes, want %d", len(data), c.bytes)
			case c.kind == "" && err != nil, c.kind != "" && (got == nil || got.Kind != c.kind || got.RequestID != "r1"):
				t.Errorf("got %v, want %q", err, c.kind)
			}
		})
	}
}

// TestContext ends the context before the answer, and in the middle of the audio.
func TestContext(t *testing.T) {
	for _, started := range []bool{false, true} {
		serve := func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body) // or the server doesn't notice that the client left
			if started {
				w.Write(make([]byte, 2))
				w.(http.Flusher).Flush()
			}
			<-r.Context().Done()
		}
		speak := func(ctx context.Context) error {
			pcm, err := ask(t, ctx, 8000, serve)
			if err != nil {
				return err
			}
			defer pcm.Close()
			_, err = io.ReadAll(pcm)
			return err
		}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(50*time.Millisecond, cancel)
		if err := speak(ctx); err != context.Canceled {
			t.Errorf("started %v, canceled: got %v", started, err)
		}
		ctx, cancel = context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if got, ok := errors.AsType[*providers.Error](speak(ctx)); !ok || got.Kind != providers.KindTimeout {
			t.Errorf("started %v, out of time: got %v", started, got)
		}
	}
}

func TestNoServer(t *testing.T) {
	server := httptest.NewServer(nil)
	server.Close()
	p, err := New("voice", server.URL, secret.Value{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Speak(t.Context(), 8000, Request{Path: "say", Body: "hello"})
	if got, ok := errors.AsType[*providers.Error](err); !ok || got.Kind != providers.KindUnavailable || strings.Contains(err.Error(), "/say") {
		t.Errorf("got %v", err)
	}
}

func TestNewRefusesAddresses(t *testing.T) {
	for _, base := range []string{"", "api.example", "ftp://api.example", "https://", "https://hidden@api.example", "https://api.example?key=hidden", "https://hidden:x"} {
		if _, err := New("voice", base, secret.Value{}); err == nil || strings.Contains(err.Error(), "hidden") {
			t.Errorf("%q: got %v", base, err)
		}
	}
}
