package spec

import (
	"archive/zip"
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"reflect"
	"runtime"
	"runtime/debug"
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
	t.Run("with a live.json", func(t *testing.T) {
		withLive := maps.Clone(files)
		withLive["live.json"] = dentalLive(t)
		data, err := WriteBundle(withLive, testModel)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ReadBundle(data)
		if err != nil {
			t.Fatal(err)
		}
		live, err := ParseLive(withLive["live.json"])
		if err != nil {
			t.Fatal(err)
		}
		want := *b
		want.Manifest.Files = maps.Clone(b.Manifest.Files)
		want.Manifest.Files["live.json"] = digest(withLive["live.json"])
		want.Digest, want.Live = digest(unpack(t, data)[0].data), live
		if !reflect.DeepEqual(got, &want) {
			t.Error("the bundle isn't what was written")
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
	longIntent := strings.Repeat("i", 100)
	tooBig := make([]byte, 64<<20+1)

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
		{"a long intent with no phrasings", signed("graph.json", change(t, files["graph.json"],
			patch{"add", jsontext.Pointer("/intents/" + longIntent), map[string]any{"kind": "control", "description": "x"}})),
			[]string{`no phrasings for the intent "` + longIntent[:80] + `…"`}},
		{"a long intent the graph lacks",
			signed("nlu/examples.json", examples(func(x map[string]any) { x[longIntent] = x["hours"] })),
			[]string{`the intent "` + longIntent[:80] + `…" isn't in graph.json`}},
		{"a long intent twice", signed("nlu/examples.json", []byte(`{"`+longIntent+`": 1, "`+longIntent+`": 2}`)),
			[]string{`nlu/examples.json: jsontext: duplicate object member name "` + longIntent[:80] + `…"`}},
		{"a live.json that the manifest doesn't name", with("live.json", dentalLive(t)),
			[]string{"live.json is in the bundle and not in its manifest"}},
		{"a bad live.json", signed("live.json", []byte(`{"llm": "groq/openai/gpt-oss-20b"}`)),
			[]string{"live.json: ", "systemPrompt", CodeSchema}},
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

// sizeRow is a valid bundle where one file is made size bytes long.
type sizeRow struct {
	Path    string `json:"path"`
	Size    int    `json:"size"`
	Refused bool   `json:"refused"`
}

func runSizes(t *testing.T, rows []sizeRow) {
	for _, row := range rows {
		files := dentalFiles(t)
		files["live.json"] = dentalLive(t)
		grow := func(path string, data []byte) []byte {
			if path != row.Path {
				return data
			}
			filler := []byte(" ") // JSON allows it at the end
			if !strings.HasSuffix(path, ".json") {
				filler = []byte{0}
			}
			return append(data, bytes.Repeat(filler, row.Size-len(data))...)
		}
		m := Manifest{Answr: "0.1", Files: map[string]string{}, NLU: ManifestNLU{testModel}}
		var entries []entry
		for path, data := range files {
			files[path] = grow(path, data)
			m.Files[path] = digest(files[path])
			entries = append(entries, entry{path, files[path]})
		}
		manifest, err := m.marshal()
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, entry{"manifest.json", grow("manifest.json", manifest)})

		limit := "4 MiB"
		if !strings.HasSuffix(row.Path, ".json") {
			limit = "64 MiB"
		}
		check := func(how string, err error) {
			t.Helper()
			if row.Refused {
				wantError(t, err, row.Path+" is over the limit of "+limit)
			} else if err != nil {
				t.Errorf("%s with %d bytes, %s: %v", row.Path, row.Size, how, err)
			}
		}
		_, err = ReadBundle(pack(t, entries))
		check("in a ZIP", err)
		_, err = ReadBundleDir(directory(entries))
		check("in a directory", err)
		if row.Path != "manifest.json" { // WriteBundle makes its own
			_, err = WriteBundle(files, testModel)
			check("written", err)
		}
	}
}

// countingFS counts what is read from its manifest.
type countingFS struct {
	fs.FS
	read *int
}

type countingFile struct {
	fs.File
	read *int
}

func (c countingFS) Open(name string) (fs.File, error) {
	f, err := c.FS.Open(name)
	if name != "manifest.json" || err != nil {
		return f, err
	}
	return countingFile{f, c.read}, nil
}

func (c countingFile) Read(p []byte) (int, error) {
	n, err := c.File.Read(p)
	*c.read += n
	return n, err
}

func TestBundleStopsReadingAtTheLimit(t *testing.T) {
	read := 0
	_, err := ReadBundleDir(countingFS{directory([]entry{{"manifest.json", make([]byte, 16<<20)}}), &read})
	wantError(t, err, "manifest.json is over the limit")
	if read != 4<<20+1 {
		t.Errorf("read %d bytes", read)
	}
}

// Each of these used gigabytes before it was refused, from a ZIP of less than 100 KB.
func TestHostileBundles(t *testing.T) {
	files := dentalFiles(t)

	// Every slot of the line is a problem in every intent that says it: 9 million in all.
	var g map[string]any
	if err := json.Unmarshal(files["graph.json"], &g); err != nil {
		t.Fatal(err)
	}
	slots, intents := g["slots"].(map[string]any), g["intents"].(map[string]any)
	var text strings.Builder
	for i := range 3000 {
		slots[fmt.Sprintf("s%d", i)] = map[string]any{"entity": "service", "filledBy": "caller"}
		fmt.Fprintf(&text, "{s%d}", i)
		intents[fmt.Sprintf("i%d", i)] = map[string]any{"kind": "answer", "description": "x", "line": "all"}
	}
	g["lines"].(map[string]any)["all"] = map[string]any{"text": text.String()}
	manyProblems, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}

	// A bad step is a problem with the long name of its flow in its place.
	steps := slices.Repeat([]any{map[string]any{"id": 1}}, 2000)
	g["flows"].(map[string]any)[strings.Repeat("f", 1<<20)] = map[string]any{"steps": steps}
	longName, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}

	// Each of the 100 problems shown is under one name of 2 MB, which the graph has twice.
	g = nil
	if err := json.Unmarshal(files["graph.json"], &g); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("f", 2_000_000)
	step := map[string]any{"id": "same", "collect": "service", "ask": "greeting", "invalid": "greeting", "again": "greeting"}
	g["flows"].(map[string]any)[long] = map[string]any{"steps": slices.Repeat([]any{step}, 200)}
	g["intents"].(map[string]any)[long] = map[string]any{"kind": "flow", "description": "x"}
	longPlaces, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}

	withGraph := func(graph []byte) []entry {
		m := Manifest{Answr: "0.1", Files: map[string]string{"graph.json": digest(graph)}, NLU: ManifestNLU{testModel}}
		entries := []entry{{"graph.json", graph}}
		for _, path := range []string{"nlu/examples.json", "nlu/head.safetensors"} {
			m.Files[path] = digest(files[path])
			entries = append(entries, entry{path, files[path]})
		}
		manifest, err := m.marshal()
		if err != nil {
			t.Fatal(err)
		}
		return append(entries, entry{"manifest.json", manifest})
	}
	objects := func(size int) []entry {
		return []entry{{"manifest.json", []byte(`{"x": [{}` + strings.Repeat(",{}", (size-11)/3) + `]}`)}}
	}
	for _, c := range []struct {
		name    string
		entries []entry
		want    string
	}{
		{"a manifest full of objects", objects(64 << 20), "manifest.json is over the limit of 4 MiB"},
		{"a manifest of 4 MiB full of objects", objects(4 << 20), "manifest.json: document"},
		{"a graph with a problem for every pair", withGraph(manyProblems), "Only the first 100 are shown"},
		{"a graph with a long name over many bad steps", withGraph(longName), "graph.json: /flows/" + strings.Repeat("f", 80) + "…/steps/"},
		{"a graph with a long name in 100 problems", withGraph(longPlaces), "Only the first 100 are shown"},
	} {
		t.Run(c.name, func(t *testing.T) {
			bundle := pack(t, c.entries)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := ReadBundle(bundle)
			runtime.ReadMemStats(&after)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("no error with %q", c.want) // the error itself can be long
			} else if len(err.Error()) > 100_000 {
				t.Errorf("the error has %d bytes", len(err.Error()))
			}
			if used := (after.TotalAlloc - before.TotalAlloc) >> 20; used >= 512 {
				t.Errorf("it took %d MiB", used)
			}
		})
	}

	// A list with nothing but bad items, which held 64 to 330 MiB, and 16 times that in a file of 4 MiB. Each item makes
	// garbage, so here only the most at one time counts.
	for _, c := range []struct{ list, item, want string }{
		{"/handlers/no", `{}`, "/handlers/no/0: missing properties 'from', 'say', 'option', 'set'"},
		{"/flows/book_visit/steps", `{}`, "/flows/book_visit/steps/0: missing property 'id'"},
		{"/flows/book_visit/steps", `{"id":1}`, "/flows/book_visit/steps/0/id: got number, want string"},
		{"/tools/check_availability/outcomes/open/when/status", `0`,
			"/tools/check_availability/outcomes/open/when/status/0: minimum: got 0, want 100"},
		{"/slots/day/cues", `0`, "/slots/day/cues/0: got number, want string"},
	} {
		t.Run(c.list[1:]+" full of "+c.item, func(t *testing.T) {
			graph := string(change(t, files["graph.json"],
				patch{"add", "/tools/check_availability/outcomes/open/when", map[string]any{}},
				patch{"add", jsontext.Pointer(c.list), "@"}))
			items := strings.Repeat(","+c.item, (256<<10-len(graph))/(len(c.item)+1))
			graph = replaceOnce(t, graph, `"@"`, "["+items[1:]+"]")
			bundle := pack(t, withGraph([]byte(graph)))
			graph, items = "", ""
			err := measure(t, bundle)
			wantError(t, err, "graph.json: "+c.want)
		})
	}
}

// measure reads a bundle and fails if it ever holds 50 MiB more than before.
func measure(t *testing.T, bundle []byte) error {
	t.Helper()
	held := func() uint64 {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	defer debug.SetGCPercent(debug.SetGCPercent(10)) // or garbage counts too, and how much depends on the machine
	runtime.GC()
	before, most := held(), uint64(0)
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-done:
				return
			case <-time.After(5 * time.Millisecond):
				most = max(most, held())
			}
		}
	}()
	_, err := ReadBundle(bundle)
	close(done)
	<-stopped
	if most > before+50<<20 {
		t.Errorf("it held %d MiB", (most-before)>>20)
	}
	return err
}

func wantError(t *testing.T, err error, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Errorf("got the error %v, want one with %q", err, part)
		}
	}
}
