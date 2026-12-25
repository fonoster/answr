package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/fonoster/answr/internal/cli"
	"github.com/fonoster/answr/internal/jsonpatch"
	"github.com/fonoster/answr/internal/nlutest"
	"github.com/fonoster/answr/providers/fake"
)

const (
	serverKey  = "not-a-real-key"
	clinicKey  = "Bearer not-a-real-token"
	checkup    = "I want a checkup on Friday at nine"
	tenThirty  = "The closest I have is Friday at ten thirty."
	toolFailed = "Sorry, I can't reach our system right now."
	modeOn     = "llm: { enabled: true }\n"
	anyPort    = "listen: 127.0.0.1:0\n"
)

func TestServe(t *testing.T) {
	open, bundle := dentalBundle(t)
	t.Setenv("ANSWR_TEST_KEY", serverKey)
	t.Setenv("ANSWR_TEST_CLINIC", clinicKey)

	t.Run("with a file", func(t *testing.T) {
		clinic, other := clinicTools(t), clinicTools(t)
		other.Tools.Set(fake.Behavior[fake.Rule]{Script: []fake.Rule{{Tool: "check_availability", Outcome: "full"}}})
		header := map[string]string{"Authorization": "secret://clinic"}
		config := writeConfig(t, anyPort+modeOn+`
apiKey: "${ANSWR_TEST_KEY}"
agents:
  front-desk: `+unpack(t, bundle, on(clinic, header)...)+`
  billing: `+unpack(t, bundle, on(other, nil)...)+`
secrets: { clinic: "${ANSWR_TEST_CLINIC}" }
`)
		s := startServe(t, serveCommand(open), "--config", config)
		if want := []string{
			"Answr is running on " + s.url + ", clients need the key",
			"agents: front-desk, billing",
			"Chat Completions: POST /v1/chat/completions",
			"off the map: backup lines only",
			"speech: text only",
		}; !slices.Equal(s.lines, want) {
			t.Errorf("got %q\nwant %q", s.lines, want)
		}
		if got := s.send(t, request{messages: hello}); got.status != http.StatusUnauthorized {
			t.Errorf("without the key: got %+v", got)
		}

		call := &conversation{server: s, model: "front-desk", key: serverKey}
		call.says(t, checkup, tenThirty)
		call.says(t, "yes please", "What's your first and last name?")
		call.says(t, "Ana Perez", "Shall I book it?")
		call.says(t, "yes", "You're all set for Friday at ten thirty.")
		requests := clinic.Tools.Requests()
		if last := requests[len(requests)-1]; last.Path != "/tools/book_visit" {
			t.Errorf("the last request is to %s", last.Path)
		}
		id := regexp.MustCompile(`^"call-1-[0-9a-f]{8}/c\d+"$`)
		for _, r := range requests {
			if r.Headers.Get("Authorization") != clinicKey || !id.MatchString(r.Headers.Get("Idempotency-Key")) {
				t.Errorf("%s: got the headers %v", r.Path, r.Headers)
			}
		}
		if n := len(other.Tools.Requests()); n != 0 {
			t.Errorf("the tools of the other agent got %d requests", n)
		}
		second := &conversation{server: s, model: "billing", key: serverKey, session: "call-2"}
		second.says(t, checkup, "fully booked")
		if n := len(other.Tools.Requests()); n != 1 {
			t.Errorf("the tools of the other agent got %d requests", n)
		}

		if code := s.stop(); code != 0 || !strings.Contains(s.log.String(), `msg="stopped with 2 open calls"`) {
			t.Errorf("exit code %d: %s", code, s.log)
		}
		for _, hidden := range []string{serverKey, clinicKey, "checkup", "Ana"} {
			if strings.Contains(s.log.String(), hidden) {
				t.Errorf("the log has %q: %s", hidden, s.log)
			}
		}
	})

	t.Run("without a file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "front-desk")
		if err := os.Rename(unpack(t, bundle, on(clinicTools(t), nil)...), path); err != nil {
			t.Fatal(err)
		}
		t.Chdir(filepath.Dir(writeConfig(t, "not: a server"))) // which isn't read
		var asked []string
		c := serveCommand(open)
		c.listen = func(network, address string) (net.Listener, error) {
			asked = append(asked, address)
			return net.Listen(network, "127.0.0.1:0")
		}
		s := startServe(t, c, path)
		if want := []string{
			"Answr is running on " + s.url + ", for this machine only",
			"agents: front-desk",
			"Chat Completions: POST /v1/chat/completions",
			"off the map: backup lines only",
			"speech: text only",
		}; !slices.Equal(s.lines, want) || !slices.Equal(asked, []string{localAddress, localAddress}) {
			t.Errorf("got %q, on %q", s.lines, asked)
		}
		(&conversation{server: s, model: "front-desk"}).says(t, checkup, tenThirty)
	})

	t.Run("with fake tools next to the bundle", func(t *testing.T) {
		dir := t.TempDir()
		path, rules := filepath.Join(dir, "front-desk.answr"), filepath.Join(dir, "front-desk-tools.json")
		if err := os.CopyFS(path, os.DirFS(unpack(t, bundle, offline()...))); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(rules, []byte(`[{"tool": "nope", "outcome": "full"}]`), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := run(t, open, "serve", path); got.code != 1 || !strings.Contains(got.err, `front-desk-tools.json: the agent has no tool "nope"`) {
			t.Errorf("with a wrong rule: got %+v", got)
		}
		data, err := os.ReadFile(filepath.Join(repo, "examples/dental/fake-tools.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(rules, data, 0o644); err != nil {
			t.Fatal(err)
		}
		c := serveCommand(open)
		c.listen = func(network, _ string) (net.Listener, error) { return net.Listen(network, "127.0.0.1:0") }
		s := startServe(t, c, path)
		if want := "tools: fake, they answer from " + rules; s.lines[len(s.lines)-1] != want {
			t.Errorf("got %q, want %q", s.lines, want)
		}
		(&conversation{server: s, model: "front-desk"}).says(t, checkup, tenThirty)

		// One tool with a real service is enough to refuse.
		real := filepath.Join(dir, "real.answr")
		if err := os.CopyFS(real, os.DirFS(unpack(t, bundle, offline()[1:]...))); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "real-tools.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := run(t, unopened, "serve", real); got.code != 1 || !strings.Contains(got.err, `the tool "check_availability" has its own http, and `) {
			t.Errorf("with a real service: got %+v", got)
		}
	})
}

