// Package audio has the encodings of the sound that Answr stores and sends.
package audio

// FromPCMU decodes a sample of G.711 µ-law.
func FromPCMU(b byte) int16 {
	b = ^b
	v := ((int(b&0x0f)<<3)+0x84)<<(b>>4&7) - 0x84
	if b&0x80 != 0 {
		v = -v
	}
	return int16(v)
}

// ToPCMU encodes one.
func ToPCMU(sample int16) byte {
	v, sign := int(sample), byte(0)
	if v < 0 {
		v, sign = -v, 0x80
	}
	v = min(v, 32635) + 0x84
	exponent := segment(v >> 7)
	return ^(sign | byte(exponent<<4) | byte(v>>(exponent+3)&0x0f))
}

// FromPCMA decodes a sample of G.711 A-law.
func FromPCMA(b byte) int16 {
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

// ToPCMA encodes one.
func ToPCMA(sample int16) byte {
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
