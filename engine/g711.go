package engine

import "encoding/binary"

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
	one := fromPCMU
	if f.Type == formatPCMA {
		one = fromPCMA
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
	one := toPCMU
	if f.Type == formatPCMA {
		one = toPCMA
	}
	out := make([]byte, 0, len(pcm)/2)
	for i := 0; i+1 < len(pcm); i += 2 {
		out = append(out, one(int16(binary.LittleEndian.Uint16(pcm[i:]))))
	}
	return out
}

func fromPCMU(b byte) int16 {
	b = ^b
	v := ((int(b&0x0f)<<3)+0x84)<<(b>>4&7) - 0x84
	if b&0x80 != 0 {
		v = -v
	}
	return int16(v)
}

func toPCMU(sample int16) byte {
	v, sign := int(sample), byte(0)
	if v < 0 {
		v, sign = -v, 0x80
	}
	v = min(v, 32635) + 0x84
	exponent := segment(v >> 7)
	return ^(sign | byte(exponent<<4) | byte(v>>(exponent+3)&0x0f))
}

func fromPCMA(b byte) int16 {
	b ^= 0x55
	v := int(b&0x0f)<<4 + 8
	if exponent := b >> 4 & 7; exponent > 0 {
		v = (v + 0x100) << (exponent - 1)
	}
	if b&0x80 == 0 {
		v = -v
	}
	return int16(v)
}

func toPCMA(sample int16) byte {
	v, sign := int(sample), byte(0x80)
	if v < 0 {
		v, sign = -v-1, 0
	}
	exponent, shift := segment(v>>7), 4
	if v >= 256 {
		shift = exponent + 3
	}
	return (sign | byte(exponent<<4) | byte(v>>shift&0x0f)) ^ 0x55
}

// segment is the place of the highest bit, 0 to 7.
func segment(v int) int {
	n := 0
	for v > 1 && n < 7 {
		v, n = v>>1, n+1
	}
	return n
}
