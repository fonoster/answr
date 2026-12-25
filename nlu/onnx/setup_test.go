package onnx

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fonoster/answr/nlu/internal/modeltest"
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

	served := map[string][]byte{"/plain": content, "/a.tgz": tgz.Bytes(), "/a.zip": zipped.Bytes(), "/other": []byte("the libraRy"),
		"/no-ranges": content}
	requests, failures := 0, 0
	var ranges []string // of the requests that got an answer
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if failures > 0 {
			failures--
			w.Header().Set("Content-Length", "1000") // and the connection breaks
			w.Write([]byte("the lib"))
			return // so that the next request goes on from there
		}
		data, ok := served[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		ranges = append(ranges, r.Header.Get("Range"))
		if r.URL.Path == "/no-ranges" {
			w.Write(data)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}))
	defer server.Close()
	from := func(path string, inside *member) download {
		data := served[path]
		return download{what: "the thing", url: server.URL + path, size: int64(len(data)), digest: digest(data),
			path: filepath.Join("lib", "library"), inside: inside}
	}
	wrong := from("/other", nil)
	wrong.digest = digest(content)
	none := from("/none", nil)
	none.size = 1
	good := &member{lib, digest(content)}

	for _, c := range []struct {
		name     string
		d        download
		before   string // what is there
		part     string // what is there of a download that stopped
		failures int
		requests int
		err      string // and then only left is there, if anything
		left     string // as a part
		ranges   string
		out      string
	}{
		{name: "a file", d: from("/plain", nil), requests: 1, out: "the thing, 1 MB: 10% 20% 30% 40% 50% 60% 70% 80% 90% 100%\n"},
		{name: "already there", d: from("/plain", nil), before: "the library"},
		{name: "damaged", d: from("/plain", nil), before: "the libr", requests: 1},
		{name: "a broken connection", d: from("/plain", nil), failures: 1, requests: 2, out: "Trying again", ranges: "bytes=7-"},
		{name: "always broken", d: from("/plain", nil), failures: 3, requests: 3, err: "unexpected EOF", left: "the lib"},
		{name: "a part", d: from("/plain", nil), part: "the l", requests: 1, ranges: "bytes=5-"},
		{name: "a part, but no ranges", d: from("/no-ranges", nil), part: "the l", requests: 1, ranges: "bytes=5-"},
		{name: "a whole part", d: from("/plain", nil), part: "the library"},
		{name: "a wrong part", d: from("/plain", nil), part: "The l", requests: 2, ranges: "bytes=5-", out: "digest"},
		{name: "a wrong whole part", d: from("/plain", nil), part: "The library", requests: 1, out: "digest"},
		{name: "a part that is too long", d: from("/plain", nil), part: "the library, and more", requests: 1},
		{name: "a part of a tgz", d: from("/a.tgz", good), part: tgz.String()[:50], requests: 1, ranges: "bytes=50-"},
		{name: "another file", d: wrong, requests: 3, err: "digest"},
		{name: "not found", d: none, requests: 3, err: "404"},
		{name: "a tgz", d: from("/a.tgz", good), requests: 1},
		{name: "a tgz, already there", d: from("/a.tgz", good), before: "the library"},
		{name: "a zip", d: from("/a.zip", good), requests: 1},
		{name: "another file inside", d: from("/a.zip", &member{lib, digest(nil)}), requests: 1, err: "digest", left: zipped.String()},
		{name: "nothing inside", d: from("/a.tgz", &member{"runtime/none", digest(nil)}), requests: 1, err: "runtime/none", left: tgz.String()},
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
			if c.part != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path+".part", []byte(c.part), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			requests, failures, ranges = 0, c.failures, nil
			var out bytes.Buffer
			there, err := c.d.isIn(dir)
			if err == nil && !there {
				err = (&Downloads{Dir: dir, files: []download{c.d}}).Get(t.Context(), &out)
			}
			if requests != c.requests || !strings.Contains(out.String(), c.out) {
				t.Errorf("%d requests: %s", requests, &out)
			}
			if got := strings.Join(ranges, ""); got != c.ranges {
				t.Errorf("it asked for %q, want %q", got, c.ranges)
			}
			left, _ := os.ReadDir(filepath.Dir(path))
			if c.err != "" {
				wantError(t, err, c.err)
				part, _ := os.ReadFile(path + ".part")
				if string(part) != c.left || c.left == "" && len(left) != 0 {
					t.Errorf("it left %q in %v", part, left)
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

func TestSetupOfTwo(t *testing.T) {
	content := []byte("the library")
	half, goOn := make(chan struct{}), make(chan struct{})
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.Write(content[:5])
		w.(http.Flusher).Flush()
		close(half)
		<-goOn
		w.Write(content[5:])
	}))
	defer server.Close()
	d := &Downloads{Dir: t.TempDir(), files: []download{
		{what: "the thing", url: server.URL, size: int64(len(content)), digest: digest(content), path: "library"},
	}}
	first := make(chan error)
	go func() { first <- d.Get(t.Context(), io.Discard) }()
	<-half
	wantError(t, d.Get(t.Context(), io.Discard), "another answr setup is downloading it")
	close(goOn)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := d.Get(t.Context(), io.Discard); err != nil || requests != 1 { // it looked before the first one was done
		t.Errorf("got %v after %d requests", err, requests)
	}
	if left, _ := os.ReadDir(d.Dir); len(left) != 1 {
		t.Errorf("it left %v", left)
	}
}

