package secret

import (
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const fakeKey = "not-a-real-key"

type exported struct{ Key Value }
type unexported struct{ key Value }

func TestSecret(t *testing.T) {
	t.Setenv("ANSWR_TEST_KEY", fakeKey)
	v, err := Resolve("${ANSWR_TEST_KEY}")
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

	names := Names{
		"clinic": "Bearer ${ANSWR_TEST_KEY}", "unset": "${ANSWR_TEST_UNSET}", "pasted": fakeKey,
	}
	if v, err := names.Resolve("secret://clinic"); err != nil || v.Reveal() != "Bearer "+fakeKey {
		t.Errorf("got %q (%v)", v.Reveal(), err)
	}
	for _, c := range []struct{ ref, want string }{
		{"secret://unset", `secret "unset": ${ANSWR_TEST_UNSET}: unset or empty`},
		{"secret://pasted", `secret "pasted": use ${NAME}, secret://env/NAME or secret://file/<path>`},
		{"secret://other", `secret "other": no secret has this name`},
		{"secret://env/ANSWR_TEST_KEY", `secret "env/ANSWR_TEST_KEY": no secret has this name`},
		{fakeKey, `use secret://name`},
	} {
		if v, err := names.Resolve(c.ref); err == nil || err.Error() != c.want || v.Reveal() != "" {
			t.Errorf("got %q (%v), want %s", v.Reveal(), err, c.want)
		}
	}
}

func TestResolve(t *testing.T) {
	t.Setenv("ANSWR_TEST_KEY", fakeKey)
	t.Setenv("ANSWR_TEST_EMPTY", "")
	t.Setenv("ANSWR_TEST_TWICE", "${ANSWR_TEST_KEY}")
	dir := t.TempDir()
	t.Setenv("ANSWR_TEST_DIR", dir)
	t.Setenv("ANSWR_TEST_TO_ENV", "secret://env/ANSWR_TEST_KEY")
	inDir := "secret://file/" + strings.TrimPrefix(filepath.ToSlash(dir), "/") + "/" // on Windows it starts with C:
	_, err := os.Stat("/answr/no/such/file")
	noFile := errors.Unwrap(err).Error() // each system has its words
	t.Setenv("ANSWR_TEST_TO_FILE", inDir+"none")
	t.Setenv("ANSWR_TEST_TO_NOWHERE", "secret://file/answr/no/such/file")
	t.Setenv("ANSWR_TEST_TO_EMPTY", "secret://env/ANSWR_TEST_EMPTY")
	t.Setenv("ANSWR_TEST_TO_K8S", "secret://k8s/clinic#token")
	t.Setenv("ANSWR_TEST_TO_BAD", "secret://"+fakeKey)
	t.Setenv("ANSWR_TEST_LOOP", "secret://env/ANSWR_TEST_LOOP")
	file := func(name, text string) string {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return inDir + name
	}
	for text, want := range map[string]string{
		"${ANSWR_TEST_KEY}":                      fakeKey,
		"Bearer ${ANSWR_TEST_KEY}":               "Bearer " + fakeKey,
		"${ANSWR_TEST_KEY}:${ANSWR_TEST_KEY} $x": fakeKey + ":" + fakeKey + " $x",
		"${ANSWR_TEST_TWICE}":                    "${ANSWR_TEST_KEY}",
		"secret://env/ANSWR_TEST_KEY":            fakeKey,
		file("none", fakeKey):                    fakeKey,
		file("one", fakeKey+"\n"):                fakeKey,
		file("windows", fakeKey+"\r\n"):          fakeKey,
		file("two", fakeKey+"\n\n"):              fakeKey + "\n",
		"${ANSWR_TEST_TO_ENV}":                   fakeKey,
		"${ANSWR_TEST_TO_FILE}":                  fakeKey,
		"Bearer ${ANSWR_TEST_TO_ENV}":            "Bearer secret://env/ANSWR_TEST_KEY", // not the whole value
		"${ANSWR_TEST_LOOP}":                     "secret://env/ANSWR_TEST_LOOP",       // one step
		"secret://env/ANSWR_TEST_TO_ENV":         "secret://env/ANSWR_TEST_KEY",
		"secret://file${ANSWR_TEST_DIR}/none":    "", // the part after secret:// must say file/
		"secret://file/${ANSWR_TEST_DIR}/none":   fakeKey,
	} {
		v, err := Resolve(text)
		if v.Reveal() != want || (err == nil) != (want != "") {
			t.Errorf("%s gives %q (%v)", text, v.Reveal(), err)
		}
	}

	const use = "use ${NAME}, secret://env/NAME or secret://file/<path>"
	empty, large := file("empty", "\n"), file("large", strings.Repeat("x", 1<<20+1))
	for text, want := range map[string]string{
		"Bearer ${ANSWR_TEST_UNSET}":         "${ANSWR_TEST_UNSET}: unset or empty",
		"${ANSWR_TEST_EMPTY}":                "${ANSWR_TEST_EMPTY}: unset or empty",
		"secret://env/ANSWR_TEST_UNSET":      "secret://env/ANSWR_TEST_UNSET: unset or empty",
		"secret://env/ANSWR_TEST_EMPTY":      "secret://env/ANSWR_TEST_EMPTY: unset or empty",
		"secret://file/answr/no/such/file":   "secret://file/answr/no/such/file: " + noFile,
		empty:                                empty + ": unset or empty",
		inDir:                                inDir + ": it isn't a regular file",
		large:                                large + ": the file is over the limit of 1 MiB",
		"secret://k8s/clinic#token":          "secret://k8s/clinic#token: not supported yet",
		"${ANSWR_TEST_KEY:-" + fakeKey + "}": "a secret can't have a default",
		"${ANSWR_TEST_TO_NOWHERE}":           "${ANSWR_TEST_TO_NOWHERE}: " + noFile,
		"${ANSWR_TEST_TO_EMPTY}":             "${ANSWR_TEST_TO_EMPTY}: unset or empty",
		"${ANSWR_TEST_TO_K8S}":               "${ANSWR_TEST_TO_K8S}: not supported yet",
		"${ANSWR_TEST_TO_BAD}":               "${ANSWR_TEST_TO_BAD}: " + use,
		"env://ANSWR_TEST_KEY":               use,
		"file:///x":                          use,
		"k8s://x":                            use,
		"secret://" + fakeKey:                use,
		"secret://env/" + fakeKey:            use,
		"Bearer secret://env/ANSWR_TEST_KEY": use,
		fakeKey:                              use,
		"":                                   use,
	} {
		if v, err := Resolve(text); err == nil || err.Error() != want || v.Reveal() != "" {
			t.Errorf("%s gives %q (%v), want %s", text, v.Reveal(), err, want)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	if _, err := Resolve("secret://file/dev/zero"); err == nil || !strings.HasSuffix(err.Error(), "it isn't a regular file") {
		t.Errorf("/dev/zero gives %v", err)
	}
}