func TestServeMistakes(t *testing.T) {
	_, bundle := dentalBundle(t)
	t.Setenv("ANSWR_TEST_KEY", serverKey)
	t.Setenv("ANSWR_TEST_LINES", serverKey+"\n\n")
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	busy := taken.Addr().String()
	_, busyPort, _ := net.SplitHostPort(busy)
	bank := unpack(t, bundle, patch("add", "/tools/find_visit/http/headers", map[string]string{"Authorization": "secret://bank"}))
	relative := unpack(t, bundle, patch("replace", "/tools/find_visit/http/url", "/find_visit"))
	zone := unpack(t, bundle, patch("replace", "/agent/timezone", "America/Old_York"))
	notBundle := filepath.Join(repo, "examples/dental/fake-tools.json")
	billing := func(path string) string { return modeOn + "agents: { billing: " + path + " }\n" }
	good := billing(bundle)
	unset := func(place string) string {
		return "answr.yaml: " + place + ": the environment variable ANSWR_TEST_UNSET is unset or empty. " +
			"Set it, or write ${ANSWR_TEST_UNSET:-default} (unset_variable)\n"
	}

	for _, c := range []struct{ name, config, want string }{
		{"a mistake", "agent: {}\n", "answr.yaml: document: "},
		{"two mistakes", "listen: \"${ANSWR_TEST_UNSET}\"\nagents: { a: \"${ANSWR_TEST_UNSET}\" }\n", unset("/agents/a") + unset("/listen")},
		{"an empty key", good + "apiKey:\n", "answr.yaml: /apiKey: it's empty: "},
		{"an unset key", good + "apiKey: \"${ANSWR_TEST_UNSET}\"\n", "answr.yaml: /apiKey: ${ANSWR_TEST_UNSET}: unset or empty\n"},
		{"a key that nobody can send", good + "apiKey: \"${ANSWR_TEST_LINES}\"\n", "answr.yaml: /apiKey: the key has a line break inside"},
		{"an unset key for the records", good + "records: { url: \"https://example.com/\", key: \"${ANSWR_TEST_UNSET}\" }\n",
			"answr.yaml: /records/key: ${ANSWR_TEST_UNSET}: unset or empty\n"},
		{"records to another machine without TLS", good + "records: { url: \"http://example.com/?not-a-real-key\" }\n",
			"answr.yaml: /records/url: write an https address"},
		{"an unset secret", good + "secrets: { bank: \"${ANSWR_TEST_UNSET}\" }\n", "answr.yaml: /secrets/bank: ${ANSWR_TEST_UNSET}: unset or empty\n"},
		{"no mode", "agents: { billing: " + bundle + " }\n", "answr.yaml: /llm: no mode is on. Set llm.enabled to true\n"},
		{"no key", good + "listen: 0.0.0.0:8080\n",
			"answr.yaml: /listen: other machines can reach 0.0.0.0:8080, so clients need a key. Add apiKey, or listen on 127.0.0.1:8080\n"},
		{"the key among the secrets", good + "listen: 0.0.0.0:8080\nsecrets: { apiKey: \"${ANSWR_TEST_KEY}\" }\n", "so clients need a key"},
		{"not a bundle", billing(notBundle), `agent "billing": ` + notBundle + ": "},
		{"the time zone of a bundle", billing(zone), `agent "billing": ` + zone + ": the time zone of the agent: "},
		{"a url of a bundle", billing(relative), `agent "billing": ` + relative + `: tool "find_visit": the url must be`},
		{"no bundle", billing("nothing.answr"), `agent "billing": there is no bundle at the path that answr.yaml gives it` + "\n"},
		{"the key among the agents", modeOn + "agents: { billing: " + bundle + ", apiKey: \"${ANSWR_TEST_KEY}\" }\n",
			`agent "apiKey": there is no bundle at the path that answr.yaml gives it` + "\n"},
		{"a secret that isn't there", billing(bank),
			`agent "billing": tool "find_visit": the header Authorization: secret "bank": no secret has this name` + "\n"},
		{"a taken address", good + "listen: " + busy + "\n", "listening on " + busy + ": another program uses port " + busyPort + ". Stop it first\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Chdir(filepath.Dir(writeConfig(t, c.config)))
			got := failServe(t, "serve")
			if got.code != 1 || got.out != "" || !strings.HasPrefix(got.err, "answr: ") || !strings.Contains(got.err, c.want) ||
				strings.Contains(got.err, serverKey) {
				t.Errorf("got %+v\nwant %s", got, c.want)
			}
		})
	}

	t.Run("no file", func(t *testing.T) {
		t.Chdir(t.TempDir())
		wantFailure(t, failServe(t, "serve"),
			"there is no answr.yaml here. Write one, name another with --config, or serve one agent with: answr serve <bundle>\n")
		wantFailure(t, failServe(t, "serve", "--config", "other.yaml"), "other.yaml")
		wantFailure(t, failServe(t, "serve", "nothing.answr"), "nothing.answr")
	})
	t.Run("misuse", func(t *testing.T) {
		for want, args := range map[string][]string{
			"-fast":                {"serve", "-fast"},
			"serve takes one":      {"serve", bundle, bundle},
			"a bundle or --config": {"serve", bundle, "--config", "answr.yaml"},
		} {
			got := failServe(t, args...)
			reason, usage, _ := strings.Cut(got.err, "\n\n")
			if got.code != 2 || got.out != "" || !strings.Contains(reason, want) || usage != serveUsage {
				t.Errorf("%v: got %+v", args, got)
			}
		}
		if got := failServe(t, "serve", "-h"); got != (result{0, serveUsage, ""}) {
			t.Errorf("-h: got %+v", got)
		}
	})
}

