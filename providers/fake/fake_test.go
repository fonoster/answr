package fake

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fonoster/answr/providers"
)

const fakeKey = "not-a-real-key"

func start(t *testing.T) *Providers {
	t.Helper()
	p, err := Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

type answer struct {
	status  int
	headers http.Header
	body    string
}

func send(ctx context.Context, method, url, body string, headers ...string) (answer, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, strings.NewReader(body))
	if err != nil {
		return answer{}, err
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return answer{resp.StatusCode, resp.Header, string(data)}, err
}

func do(t *testing.T, method, url, body string, headers ...string) answer {
	t.Helper()
	a, err := send(t.Context(), method, url, body, headers...)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func parsed(t *testing.T, text string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("%v in %q", err, text)
	}
	return v
}

// wantJSON compares JSON. Keys named in ignore are left out of what was got, at the top level.
func wantJSON(t *testing.T, got, want string, ignore ...string) {
	t.Helper()
	g := parsed(t, got)
	for _, key := range ignore {
		if _, ok := g.(object)[key]; !ok {
			t.Errorf("no %q in %s", key, got)
		}
		delete(g.(object), key)
	}
	if !reflect.DeepEqual(g, parsed(t, want)) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func wantStatus(t *testing.T, a answer, status int) {
	t.Helper()
	if a.status != status {
		t.Errorf("got %d, want %d: %s", a.status, status, a.body)
	}
}

func wantKind(t *testing.T, err error, kind providers.Kind) {
	t.Helper()
	if e, ok := errors.AsType[*providers.Error](err); !ok || e.Kind != kind {
		t.Errorf("got error %v, want kind %s", err, kind)
	} else if kind == providers.KindAuth && e.Message != "" {
		t.Errorf("a KindAuth error has the message %q", e.Message)
	}
}

// caller is one way to ask each fake for something, and to see whether it answered from its script.
type caller struct {
	name string
	set  func(delayMs int, failNext providers.Kind, rejectKey bool)
	ask  func(ctx context.Context) error // nil when it answered from the script
	seen func() int
	put  func(data []byte) error
}

var errNotScripted = errors.New("the answer isn't the scripted one")

func callers(p *Providers) []caller {
	overHTTP := func(url, body, want string) func(context.Context) error {
		return func(ctx context.Context) error {
			a, err := send(ctx, http.MethodPost, url, body, "Authorization", "Bearer "+fakeKey)
			switch {
			case err != nil:
				return err
			case a.status == http.StatusUnauthorized && strings.Contains(a.body, fakeKey):
				return &providers.Error{Kind: providers.KindAuth}
			case a.status == http.StatusServiceUnavailable && strings.Contains(a.body, `"provider_unavailable"`):
				return &providers.Error{Kind: providers.KindUnavailable}
			case a.status == http.StatusBadRequest && strings.Contains(a.body, `"bad_request"`):
				return &providers.Error{Kind: providers.KindBadRequest}
			case a.status != http.StatusOK || !strings.Contains(a.body, want):
				return errNotScripted
			}
			return nil
		}
	}
	return []caller{
		{"llm", func(d int, f providers.Kind, r bool) {
			p.LLM.Set(Behavior[Reply]{d, f, r, []Reply{{Content: "scripted"}}})
		}, overHTTP(p.LLM.URL()+"/v1/chat/completions", chatRequest, "scripted"),
			func() int { return len(p.LLM.Requests()) }, p.LLM.put},
		{"tools", func(d int, f providers.Kind, r bool) {
			p.Tools.Set(Behavior[Rule]{d, f, r, []Rule{{Tool: "a", Outcome: "scripted"}}})
		}, overHTTP(p.Tools.URL()+"/tools/a", "", "scripted"),
			func() int { return len(p.Tools.Requests()) }, p.Tools.put},
		{"tts", func(d int, f providers.Kind, r bool) {
			p.TTS.Set(Behavior[struct{}]{DelayMs: d, FailNext: f, RejectKey: r})
		}, func(ctx context.Context) error {
			pcm, err := p.TTS.Speak(ctx, providers.Speech{Text: "Friday", Rate: 16000})
			if err != nil {
				return err
			}
			return pcm.Close()
		}, func() int { return len(p.TTS.Requests()) }, p.TTS.put},
		{"stt", func(d int, f providers.Kind, r bool) {
			p.STT.Set(Behavior[Heard]{d, f, r, []Heard{{Text: "scripted"}}})
		}, func(ctx context.Context) error {
			s, err := p.STT.Listen(ctx, providers.Listen{Rate: 16000})
			if err != nil {
				return err
			}
			defer s.Close()
			if err := s.Write(make([]byte, 320)); err != nil {
				return err
			}
			if got, ok := <-s.Transcripts(); !ok {
				return s.Err()
			} else if got.Text != "scripted" {
				return errNotScripted
			}
			return nil
		}, func() int { return len(p.STT.Requests()) }, p.STT.put},
	}
}

func TestFailures(t *testing.T) {
	p := start(t)
	for _, c := range callers(p) {
		t.Run(c.name, func(t *testing.T) {
			for _, kind := range []providers.Kind{providers.KindUnavailable, providers.KindBadRequest} {
				c.set(0, kind, false)
				wantKind(t, c.ask(t.Context()), kind)
				if err := c.ask(t.Context()); err != nil {
					t.Errorf("after %s: %v", kind, err)
				}
			}

			c.set(0, providers.KindTimeout, false)
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			if err := c.ask(ctx); err == nil || ctx.Err() == nil {
				t.Errorf("a request that times out ended with %v", err)
			}
			if err := c.ask(t.Context()); err != nil {
				t.Errorf("after a timeout: %v", err)
			}

			c.set(0, providers.KindUnavailable, true)
			for range 3 {
				wantKind(t, c.ask(t.Context()), providers.KindAuth)
			}

			c.set(30, "", false)
			began := time.Now()
			if err := c.ask(t.Context()); err != nil {
				t.Error(err)
			}
			if took := time.Since(began); took < 30*time.Millisecond {
				t.Errorf("answered in %v, before its delay", took)
			}
			if got := c.seen(); got != 10 {
				t.Errorf("%d requests recorded, want 10", got)
			}
			if err := c.put([]byte(`{"failNext": "auth"}`)); err == nil {
				t.Error("failNext took auth")
			}
		})
	}

	t.Run("a wrong key wins over failNext and doesn't use it up", func(t *testing.T) {
		p := start(t)
		p.TTS.Set(Behavior[struct{}]{FailNext: providers.KindUnavailable, RejectKey: true})
		say := providers.Speech{Text: "Friday", Rate: 16000}
		_, err := p.TTS.Speak(t.Context(), say)
		wantKind(t, err, providers.KindAuth)
		if got := p.TTS.behavior.FailNext; got != providers.KindUnavailable {
			t.Errorf("failNext is now %q", got)
		}
	})

	t.Run("a deadline that passes is a timeout", func(t *testing.T) {
		p := start(t)
		say := providers.Speech{Text: "Friday", Rate: 16000}
		p.TTS.Set(Behavior[struct{}]{FailNext: providers.KindTimeout})
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		_, err := p.TTS.Speak(ctx, say)
		wantKind(t, err, providers.KindTimeout)
	})

	t.Run("close ends what is held open", func(t *testing.T) {
		for i, name := range []string{"llm", "tools", "tts", "stt"} {
			p := start(t)
			c := callers(p)[i]
			c.set(0, providers.KindTimeout, false)
			ended := make(chan error, 1)
			go func() { ended <- c.ask(context.Background()) }()
			for c.seen() == 0 {
				runtime.Gosched()
			}
			if err := p.Close(); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			if err := <-ended; err == nil {
				t.Errorf("%s: a request held open got an answer", name)
			}
		}
	})
}

func TestVoice(t *testing.T) {
	p := start(t)
	speak := func(ctx context.Context, text string, rate int) ([]byte, error) {
		pcm, err := p.TTS.Speak(ctx, providers.Speech{Text: text, Voice: "anna", Language: "en-US", Rate: rate})
		if err != nil {
			return nil, err
		}
		defer pcm.Close()
		return io.ReadAll(pcm)
	}
	for _, c := range []struct {
		text  string
		rate  int
		bytes int
	}{{"Friday", 16000, 11520}, {"Friday", 8000, 5760}, {"mañana", 16000, 11520}} {
		pcm, err := speak(t.Context(), c.text, c.rate)
		if err != nil {
			t.Fatal(err)
		}
		if len(pcm) != c.bytes {
			t.Errorf("%q at %d is %d bytes, want %d", c.text, c.rate, len(pcm), c.bytes)
		}
		if bytes.Count(pcm, []byte{0}) == len(pcm) {
			t.Errorf("%q is silent", c.text)
		}
	}
	wantJSON(t, string(p.TTS.Requests()[0].Body), `{"text": "Friday", "voice": "anna", "language": "en-US", "rate": 16000}`)

	_, err := speak(t.Context(), "", 16000)
	wantKind(t, err, providers.KindBadRequest)

	p.TTS.Set(Behavior[struct{}]{FailNext: providers.KindTimeout})
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error)
	go func() {
		_, err := speak(ctx, "Friday", 16000)
		ended <- err
	}()
	cancel()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled Speak ended with %v", err)
	}
}
