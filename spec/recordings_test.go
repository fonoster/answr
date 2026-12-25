package spec

import (
	"encoding/json/v2"
	"maps"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fonoster/answr/internal/audio"
	"github.com/fonoster/answr/internal/limit"
)

// recordedFiles is the dental agent with one recording.
func recordedFiles(t *testing.T, voice, text string, clip []byte) (_ map[string][]byte, id string) {
	t.Helper()
	files := dentalFiles(t)
	files[speechPath] = []byte(`{"stt": "deepgram/flux-general-en-v1.5", "voice": "deepgram/aura-2-thalia-en"}`)
	id = ClipID(voice, text)
	index, err := json.Marshal(Recordings{voice, map[string]string{id: text}})
	if err != nil {
		t.Fatal(err)
	}
	files[clipsPath], files[ClipPath(id)] = index, clip
	return files, id
}

func TestSPC080_Recordings(t *testing.T) {
	const thalia = "deepgram/aura-2-thalia-en"
	clip := audio.EncodeClip(make([]byte, 4800))
	files, id := recordedFiles(t, thalia, "Hello.", clip)
	if id != "d5e7cc5dca21aab2b10d1c5de2a0b02e53cb4ecf051239cb0b2d9ff599fa3229" {
		t.Errorf("the name is %s", id)
	}
	data, err := WriteBundle(files, testModel)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ReadBundle(data)
	if err != nil || len(b.Clips) != 1 || len(b.Clips[id]) != 2400 {
		t.Fatalf("got %d recordings, %v", len(b.Clips), err)
	}

	other := ClipID(thalia, "Bye.")
	for _, c := range []struct {
		name, want string
		change     func(files map[string][]byte)
	}{
		{"a clip that is cut", ClipPath(id) + ": it isn't a whole WAV file", func(f map[string][]byte) { f[ClipPath(id)] = clip[:len(clip)-2] }},
		{"a clip that isn't there", ClipPath(id) + " is missing", func(f map[string][]byte) { delete(f, ClipPath(id)) }},
		{"a clip that the index doesn't have", ClipPath(other) + " isn't in speech/index.json", func(f map[string][]byte) { f[ClipPath(other)] = clip }},
		{"no index", "speech/index.json is missing", func(f map[string][]byte) { delete(f, clipsPath) }},
		{"another text", "isn't the name of", func(f map[string][]byte) {
			f[clipsPath] = []byte(strings.Replace(string(f[clipsPath]), "Hello.", "Hell.", 1))
		}},
		{"another voice", "the recordings are of " + thalia, func(f map[string][]byte) {
			f[speechPath] = []byte(`{"stt": "deepgram/flux-general-en-v1.5", "voice": "deepgram/aura-2-luna-en"}`)
		}},
		{"no speech.json", "no speech.json", func(f map[string][]byte) { delete(f, speechPath) }},
		{"another name", CodeSchema, func(f map[string][]byte) { f["speech/clips/hello.wav"] = clip }},
		{"a clip over the limit", "over the limit of 4 MiB", func(f map[string][]byte) { f[ClipPath(id)] = make([]byte, limit.ClipSize+1) }},
	} {
		changed := maps.Clone(files)
		c.change(changed)
		_, err := WriteBundle(changed, testModel)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %s", c.name, err, c.want)
		}
	}
}

// Many recordings that are each small enough stop at the limit for all of them, before their digests are checked.
func TestSPC080_AllTheRecordings(t *testing.T) {
	big := make([]byte, limit.ClipSize)
	files := fstest.MapFS{}
	m := Manifest{Answr: "0.1", Files: map[string]string{}, NLU: ManifestNLU{testModel}}
	add := func(path string, data []byte) {
		files[path] = &fstest.MapFile{Data: data}
		m.Files[path] = digest(nil)
	}
	for path, data := range dentalFiles(t) {
		add(path, data)
	}
	for i := range limit.ClipsSize/limit.ClipSize + 1 {
		add(ClipPath(ClipID("a/b", string(rune('a'+i)))), big)
	}
	head, err := m.marshal()
	if err != nil {
		t.Fatal(err)
	}
	files[manifestPath] = &fstest.MapFile{Data: head}
	if _, err := ReadBundleDir(files); err == nil || !strings.Contains(err.Error(), "the recordings are over the limit of 256 MiB") {
		t.Errorf("got %v", err)
	}
}
