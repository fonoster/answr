package engine

import (
	"encoding/binary"

	"github.com/fonoster/answr/internal/audio"
)

// The formats of the sound on the wire, as OpenAI names them.
const (
	formatPCM  = "audio/pcm" // 16-bit little-endian mono
	formatPCMU = "audio/pcmu"
	formatPCMA = "audio/pcma"
)

// audioFormat is one direction of a call.
type audioFormat struct {
	Type string `json:"type"`
	Rate int    `json:"rate,omitzero"` // of PCM. G.711 is always 8000
}

func (f audioFormat) decode(data []byte) []byte {
	if f.Type == formatPCM {
		return data
	}
	one := audio.FromPCMU
	if f.Type == formatPCMA {
		one = audio.FromPCMA
	}
	out := make([]byte, 0, 2*len(data))
	for _, b := range data {
		out = binary.LittleEndian.AppendUint16(out, uint16(one(b)))
	}
	return out
}

func (f audioFormat) encode(pcm []byte) []byte {
	if f.Type == formatPCM {
		return pcm
	}
	one := audio.ToPCMU
	if f.Type == formatPCMA {
		one = audio.ToPCMA
	}
	out := make([]byte, 0, len(pcm)/2)
	for i := 0; i+1 < len(pcm); i += 2 {
		out = append(out, one(int16(binary.LittleEndian.Uint16(pcm[i:]))))
	}
	return out
}
