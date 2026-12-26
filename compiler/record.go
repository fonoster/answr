package compiler

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/fonoster/answr/core"
	"github.com/fonoster/answr/internal/audio"
	"github.com/fonoster/answr/internal/files"
	"github.com/fonoster/answr/internal/limit"
	"github.com/fonoster/answr/providers"
	"github.com/fonoster/answr/spec"
)

// voicePrices are in dollars for a million characters, by how a voice starts.
var voicePrices = map[string]float64{
	// Read on 2026-12-25 at https://deepgram.com/pricing, pay as you go.
	"deepgram/aura-2-": 30,
	// Read on 2026-12-25 at https://elevenlabs.io/pricing/api.
	"elevenlabs/eleven_flash_v2_5/":      40,
	"elevenlabs/eleven_turbo_v2_5/":      40,
	"elevenlabs/eleven_v4_turbo/":        40,
	"elevenlabs/eleven_multilingual_v2/": 80,
	"elevenlabs/eleven_v3/":              80,
}

// VoicePriceOf gives the price of a call.voice, in dollars for a million characters.
func VoicePriceOf(voice string) (float64, error) {
	for start, price := range voicePrices {
		if strings.HasPrefix(voice, start) {
			return price, nil
		}
	}
	return 0, fmt.Errorf("%w for %s, so a spending limit can't be kept. There is one for %s",
		ErrNoPrice, voice, strings.Join(slices.Sorted(maps.Keys(voicePrices)), ", "))
}

// maxTexts is how many recordings one line can take. One with more is spoken live.
const maxTexts = 1000

// Voice records what an agent says. Each recording is kept in Dir under the name of its voice and text, so only a new text or
// another voice is paid for.
type Voice struct {
	Name     string        // call.voice
	TTS      providers.TTS // nil for only the recordings that are there
	Speaker  string        // the voice that TTS is asked for
	Language string
	Dir      string
	Ways     int // how many recordings the other wordings of a line with values may take. Without it, they are spoken live

	Price   float64 // in dollars for a million characters
	MaxCost float64 // in dollars, for what this Voice records

	Asked      int // how many texts weren't recorded
	Characters int // in them
	Spent      float64

	Recorded int // how many recordings the bundle has
	Texts    int // of the lines that can be recorded
	Live     int // how many lines can't
}

// Record adds the recordings to the bundle. After an error, those that it made are in Dir.
func (v *Voice) Record(ctx context.Context, s *Source) error {
	g, err := spec.ParseGraph(s.Files[GraphPath])
	if err != nil {
		return err
	}
	texts := v.texts(g)
	index := spec.Recordings{Voice: v.Name, Clips: map[string]string{}}
	size := 0
	for _, text := range texts {
		if size > limit.ClipsSize-limit.ClipSize {
			break // the rest is spoken live
		}
		id := spec.ClipID(v.Name, text)
		file, err := v.clip(ctx, id, text)
		if err != nil {
			return err
		}
		if file == nil {
			continue
		}
		size += len(file)
		index.Clips[id] = text
		s.Files[spec.ClipPath(id)] = file
	}
	if v.Recorded = len(index.Clips); v.Recorded == 0 {
		return nil
	}
	s.Files[ClipsPath], err = write(index)
	return err
}

// CountTexts gives how many texts of an agent can be recorded, how many of those are, and how many lines are always spoken live, because they have
// a value that can be anything, or too many of them.
func CountTexts(b *spec.Bundle) (texts, recorded, live int) {
	v := new(Voice)
	all := v.texts(b.Graph)
	for _, text := range all {
		if _, ok := b.Clips[spec.ClipID(b.Speech.Voice, text)]; ok {
			recorded++
		}
	}
	return len(all), recorded, v.Live
}

// texts are what the lines can be, first those of the lines with the fewest: they are said the most.
func (v *Voice) texts(g *spec.Graph) []string {
	var lines [][]string
	for _, id := range slices.Sorted(maps.Keys(g.Lines)) {
		if texts := core.Texts(g, id, maxTexts); texts != nil {
			lines = append(lines, texts)
		} else {
			v.Live++
		}
	}
	slices.SortStableFunc(lines, func(a, b []string) int { return cmp.Compare(len(a), len(b)) })
	for _, id := range slices.Sorted(maps.Keys(g.Lines)) {
		lines = append(lines, core.OtherTexts(g, id, v.Ways)) // the last, since most calls never say them
	}
	var all []string
	seen := map[string]bool{}
	for _, text := range slices.Concat(lines...) {
		if !seen[text] {
			seen[text] = true
			all = append(all, text)
		}
	}
	v.Texts = len(all)
	return all
}

// clip gives the recording of a text as a file, or nil when there is none and no voice to make it.
func (v *Voice) clip(ctx context.Context, id, text string) ([]byte, error) {
	path := filepath.Join(v.Dir, id+".wav")
	file, err := readClip(path)
	if file != nil || err != nil || v.TTS == nil {
		return file, err
	}
	characters := utf8.RuneCountInString(text)
	cost := v.Price * float64(characters) / 1e6
	if v.Spent+cost > v.MaxCost {
		return nil, fmt.Errorf("%w: the next recording costs $%.4f, and $%.4f is left", ErrOverLimit, cost, v.MaxCost-v.Spent)
	}
	if err := files.CanWrite(v.Dir); err != nil {
		return nil, fmt.Errorf("the recording couldn't be kept, so it wasn't asked for: %w", err)
	}
	v.Asked++
	v.Characters += characters
	pcm, err := v.speak(ctx, text)
	// A request that the provider refused costs nothing.
	if failed, ok := errors.AsType[*providers.Error](err); !ok || failed.Status < 400 || failed.Status >= 500 {
		v.Spent += cost
	}
	if err != nil {
		return nil, fmt.Errorf("recording %q: %w", limit.Short(text), err)
	}
	file = audio.EncodeClip(pcm)
	return file, files.Replace(path, file)
}

func (v *Voice) speak(ctx context.Context, text string) ([]byte, error) {
	sound, err := v.TTS.Speak(ctx, providers.Speech{Text: text, Voice: v.Speaker, Language: v.Language, Rate: audio.ClipRate})
	if err != nil {
		return nil, err
	}
	defer sound.Close()
	pcm, err := limit.Read(sound, "the sound", 2*(limit.ClipSize-1<<10))
	switch {
	case err != nil:
		return nil, err
	case len(pcm) < 2 || len(pcm)%2 != 0:
		return nil, errors.New("the voice gave no sound, or a part of it")
	}
	return pcm, nil
}

// readClip gives nil when there is no file, or half of one.
func readClip(path string) ([]byte, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	file, err := limit.Read(f, path, limit.ClipSize)
	if err != nil {
		return nil, err
	}
	if _, err := audio.ReadClip(file); err != nil {
		return nil, nil
	}
	return file, nil
}