func TestServeAddress(t *testing.T) {
	_, bundle := dentalBundle(t)
	t.Setenv("ANSWR_TEST_KEY", serverKey)
	const refused = "so clients need a key"
	for _, c := range []struct{ listen, withoutKey, withKey string }{
		{"127.0.0.1:8080", "tcp4 127.0.0.1:8080", "tcp4 127.0.0.1:8080"},
		{"localhost:8080", "tcp4 127.0.0.1:8080", "tcp4 127.0.0.1:8080"},
		{`"[::1]:8080"`, "tcp [::1]:8080", "tcp [::1]:8080"},
		{`"[::ffff:127.0.0.1]:8080"`, "tcp4 127.0.0.1:8080", "tcp4 127.0.0.1:8080"},
		{"0.0.0.0:8080", refused, "tcp4 0.0.0.0:8080"},
		{`"[::]:8080"`, refused, "tcp [::]:8080"},
		{"192.0.2.1:8080", refused, "tcp4 192.0.2.1:8080"},
		{"nowhere.invalid:8080", "listening on nowhere.invalid:8080: ", "listening on nowhere.invalid:8080: "},
		{`":8080"`, "/listen: write host:port", "/listen: write host:port"},
	} {
		for key, want := range map[string]string{"": c.withoutKey, "apiKey: \"${ANSWR_TEST_KEY}\"\n": c.withKey} {
			cmd := serveCommand(unopened)
			cmd.listen = func(network, address string) (net.Listener, error) {
				return nil, errors.New("asked for " + network + " " + address) // so nothing listens
			}
			var out, errOut bytes.Buffer
			cmd.out, cmd.err = &out, &errOut
			config := writeConfig(t, "listen: "+c.listen+"\n"+key+modeOn+"agents: { a: "+bundle+" }\n")
			if code := cmd.run(t.Context(), []string{"serve", "--config", config}); code != 1 || !strings.Contains(errOut.String(), want) {
				t.Errorf("%s, %q: exit code %d, %s\nwant %s", c.listen, key, code, errOut.String(), want)
			}
		}
	}
}

