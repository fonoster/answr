package spec

import (
	"archive/zip"
	"bytes"
	"encoding/json/v2"
	"io/fs"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

var testModel = MatchModel{
	ID: "test/model@1", Digest: "sha256:" + strings.Repeat("01", 32), Tokenizer: "sha256:" + strings.Repeat("02", 32),
	Dimensions: 8, MaxTokens: 128, Pooling: "mean", Cleaning: "words-1",
}

func dentalFiles(t *testing.T) map[string][]byte {
	t.Helper()
	examples, err := os.ReadFile("../examples/dental/nlu/examples.json")
	if err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{
		"graph.json": dental(t), "nlu/examples.json": examples, "nlu/head.safetensors": []byte("a head"),
	}
}

// entry is a file of a ZIP. In a slice of them, a name can be there twice.
type entry struct {
	name string
	data []byte
}

func unpack(t *testing.T, bundle []byte) []entry {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		t.Fatal(err)
	}
	var entries []entry
	for _, f := range archive.File {
		data, err := fs.ReadFile(archive, f.Name)
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, entry{f.Name, data})
	}
	return entries
}

// pack makes a ZIP as other tools do: compressed, and with dates.
func pack(t *testing.T, entries []entry) []byte {
	t.Helper()
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for _, e := range entries {
		w, err := archive.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func directory(entries []entry) fs.FS {
	dir := fstest.MapFS{}
	for _, e := range entries {
		dir[e.name] = &fstest.MapFile{Data: e.data}
	}
	return dir
}

func TestBundle(t *testing.T) {
	files := dentalFiles(t)
	bundle, err := WriteBundle(files, testModel)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ReadBundle(bundle)
	if err != nil {
		t.Fatal(err)
	}
	entries := unpack(t, bundle)

	t.Run("it has what was written", func(t *testing.T) {
		g, err := ParseGraph(files["graph.json"])
		if err != nil {
			t.Fatal(err)
		}
		want := &Bundle{
			Manifest: Manifest{Answr: "0.1", Files: map[string]string{}, NLU: ManifestNLU{testModel}},
			Digest:   digest(entries[0].data), Graph: g,
			Examples: files["nlu/examples.json"], Head: files["nlu/head.safetensors"],
		}
		for path, data := range files {
			want.Manifest.Files[path] = digest(data)
		}
		if !reflect.DeepEqual(b, want) {
			t.Error("the bundle isn't what was written")
		}
	})
	t.Run("the same files give the same bytes", func(t *testing.T) {
		again, err := WriteBundle(maps.Clone(files), testModel)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(again, bundle) {
			t.Error("the bytes differ")
		}
	})
	t.Run("the manifest", func(t *testing.T) {
		want := `{
  "answr": "0.1",
  "files": {
    "graph.json": "` + digest(files["graph.json"]) + `",
    "nlu/examples.json": "` + digest(files["nlu/examples.json"]) + `",
    "nlu/head.safetensors": "` + digest(files["nlu/head.safetensors"]) + `"
  },
  "nlu": {
    "model": {
      "id": "test/model@1",
      "digest": "` + testModel.Digest + `",
      "tokenizer": "` + testModel.Tokenizer + `",
      "dimensions": 8,
      "maxTokens": 128,
      "pooling": "mean",
      "cleaning": "words-1"
    }
  }
}
`
		if got := string(entries[0].data); got != want {
			t.Errorf("got %s\nwant %s", got, want)
		}
	})
	t.Run("the layout of the ZIP", func(t *testing.T) {
		archive, err := zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		size := 22 // the end of the ZIP, with no comment
		for _, f := range archive.File {
			names = append(names, f.Name)
			size += 30 + 46 + 2*len(f.Name) + int(f.UncompressedSize64) // both headers, with nothing extra
			if f.Method != zip.Store || f.Flags != 0 || !f.Modified.Equal(time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)) {
				t.Errorf("%s has method %d, flags %d and date %v", f.Name, f.Method, f.Flags, f.Modified)
			}
		}
		want := []string{"manifest.json", "graph.json", "nlu/examples.json", "nlu/head.safetensors"}
		if !slices.Equal(names, want) || size != len(bundle) {
			t.Errorf("got %v in %d bytes, want %d", names, len(bundle), size)
		}
	})
	t.Run("a ZIP of another tool", func(t *testing.T) {
		other := append([]entry{{"nlu/", nil}, {".DS_Store", []byte("x")}, {"__MACOSX/._graph.json", []byte("x")}}, entries...)
		slices.Reverse(other)
		got, err := ReadBundle(pack(t, other))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, b) {
			t.Error("the bundle differs")
		}
	})
	t.Run("a directory", func(t *testing.T) {
		got, err := ReadBundleDir(directory(append([]entry{{".DS_Store", nil}, {"nlu/.cache/x", nil}}, entries...)))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, b) {
			t.Error("the bundle differs")
		}
	})
}

