package onnx

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func digest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

func TestSetupDownloads(t *testing.T) {
	const lib = "runtime/lib/library"
	content := []byte("the library")

	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	files := tar.NewWriter(gz)
	var zipped bytes.Buffer
	z := zip.NewWriter(&zipped)
	for name, data := range map[string][]byte{"runtime/README": []byte("read me"), lib: content} {
		if err := files.WriteHeader(&tar.Header{Name: name, Size: int64(len(data)), Mode: 0o644}); err != nil {
			t.Fatal(err)
		}
		files.Write(data)
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(data)
	}
	files.Close()
	gz.Close()
	z.Close()

	served := map[string][]byte{"/plain": content, "/a.tgz": tgz.Bytes(), "/a.zip": zipped.Bytes(), "/other": []byte("the libraRy")}
	requests, failures := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if failures > 0 {
			failures--
			w.Header().Set("Content-Length", "1000") // and the connection breaks
			w.Write([]byte("the lib"))
			return
		}
		data, ok := served[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	}))
	defer server.Close()
	from := func(path string, inside *member) download {
		data := served[path]
		return download{what: "the thing", url: server.URL + path, size: int64(len(data)), digest: digest(data),
			path: filepath.Join("lib", "library"), inside: inside}
	}
	wrong := from("/other", nil)
	wrong.digest = digest(content)
	good := &member{lib, digest(content)}

	for _, c := range []struct {
		name     string
		d        download
		before   string // what is there
		failures int
		requests int
		err      string // and then nothing is left
		out      string
	}{
		{name: "a file", d: from("/plain", nil), requests: 1, out: "the thing, 1 MB: 10% 20% 30% 40% 50% 60% 70% 80% 90% 100%\n"},
		{name: "already there", d: from("/plain", nil), before: "the library"},
		{name: "damaged", d: from("/plain", nil), before: "the libr", requests: 1},
		{name: "a broken connection", d: from("/plain", nil), failures: 2, requests: 3, out: "Trying again"},
		{name: "always broken", d: from("/plain", nil), failures: 3, requests: 3, err: "unexpected EOF"},
		{name: "another file", d: wrong, requests: 3, err: "digest"},
		{name: "not found", d: from("/none", nil), requests: 3, err: "404"},
		{name: "a tgz", d: from("/a.tgz", good), requests: 1},
		{name: "a tgz, already there", d: from("/a.tgz", good), before: "the library"},
		{name: "a zip", d: from("/a.zip", good), requests: 1},
		{name: "another file inside", d: from("/a.zip", &member{lib, digest(nil)}), requests: 1, err: "digest"},
		{name: "nothing inside", d: from("/a.tgz", &member{"runtime/none", digest(nil)}), requests: 1, err: "runtime/none"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "lib", "library")
			if c.before != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(c.before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			requests, failures = 0, c.failures
			var out bytes.Buffer
			there, err := c.d.isIn(dir)
			if err == nil && !there {
				err = (&Downloads{Dir: dir, files: []download{c.d}}).Get(t.Context(), &out)
			}
			if requests != c.requests || !strings.Contains(out.String(), c.out) {
				t.Errorf("%d requests: %s", requests, &out)
			}
			left, _ := os.ReadDir(filepath.Dir(path))
			if c.err != "" {
				wantError(t, err, c.err)
				if len(left) != 0 {
					t.Errorf("it left %v", left)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, content) || len(left) != 1 {
				t.Errorf("got %q and %v, in %v", data, err, left)
			}
		})
	}
}