func TestServeWebPage(t *testing.T) {
	open, bundle := dentalBundle(t)
	t.Setenv("ANSWR_TEST_KEY", serverKey)
	clinic := clinicTools(t)
	agents := "agents: { front-desk: " + unpack(t, bundle, on(clinic, nil)...) + " }\n"
	local := startServe(t, serveCommand(open), "--config", writeConfig(t, anyPort+modeOn+agents))
	keyed := startServe(t, serveCommand(open), "--config", writeConfig(t, anyPort+modeOn+agents+"apiKey: \"${ANSWR_TEST_KEY}\"\n"))
	port := local.url[strings.LastIndex(local.url, ":"):]
	for i, c := range []struct {
		name, host string
		headers    map[string]string
		status     int
	}{
		{"a page of another site", "", map[string]string{"Origin": "https://site.example"}, 403},
		{"a page that hides its site", "", map[string]string{"Origin": "null"}, 403},
		{"a browser that says so", "", map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"a site that points its name here", "site.example" + port,
			map[string]string{"Origin": "http://site.example" + port, "Sec-Fetch-Site": "same-origin"}, 403},
		{"another host", "192.0.2.1", nil, 403},
		{"localhost", "localhost" + port, nil, 200},
		{"IPv6", "[::1]" + port, nil, 200},
		{"no port", "127.0.0.1", nil, 200},
		{"an app", "", nil, 200},
	} {
		before := len(clinic.Tools.Requests())
		r := request{messages: hello, session: fmt.Sprint("call-", i), host: c.host, headers: c.headers}
		got := local.send(t, r)
		if got.status != c.status || c.status == 403 && got.Error.Code != "forbidden_origin" {
			t.Errorf("%s: got %+v", c.name, got)
		}
		if reached := len(clinic.Tools.Requests()) > before; reached != (c.status == 200) {
			t.Errorf("%s: it reached a tool: %v", c.name, reached)
		}
		r.key = serverKey
		if got := keyed.send(t, r); got.status != 200 {
			t.Errorf("%s, with a key: got %+v", c.name, got)
		}
	}
}

