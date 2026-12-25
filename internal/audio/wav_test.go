package audio

import (
	"encoding/binary"
	"math"
	"testing"
)

// tone is a second of sound at a pitch.
func tone(hertz float64) []byte {
	var pcm []byte
	for i := range ClipRate {
		pcm = binary.LittleEndian.AppendUint16(pcm, uint16(int16(8000*math.Sin(2*math.Pi*hertz*float64(i)/ClipRate))))
	}
	return pcm
}

// loudness is the average, without the ends.
func loudness(pcm []byte) float64 {
	var sum float64
	n := len(pcm) / 2
	for i := n / 10; i < n*9/10; i++ {
		v := float64(int16(binary.LittleEndian.Uint16(pcm[2*i:])))
		sum += v * v
	}
	return math.Sqrt(sum / (float64(n) * 0.8))
}

func TestClip(t *testing.T) {
	file := EncodeClip(tone(1000))
	ulaw, err := ReadClip(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, rate := range []int{8000, 16000, 24000, 48000} {
		pcm := DecodeClip(ulaw, rate)
		if len(pcm) != 2*rate {
			t.Errorf("at %d: a second has %d bytes", rate, len(pcm))
		}
		if got := loudness(pcm); math.Abs(got-8000/math.Sqrt2) > 100 {
			t.Errorf("at %d: the loudness is %.0f", rate, got)
		}
	}
	// 5000 Hz doesn't fit in 8000 samples per second, and would come back as 3000 Hz.
	high, err := ReadClip(EncodeClip(tone(5000)))
	if err != nil {
		t.Fatal(err)
	}
	if got := loudness(DecodeClip(high, 8000)); got > 60 {
		t.Errorf("a sound that is too high still has a loudness of %.0f", got)
	}

	if odd, err := ReadClip(EncodeClip(make([]byte, 6))); err != nil || len(odd) != 4 {
		t.Errorf("three samples: got %d, %v", len(odd), err)
	}
	for name, broken := range map[string][]byte{"empty": nil, "only a header": EncodeClip(nil), "cut": file[:len(file)-2], "longer": append(file[:len(file):len(file)], 0, 0)} {
		if _, err := ReadClip(broken); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
