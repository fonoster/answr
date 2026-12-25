package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
)

// ClipRate is the samples per second of a recording.
const ClipRate = 24000

// headerSize is that of the only WAV header that Answr writes and reads.
const headerSize = 58

// EncodeClip makes the WAV file of a recording: G.711 µ-law, which has half the size of PCM. pcm is 16-bit little-endian
// mono, at ClipRate.
func EncodeClip(pcm []byte) []byte {
	samples := (len(pcm)/2 + 1) &^ 1 // WAV wants an even size
	out := append(make([]byte, 0, headerSize+samples), header(samples)...)
	for i := 0; i+1 < len(pcm); i += 2 {
		out = append(out, ToPCMU(int16(binary.LittleEndian.Uint16(pcm[i:]))))
	}
	if len(out) < headerSize+samples {
		out = append(out, ToPCMU(0))
	}
	return out
}

func header(samples int) []byte {
	h := append(make([]byte, 0, headerSize), "RIFF"...)
	h = binary.LittleEndian.AppendUint32(h, uint32(headerSize-8+samples))
	h = append(h, "WAVEfmt "...)
	h = binary.LittleEndian.AppendUint32(h, 18)
	h = binary.LittleEndian.AppendUint16(h, 7) // µ-law
	h = binary.LittleEndian.AppendUint16(h, 1)
	h = binary.LittleEndian.AppendUint32(h, ClipRate)
	h = binary.LittleEndian.AppendUint32(h, ClipRate) // bytes per second
	h = binary.LittleEndian.AppendUint16(h, 1)
	h = binary.LittleEndian.AppendUint16(h, 8)
	h = binary.LittleEndian.AppendUint16(h, 0)
	h = append(h, "fact"...)
	h = binary.LittleEndian.AppendUint32(h, 4)
	h = binary.LittleEndian.AppendUint32(h, uint32(samples))
	h = append(h, "data"...)
	return binary.LittleEndian.AppendUint32(h, uint32(samples))
}

// ReadClip gives the µ-law samples of a file that EncodeClip made. One that is cut is an error.
func ReadClip(file []byte) ([]byte, error) {
	samples := len(file) - headerSize
	if samples <= 0 || samples%2 != 0 || !bytes.Equal(file[:headerSize], header(samples)) {
		return nil, errors.New("it isn't a whole WAV file with G.711 µ-law, mono, at 24000 samples per second")
	}
	return file[headerSize:], nil
}

// DecodeClip gives PCM, 16-bit little-endian, at another rate.
func DecodeClip(ulaw []byte, rate int) []byte {
	in := make([]float64, len(ulaw))
	for i, b := range ulaw {
		in[i] = float64(FromPCMU(b))
	}
	out := make([]byte, 0, 2*(len(in)*rate/ClipRate+1))
	if rate == ClipRate {
		for _, v := range in {
			out = binary.LittleEndian.AppendUint16(out, uint16(int16(v)))
		}
		return out
	}
	// A windowed sinc. It takes out what the lower of the two rates can't have, which would be heard as noise.
	const zeros = 16
	step := float64(ClipRate) / float64(rate)
	cut := min(1, 1/step)
	width := zeros / cut
	for n := range len(in) * rate / ClipRate {
		at := float64(n) * step
		var sum, weights float64
		for i := max(0, int(math.Ceil(at-width))); i < len(in) && float64(i) <= at+width; i++ {
			x := float64(i) - at
			w := 0.5 + 0.5*math.Cos(math.Pi*x/width)
			if x != 0 {
				w *= math.Sin(math.Pi*x*cut) / (math.Pi * x * cut)
			}
			sum, weights = sum+w*in[i], weights+w
		}
		v := max(math.MinInt16, min(math.MaxInt16, math.Round(sum/weights)))
		out = binary.LittleEndian.AppendUint16(out, uint16(int16(v)))
	}
	return out
}