func TestServeNoHTTP(t *testing.T) {
	open, bundle := dentalBundle(t)
	clinic := clinicTools(t)
	for _, c := range []struct {
		name   string
		file   bool
		change jsonpatch.Patch
		reason string
	}{
		{"with a file", true, patch("remove", "/tools/check_availability/http", nil), "it has no http"},
		{"without a file", false, patch("add", "/tools/check_availability/http/headers", map[string]string{"Authorization": "secret://clinic"}),
			`the header Authorization: secret "clinic": no secret has this name`},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := unpack(t, bundle, append(on(clinic, nil), c.change)...)
			args, model := []string{path}, filepath.Base(path)
			if c.file {
				args, model = []string{"--config", writeConfig(t, anyPort+modeOn+"agents: { front-desk: "+path+" }\n")}, "front-desk"
			}
			cmd := serveCommand(open)
			cmd.listen = func(network, _ string) (net.Listener, error) { return net.Listen(network, "127.0.0.1:0") }
			before := len(clinic.Tools.Requests())
			s := startServe(t, cmd, args...)
			call := &conversation{server: s, model: model}
			call.says(t, checkup, toolFailed)
			call.says(t, "bye", "Have a great day!")
			if n := len(clinic.Tools.Requests()) - before; n != 0 {
				t.Errorf("the tools got %d requests", n)
			}
			if code := s.stop(); code != 0 {
				t.Errorf("exit code %d", code)
			}
			log := s.log.String()
			reason := fmt.Sprintf("reason=%q\n", `tool "check_availability": `+c.reason)
			if want := fmt.Sprintf(`level=WARN msg="a tool can't be called" agent=%s %s`, model, reason); !strings.Contains(log, want) ||
				strings.Count(log, "can't be called") != 1 {
				t.Errorf("got the log %s\nwant one %s", log, want)
			}
			if failed := regexp.MustCompile(`msg="a tool failed" .*` + regexp.QuoteMeta(reason)); !failed.MatchString(log) {
				t.Errorf("got the log %s", log)
			}
		})
	}
}

func TestServeStop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a process can't send itself a signal")
	}
	open, bundle := dentalBundle(t)
	for _, c := range []struct {
		name     string
		delayMs  int
		patience time.Duration
		code     int
		end      string // of what goes to stderr
	}{
		{"it waits", 500, 20 * time.Second, 0, "\"stopped with 1 open call\"\n"},
		{"it stops waiting", 4000, 50 * time.Millisecond, 1, "\"stopped with 1 open call\"\nanswr: cut 1 turn that didn't end in 50ms\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			clinic := clinicTools(t)
			cmd := serveCommand(open)
			cmd.patience = c.patience
			s := startServe(t, cmd, "--config",
				writeConfig(t, anyPort+modeOn+"agents: { front-desk: "+unpack(t, bundle, on(clinic, nil)...)+" }\n"))
			call := &conversation{server: s, model: "front-desk"}
			call.says(t, checkup, tenThirty)
			call.says(t, "yes please", "What's your first and last name?")
			call.says(t, "Ana Perez", "Shall I book it?")

			clinic.Tools.Set(fake.Behavior[fake.Rule]{DelayMs: c.delayMs, Script: clinicRules(t)})
			before := len(clinic.Tools.Requests())
			ctx, leave := context.WithCancel(t.Context())
			left := make(chan struct{})
			go func() {
				defer close(left)
				if resp, err := http.DefaultClient.Do(call.next("yes").http(ctx, s.url)); err == nil {
					resp.Body.Close()
				}
			}()
			for len(clinic.Tools.Requests()) == before {
				time.Sleep(time.Millisecond)
			}
			leave()
			<-left
			if self, err := os.FindProcess(os.Getpid()); err != nil || self.Signal(syscall.SIGTERM) != nil {
				t.Fatal("no signal")
			}
			code := <-s.done
			s.done <- code // for stop, in the cleanup
			if log := s.log.String(); code != c.code || !strings.HasSuffix(log, c.end) || strings.Contains(log, "a tool failed") {
				t.Errorf("exit code %d: %s", code, log)
			}
			if resp, err := http.Get(s.url + "/v1/models"); err == nil {
				resp.Body.Close()
				t.Error("it still answers")
			}
		})
	}
}

