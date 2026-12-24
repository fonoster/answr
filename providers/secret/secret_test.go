package secret

import (
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fakeKey = "not-a-real-key"

type exported struct{ Key Value }
type unexported struct{ key Value }

func TestSecret(t *testing.T) {
	t.Setenv("ANSWR_TEST_KEY", fakeKey)
	t.Setenv("ANSWR_TEST_EMPTY", "")
	v, err := Resolve("env://ANSWR_TEST_KEY")
	if err != nil {
		t.Fatal(err)
	}
	if v.Reveal() != fakeKey || (Value{}).Reveal() != "" {
		t.Errorf("got %q and %q", v.Reveal(), Value{}.Reveal())
	}

	t.Run("printing", func(t *testing.T) {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d"} {
			if got := fmt.Sprintf(verb, v); got != "[secret]" {
				t.Errorf("%s gives %q", verb, got)
			}
			if got := fmt.Sprintf(verb, exported{v}); !strings.Contains(got, "[secret]") {
				t.Errorf("%s of a struct gives %q", verb, got)
			}
		}
		var logs bytes.Buffer
		all := []any{v, &v, exported{v}, &exported{v}, unexported{v}, &unexported{v}, []Value{v}, map[string]Value{"a": v}}
		for _, x := range all {
			for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%p", "%T"} {
				fmt.Fprintf(&logs, verb+"\n", x)
			}
			slog.New(slog.NewTextHandler(&logs, nil)).Info("x", "value", x)
			slog.New(slog.NewJSONHandler(&logs, nil)).Info("x", "value", x)
			for _, marshal := range []func(any) ([]byte, error){
				jsonv1.Marshal, func(x any) ([]byte, error) { return json.Marshal(x) },
			} {
				// The second JSON refuses a struct with no exported field, and says why.
				data, err := marshal(x)
				fmt.Fprintln(&logs, string(data), err)
			}
		}
		for _, form := range []string{fakeKey, fmt.Sprintf("%x", fakeKey), fmt.Sprintf("%X", fakeKey), fmt.Sprint([]byte(fakeKey))} {
			if strings.Contains(logs.String(), form) {
				t.Errorf("%q is in\n%s", form, logs.String())
			}
		}
		if data, err := json.Marshal(exported{v}); err != nil || string(data) != `{"Key":"[secret]"}` {
			t.Errorf("got %s (%v)", data, err)
		}
	})

	file := func(name, text string) string {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return "file://" + path
	}
	for text, want := range map[string]string{
		fakeKey: fakeKey, fakeKey + "\n": fakeKey, fakeKey + "\r\n": fakeKey, fakeKey + "\n\n": fakeKey + "\n",
	} {
		if v, err := Resolve(file("key", text)); err != nil || v.Reveal() != want {
			t.Errorf("a file with %q gives %q (%v)", text, v.Reveal(), err)
		}
	}

	names := Names{
		"clinic": "env://ANSWR_TEST_KEY", "unset": "env://ANSWR_TEST_UNSET", "empty": "env://ANSWR_TEST_EMPTY",
		"nofile": "file:///answr/no/such/file", "emptyfile": file("empty", "\n"), "k8s": "k8s://clinic/token", "pasted": fakeKey,
	}
	if v, err := names.Resolve("secret://clinic"); err != nil || v.Reveal() != fakeKey {
		t.Errorf("got %q (%v)", v.Reveal(), err)
	}
	for _, c := range []struct{ ref, want string }{
		{"secret://unset", `secret "unset": env://ANSWR_TEST_UNSET: missing or empty`},
		{"secret://empty", `secret "empty": env://ANSWR_TEST_EMPTY: missing or empty`},
		{"secret://nofile", `secret "nofile": file:///answr/no/such/file: no such file or directory`},
		{"secret://emptyfile", `secret "emptyfile": ` + names["emptyfile"] + `: missing or empty`},
		{"secret://k8s", `secret "k8s": k8s://clinic/token: not supported yet`},
		{"secret://pasted", `secret "pasted": use env://NAME or file:///path`},
		{"secret://other", `secret "other": no secret has this name`},
		{fakeKey, `use secret://name`},
	} {
		if v, err := names.Resolve(c.ref); err == nil || err.Error() != c.want || v.Reveal() != "" {
			t.Errorf("got %q (%v), want %s", v.Reveal(), err, c.want)
		}
	}
}
