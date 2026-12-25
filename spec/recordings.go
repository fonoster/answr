package spec

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"github.com/fonoster/answr/internal/audio"
	"github.com/fonoster/answr/internal/limit"
)

// Recordings is speech/index.json: which voice was recorded, and what each clip says.
type Recordings struct {
	Voice string            `json:"voice"`
	Clips map[string]string `json:"clips"` // by ClipID
}

// ParseRecordings reads a speech/index.json. For an invalid one the error is Problems.
func ParseRecordings(data []byte) (*Recordings, error) {
	r, err := parse[Recordings](data, clipsSchema)
	adviseVoice(err, "/voice")
	return r, err
}

// ClipID is the name of the recording of a text, with its values filled in.
func ClipID(voice, text string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(voice+"\n"+text)))
}

// ClipPath is where a bundle has a recording.
func ClipPath(id string) string { return clipsDir + id + ".wav" }

const clipsDir = "speech/clips/"

func isClip(path string) bool { return strings.HasPrefix(path, clipsDir) }

// readClips checks the recordings of a bundle, and gives their µ-law samples.
func readClips(files map[string][]byte, s *Speech) (map[string][]byte, error) {
	index, ok := files[clipsPath]
	if !ok {
		for _, path := range sortedKeys(files) {
			if isClip(path) {
				return nil, missing(clipsPath)
			}
		}
		return nil, nil
	}
	r, err := ParseRecordings(index)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%s: %w", clipsPath, err)
	case s == nil:
		return nil, errors.New("the bundle has recordings, and no " + speechPath)
	case r.Voice != s.Voice:
		return nil, fmt.Errorf("the recordings are of %s, and %s has %s. Compile the agent again, or take speech/ out and retrain",
			limit.Short(r.Voice), speechPath, limit.Short(s.Voice))
	}
	clips := map[string][]byte{}
	for _, id := range sortedKeys(r.Clips) {
		path := ClipPath(id)
		file, ok := files[path]
		if !ok {
			return nil, missing(path)
		}
		if ClipID(r.Voice, r.Clips[id]) != id {
			return nil, fmt.Errorf("%s: %s isn't the name of %q", clipsPath, id, limit.Short(r.Clips[id]))
		}
		if clips[id], err = audio.ReadClip(file); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	for _, path := range sortedKeys(files) {
		if id := strings.TrimSuffix(strings.TrimPrefix(path, clipsDir), ".wav"); isClip(path) && clips[id] == nil {
			return nil, fmt.Errorf("%s isn't in %s", path, clipsPath)
		}
	}
	return clips, nil
}