func TestModelServe(t *testing.T) {
	if os.Getenv("ANSWR_MODEL_TESTS") != "1" {
		t.Skip("set ANSWR_MODEL_TESTS=1 to run it with the real model")
	}
	bundle := filepath.Join(t.TempDir(), "dental.answr")
	if got := run(t, cli.OpenModel, "retrain", "../../examples/dental", "-o", bundle); got.code != 0 {
		t.Fatalf("got %+v", got)
	}
	clinic := clinicTools(t)
	s := startServe(t, serveCommand(cli.OpenModel), "--config",
		writeConfig(t, anyPort+modeOn+"agents: { front-desk: "+unpack(t, bundle, on(clinic, nil)...)+" }\n"))
	call := &conversation{server: s, model: "front-desk"}
	call.says(t, "Hi, I'd like to book a cleaning", "What day works for you?")
	call.says(t, "Tuesday at ten", "first and last name?")
	call.says(t, "Ana Perez", "Shall I book it?")
	call.says(t, "yes please", "You're all set for Tuesday at ten.")
	booked := 0
	for _, r := range clinic.Tools.Requests() {
		if r.Path == "/tools/book_visit" {
			booked++
		}
	}
	if code := s.stop(); code != 0 || booked != 1 {
		t.Errorf("exit code %d, and %d bookings", code, booked)
	}
}

// repo is absolute, since some tests change the directory.
var repo, _ = filepath.Abs("../..")

// dentalBundle is the bundle of the dental agent, and the model that reads it.
func dentalBundle(t *testing.T) (func() (cli.Model, error), string) {
	t.Helper()
	embedder := nlutest.Embedder(t)
	open := func() (cli.Model, error) { return testModel{embedder}, nil }
	return open, pack(t, open)
}

func clinicRules(t *testing.T) []fake.Rule {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repo, "examples/dental/fake-tools.json"))
	if err != nil {
		t.Fatal(err)
	}
	rules, err := fake.LoadRules(data)
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func clinicTools(t *testing.T) *fake.Providers {
	t.Helper()
	p, err := fake.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	p.Tools.Set(fake.Behavior[fake.Rule]{Script: clinicRules(t)})
	return p
}

func patch(op string, path jsontext.Pointer, value any) jsonpatch.Patch {
	return jsonpatch.Patch{Op: op, Path: path, Value: value}
}

var dentalTools = []string{"check_availability", "first_opening", "book_visit", "find_visit", "move_visit", "cancel_visit"}

// offline takes the service of every tool of the dental agent away.
func offline() []jsonpatch.Patch {
	var out []jsonpatch.Patch
	for _, tool := range dentalTools {
		out = append(out, jsonpatch.Patch{Op: "remove", Path: jsontext.Pointer("/tools/" + tool + "/http")})
	}
	return out
}

