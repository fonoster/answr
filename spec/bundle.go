package spec

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"strings"

	"github.com/fonoster/answr/internal/limit"
)

const manifestPath = "manifest.json"

// Bundle is what a .answr bundle has, checked.
type Bundle struct {
	Manifest Manifest
	Digest   string // "sha256:..." of manifest.json, so it covers every file
	Graph    *Graph
	Examples []byte            // nlu/examples.json, for nlu.ReadExamples
	Head     []byte            // nlu/head.safetensors, for nlu.ReadHead
	Live     *Live             // nil for backup lines only
	Speech   *Speech           // nil for text only
	Clips    map[string][]byte // the recordings, by ClipID: G.711 µ-law at 24000 samples per second
}

// Live is live.json: what a live LLM needs to answer the turns off the map.
type Live struct {
	LLM          string `json:"llm"` // provider/model
	SystemPrompt string `json:"systemPrompt"`
}

// ParseLive reads a live.json. For an invalid one the error is Problems.
func ParseLive(data []byte) (*Live, error) {
	l, err := parse[Live](data, liveSchema)
	adviseLive(err, "/llm")
	return l, err
}

// Speech is speech.json: what hears and speaks in a call over audio.
type Speech struct {
	STT   string `json:"stt"`   // provider/model
	Voice string `json:"voice"` // provider/voice, or elevenlabs/<model>/<voice id>
}

// ParseSpeech reads a speech.json. For an invalid one the error is Problems.
func ParseSpeech(data []byte) (*Speech, error) {
	s, err := parse[Speech](data, speechSchema)
	adviseVoice(err, "/voice")
	return s, err
}

// ReadBundle reads and checks a .answr file. A ZIP from any tool will do.
func ReadBundle(data []byte) (*Bundle, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("reading the bundle: %w", err)
	}
	found := map[string][]opener{}
	for _, file := range archive.File {
		if !strings.HasSuffix(file.Name, "/") && !hidden(file.Name) {
			found[file.Name] = append(found[file.Name], file.Open)
		}
	}
	return readBundle(found)
}

// ReadBundleDir reads and checks the files of a bundle in a plain directory.
func ReadBundleDir(dir fs.FS) (*Bundle, error) {
	found := map[string][]opener{}
	err := fs.WalkDir(dir, ".", func(path string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case path == ".":
		case hidden(path) && entry.IsDir():
			return fs.SkipDir
		case !hidden(path) && !entry.IsDir():
			found[path] = []opener{func() (io.ReadCloser, error) { return dir.Open(path) }}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading the bundle: %w", err)
	}
	return readBundle(found)
}

// opener opens a file. A path of a ZIP can have several.
type opener func() (io.ReadCloser, error)

// hidden is for what systems leave behind, such as .DS_Store and __MACOSX/._graph.json.
func hidden(path string) bool {
	return strings.HasPrefix(path, ".") || strings.Contains(path, "/.")
}

func readBundle(found map[string][]opener) (*Bundle, error) {
	manifest, err := readFile(found, manifestPath)
	if err != nil {
		return nil, err
	}
	m, err := ParseManifest(manifest)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", manifestPath, err)
	}

	paths := sortedKeys(m.Files)
	for _, path := range paths {
		if len(found[path]) == 0 {
			return nil, missing(path)
		}
	}
	for _, path := range sortedKeys(found) {
		if _, ok := m.Files[path]; !ok && path != manifestPath {
			return nil, fmt.Errorf("%s is in the bundle and not in its manifest", path)
		}
		if len(found[path]) > 1 {
			return nil, repeated(path)
		}
	}

	files := map[string][]byte{}
	clips := 0
	for _, path := range paths {
		if files[path], err = readFile(found, path); err != nil {
			return nil, err
		}
		if isClip(path) {
			if clips += len(files[path]); clips > limit.ClipsSize {
				return nil, fmt.Errorf("the recordings are over the limit of %d MiB", limit.ClipsSize>>20)
			}
		}
	}
	for _, path := range paths {
		if digest(files[path]) != m.Files[path] {
			return nil, fmt.Errorf("%s isn't the file the manifest names. If you edited it, run answr retrain", path)
		}
	}
	g, err := ParseGraph(files[graphPath])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", graphPath, err)
	}
	if err := checkIntents(g, files[examplesPath]); err != nil {
		return nil, fmt.Errorf("%s: %w", examplesPath, err)
	}
	b := &Bundle{Manifest: *m, Digest: digest(manifest), Graph: g, Examples: files[examplesPath], Head: files[headPath]}
	if data, ok := files[livePath]; ok {
		if b.Live, err = ParseLive(data); err != nil {
			return nil, fmt.Errorf("%s: %w", livePath, err)
		}
	}
	if data, ok := files[speechPath]; ok {
		if b.Speech, err = ParseSpeech(data); err != nil {
			return nil, fmt.Errorf("%s: %w", speechPath, err)
		}
	}
	if b.Clips, err = readClips(files, b.Speech); err != nil {
		return nil, err
	}
	return b, nil
}