func TestBundleRefuses(t *testing.T) {
	files := dentalFiles(t)
	bundle, err := WriteBundle(files, testModel)
	if err != nil {
		t.Fatal(err)
	}
	entries := unpack(t, bundle)

	without := func(name string) []entry {
		return slices.DeleteFunc(slices.Clone(entries), func(e entry) bool { return e.name == name })
	}
	with := func(name string, data []byte) []entry { return append(without(name), entry{name, data}) }
	// signed is with, and the manifest has the right digest.
	signed := func(name string, data []byte) []entry {
		m, err := ParseManifest(entries[0].data)
		if err != nil {
			t.Fatal(err)
		}
		m.Files[name] = digest(data)
		manifest, err := m.marshal()
		if err != nil {
			t.Fatal(err)
		}
		out := with(name, data)
		out[0].data = manifest
		return out
	}
	examples := func(change func(map[string]any)) []byte {
		var x map[string]any
		if err := json.Unmarshal(files["nlu/examples.json"], &x); err != nil {
			t.Fatal(err)
		}
		change(x)
		data, err := json.Marshal(x)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	broken := change(t, files["graph.json"], patch{"remove", "/lines/goodbye", nil})
	tooBig := make([]byte, maxFileSize+1)

	for _, c := range []struct {
		name    string
		entries []entry
		want    []string
	}{
		{"no manifest", without("manifest.json"), []string{"manifest.json is missing"}},
		{"a newer format", with("manifest.json", []byte(`{"answr": "0.10"}`)),
			[]string{"manifest.json", "this bundle is format 0.10, and this runtime reads up to 0.1", CodeNewerFormat}},
		{"a missing file", without("nlu/head.safetensors"), []string{"nlu/head.safetensors is missing"}},
		{"an extra file", with("notes.txt", nil), []string{"notes.txt is in the bundle and not in its manifest"}},
		{"a wrong digest", with("graph.json", []byte("{}")),
			[]string{"graph.json isn't the file the manifest names. If you edited it, run answr retrain"}},
		{"a graph with a problem", signed("graph.json", broken), []string{"graph.json: /completed", CodeMissingLine}},
		{"an intent with no phrasings", signed("nlu/examples.json", examples(func(x map[string]any) { delete(x, "hours") })),
			[]string{"nlu/examples.json", `no phrasings for the intent "hours"`}},
		{"no phrasings for off_map", signed("nlu/examples.json", examples(func(x map[string]any) { delete(x, OffMap) })),
			[]string{"nlu/examples.json", `no phrasings for the intent "off_map"`}},
		{"phrasings of an intent the graph lacks",
			signed("nlu/examples.json", examples(func(x map[string]any) { x["jokes"] = x["hours"] })),
			[]string{"nlu/examples.json", `the intent "jokes" isn't in graph.json`}},
		{"a file over the limit", with("nlu/head.safetensors", tooBig), []string{"nlu/head.safetensors is over the limit of 64 MiB"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := ReadBundle(pack(t, c.entries))
			wantError(t, err, c.want...)
			_, err = ReadBundleDir(directory(c.entries))
			wantError(t, err, c.want...)
		})
	}
	for _, name := range []string{"manifest.json", "graph.json"} {
		t.Run(name+" twice", func(t *testing.T) {
			_, err := ReadBundle(pack(t, append(slices.Clone(entries), entry{name, []byte("{}")})))
			wantError(t, err, name+" is in the bundle more than once")
		})
	}
	t.Run("not a ZIP", func(t *testing.T) {
		_, err := ReadBundle([]byte("{}"))
		wantError(t, err, "not a valid zip file")
	})
	t.Run("writing what can't be read", func(t *testing.T) {
		bad := maps.Clone(files)
		bad["graph.json"] = broken
		_, err := WriteBundle(bad, testModel)
		wantError(t, err, "graph.json: /completed", CodeMissingLine)

		_, err = WriteBundle(files, MatchModel{})
		wantError(t, err, "manifest.json: /nlu/model")
	})
}

func wantError(t *testing.T, err error, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Errorf("got the error %v, want one with %q", err, part)
		}
	}
}