// on points every tool of the dental agent to a service.
func on(p *fake.Providers, headers map[string]string) []jsonpatch.Patch {
	var out []jsonpatch.Patch
	for _, tool := range dentalTools {
		h := map[string]any{"method": "POST", "url": p.Tools.HTTP(tool).URL}
		if headers != nil {
			h["headers"] = headers
		}
		out = append(out, patch("replace", jsontext.Pointer("/tools/"+tool+"/http"), h))
	}
	return out
}

func writeConfig(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), serverFile)
	write(t, path, []byte(text))
	return path
}

func unopened() (cli.Model, error) { return nil, errors.New("the model was opened") }

func serveCommand(open func() (cli.Model, error)) command {
	return command{open: open, listen: net.Listen, patience: 20 * time.Second}
}

// failServe is for what must fail before the model loads.
func failServe(t *testing.T, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	c := serveCommand(unopened)
	c.out, c.err = &out, &errOut
	return result{c.run(t.Context(), args), out.String(), errOut.String()}
}

// syncBuffer is a log that a turn can write while a test reads it.
type syncBuffer struct {
	mu   sync.Mutex
	text strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

// server is a command that serves.
type server struct {
	url   string
	lines []string // of stdout
	log   *syncBuffer
	done  chan int // the exit code
	stop  func() int
}

func startServe(t *testing.T, c command, args ...string) *server {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	out, writer := io.Pipe()
	s := &server{log: &syncBuffer{}, done: make(chan int, 1)}
	c.out, c.err = writer, s.log
	go func() {
		code := c.run(ctx, append([]string{"serve"}, args...))
		writer.Close()
		s.done <- code
	}()
	s.stop = func() int {
		cancel()
		code := <-s.done
		s.done <- code
		return code
	}
	t.Cleanup(func() { s.stop() })
	start := make([]byte, 10_000)
	n, _ := out.Read(start) // it is written at once
	if n == 0 {
		t.Fatalf("it didn't start: %s", s.log)
	}
	s.lines = strings.Split(strings.TrimSuffix(string(start[:n]), "\n"), "\n")
	s.url, _, _ = strings.Cut(strings.TrimPrefix(s.lines[0], "Answr is running on "), ",")
	return s
}

type said struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

var hello = []said{{"user", checkup}}

type request struct {
	messages                  []said
	model, session, key, host string // each has a default
	headers                   map[string]string
}

func (r request) http(ctx context.Context, url string) *http.Request {
	body, err := json.Marshal(map[string]any{"model": cmp.Or(r.model, "front-desk"), "messages": r.messages})
	if err != nil {
		panic(err)
	}
	out, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		panic(err)
	}
	out.Host = r.host // "" is the one of the url
	out.Header.Set("Answr-Session", cmp.Or(r.session, "call-1"))
	if r.key != "" {
		out.Header.Set("Authorization", "Bearer "+r.key)
	}
	for name, value := range r.headers {
		out.Header.Set(name, value)
	}
	return out
}

type answer struct {
	status  int
	Choices []struct {
		Message said `json:"message"`
	} `json:"choices"`
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

func (s *server) send(t *testing.T, r request) answer {
	t.Helper()
	resp, err := http.DefaultClient.Do(r.http(t.Context(), s.url))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	a := answer{status: resp.StatusCode}
	if err := json.UnmarshalRead(resp.Body, &a); err != nil {
		t.Fatal(err)
	}
	return a
}

// conversation is a call, which an app sends whole each time.
type conversation struct {
	*server
	model, session, key string
	messages            []said
}

func (c *conversation) next(text string) request {
	return request{messages: append(slices.Clone(c.messages), said{"user", text}), model: c.model, session: c.session, key: c.key}
}

// says sends what the caller says next, and checks a part of the answer.
func (c *conversation) says(t *testing.T, text, want string) {
	t.Helper()
	r := c.next(text)
	got := c.send(t, r)
	if got.status != 200 || len(got.Choices) != 1 || !strings.Contains(got.Choices[0].Message.Content, want) {
		t.Fatalf("%q: got %+v, want %s\n%s", text, got, want, c.log)
	}
	c.messages = append(r.messages, got.Choices[0].Message)
}