func missing(path string) error  { return fmt.Errorf("%s is missing from the bundle", path) }
func repeated(path string) error { return fmt.Errorf("%s is in the bundle more than once", path) }

func readFile(found map[string][]opener, path string) ([]byte, error) {
	switch len(found[path]) {
	case 0:
		return nil, missing(path)
	case 1:
	default:
		return nil, repeated(path)
	}
	f, err := found[path][0]()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	defer f.Close()
	if strings.HasSuffix(path, ".json") {
		return limit.Read(f, path, limit.JSONSize)
	}
	if isClip(path) {
		return limit.Read(f, path, limit.ClipSize)
	}
	return limit.Read(f, path, limit.FileSize)
}

// checkIntents compares the intents of the phrasings with those of the graph and off_map.
func checkIntents(g *Graph, examples []byte) error {
	var phrasings map[string]jsontext.Value
	if err := json.Unmarshal(examples, &phrasings); err != nil {
		return shortNames(err)
	}
	for _, intent := range append(sortedKeys(g.Intents), OffMap) {
		if _, ok := phrasings[intent]; !ok {
			return fmt.Errorf("no phrasings for the intent %q", limit.Short(intent))
		}
	}
	for _, intent := range sortedKeys(phrasings) {
		if _, ok := g.Intents[intent]; !ok && intent != OffMap {
			return fmt.Errorf("the intent %q isn't in %s", limit.Short(intent), graphPath)
		}
	}
	return nil
}

func digest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

// WriteBundle makes the manifest and the ZIP. files has everything but the manifest, by path. The same files always give
// the same bytes, and what ReadBundle would refuse is an error.
func WriteBundle(files map[string][]byte, m MatchModel) ([]byte, error) {
	manifest := Manifest{
		Answr: fmt.Sprintf("%d.%d", formatMajor, formatMinor),
		Files: map[string]string{},
		NLU:   ManifestNLU{Model: m},
	}
	for path, data := range files {
		manifest.Files[path] = digest(data)
	}
	head, err := manifest.marshal()
	if err != nil {
		return nil, fmt.Errorf("writing %s: %w", manifestPath, err)
	}

	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	err = writeFile(archive, manifestPath, head)
	for _, path := range sortedKeys(files) {
		err = errors.Join(err, writeFile(archive, path, files[path]))
	}
	if err := errors.Join(err, archive.Close()); err != nil {
		return nil, fmt.Errorf("writing the bundle: %w", err)
	}
	if _, err := ReadBundle(out.Bytes()); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeFile(archive *zip.Writer, path string, data []byte) error {
	// Create would put the size and the CRC after the data, and some unzippers refuse a file that isn't compressed
	// without them in its header.
	w, err := archive.CreateRaw(&zip.FileHeader{
		Name:               path,
		Method:             zip.Store,
		ModifiedDate:       1<<5 | 1, // 1980-01-01
		CRC32:              crc32.ChecksumIEEE(data),
		CompressedSize64:   uint64(len(data)),
		UncompressedSize64: uint64(len(data)),
	})
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}