func TestMissing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANSWR_CACHE", dir)
	if m, err := Missing(); err != nil || len(m.files) != 3 {
		t.Fatalf("got %v and %v", m, err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "whisper", "base.en"), 0o755); err != nil { // of the playground
		t.Fatal(err)
	}
	if m, err := Missing(); err != nil || len(m.files) != 3 {
		t.Errorf("got %v and %v", m, err)
	}
}

func TestModelMissingOne(t *testing.T) {
	modeltest.Files(t)
	from, err := cache()
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{modelPath, tokenizerPath, libraryPath} {
		dir := t.TempDir()
		for _, path := range []string{modelPath, tokenizerPath, libraryPath} {
			if path == gone {
				continue
			}
			data, err := os.ReadFile(filepath.Join(from, path))
			if err == nil {
				err = os.MkdirAll(filepath.Dir(filepath.Join(dir, path)), 0o755)
			}
			if err == nil {
				err = os.WriteFile(filepath.Join(dir, path), data, 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("ANSWR_CACHE", dir)
		if m, err := Missing(); err != nil || len(m.files) != 1 || m.files[0].path != gone {
			t.Errorf("without %s: got %v and %v", gone, m, err)
		}
	}
}

func TestSetupNoCache(t *testing.T) {
	content, wrong := []byte("the library"), false
	var ranges []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ranges = append(ranges, r.Header.Get("Range"))
		if wrong {
			w.Write([]byte("the libraRy"))
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
	}))
	defer server.Close()
	for _, c := range []struct {
		name, before, part, after string
		wrong                     bool
		requests                  int
	}{
		{name: "everything there", before: "the library", after: "the library", requests: 1},
		{name: "a part", before: "the library", part: "the l", after: "the library", requests: 1},
		{name: "nothing there", after: "the library", requests: 1},
		{name: "a failed download", before: "an old one", part: "the l", after: "an old one", wrong: true, requests: 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "library")
			whisper := filepath.Join(dir, "whisper.part") // of someone else
			for name, data := range map[string]string{path: c.before, path + ".part": c.part, whisper: "whisper"} {
				if data != "" {
					if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			wrong, ranges = c.wrong, nil
			err := (&Downloads{Dir: dir, again: true, files: []download{
				{what: "the thing", url: server.URL, size: int64(len(content)), digest: digest(content), path: "library"},
			}}).Get(t.Context(), io.Discard)
			if (err != nil) != c.wrong || len(ranges) != c.requests || strings.Join(ranges, "") != "" {
				t.Errorf("got %v after the requests %q", err, ranges)
			}
			left, _ := os.ReadDir(dir)
			if data, err := os.ReadFile(path); err != nil || string(data) != c.after || len(left) != 2 {
				t.Errorf("got %q and %v, in %v", data, err, left)
			}
		})
	}
	t.Setenv("ANSWR_CACHE", t.TempDir())
	if all, err := All(); err != nil || len(all.files) != 3 || !all.again {
		t.Errorf("got %+v and %v", all, err)
	}
}
