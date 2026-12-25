package spec

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"regexp"
	"strconv"

	"github.com/fonoster/answr/internal/limit"
)

// The newest format this runtime reads, which is also the one it writes.
const (
	formatMajor = 0
	formatMinor = 1
)

// The files a bundle has besides its manifest. Only live.json, speech.json and speech/ can be left out.
const (
	graphPath    = "graph.json"
	livePath     = "live.json"
	speechPath   = "speech.json"
	clipsPath    = "speech/index.json"
	examplesPath = "nlu/examples.json"
	headPath     = "nlu/head.safetensors"
)

// Manifest is manifest.json: what is in a bundle, and the model it needs. See answr.md.
type Manifest struct {
	Answr string            `json:"answr"`
	Files map[string]string `json:"files"` // the digest of each file, by path
	NLU   ManifestNLU       `json:"nlu"`
}

// ManifestNLU is what a bundle needs to understand sentences.
type ManifestNLU struct {
	Model MatchModel `json:"model"`
}

// ParseManifest reads a manifest.json. For an invalid one the error is Problems.
func ParseManifest(data []byte) (*Manifest, error) {
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, syntaxProblem(err)
	}
	// Before the schema: a newer format may have keys that would only look unknown.
	if problem, ok := newerFormat(doc); ok {
		return nil, Problems{problem}
	}
	return parse[Manifest](data, manifestSchema)
}

var formatVersion = regexp.MustCompile(`^(\d+)\.(\d+)$`)

func newerFormat(doc any) (Problem, bool) {
	manifest, _ := doc.(map[string]any)
	version, _ := manifest["answr"].(string)
	parts := formatVersion.FindStringSubmatch(version)
	if parts == nil {
		return Problem{}, false
	}
	// A number too big for 64 bits comes back as the biggest one, which is newer too.
	major, _ := strconv.ParseUint(parts[1], 10, 64)
	minor, _ := strconv.ParseUint(parts[2], 10, 64)
	if major < formatMajor || major == formatMajor && minor <= formatMinor {
		return Problem{}, false
	}
	return Problem{CodeNewerFormat, "/answr", fmt.Sprintf("this bundle is format %s, and this runtime reads up to %d.%d",
		limit.Short(version), formatMajor, formatMinor)}, true
}

// marshal writes the manifest as it goes in a bundle, always with the same bytes.
func (m Manifest) marshal() ([]byte, error) {
	files := Ordered[string]{}
	for _, path := range sortedKeys(m.Files) {
		files = append(files, Entry[string]{path, m.Files[path]})
	}
	data, err := json.Marshal(struct {
		Answr string          `json:"answr"`
		Files Ordered[string] `json:"files"`
		NLU   ManifestNLU     `json:"nlu"`
	}{m.Answr, files, m.NLU}, jsontext.WithIndent("  "))
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
