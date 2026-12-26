package nlu

import (
	"cmp"
	"hash/fnv"
	"math"
	"slices"
	"strings"
)

const (
	wordFeatures    = 4096
	maxWordFeatures = 1 << 16
	wordWeight      = 0.8 // next to the vector of the model, which has length 1
	wordPiece       = 4   // characters
)

// feature is one number of the words of a sentence that isn't 0.
type feature struct {
	at    int
	value float64
}

// spell gives the features of a clean sentence that come from its words as they are written. The model knows what a sentence is
// about, and mixes up two intents that differ in a word: "how much is a cleaning" and "how long is a cleaning".
func spell(clean string, features int) []feature {
	if features == 0 || clean == "" {
		return nil
	}
	sums, seen := map[int]float64{}, map[string]bool{}
	count := func(text string, weight float64) {
		if seen[text] {
			return
		}
		seen[text] = true
		h := fnv.New32a()
		h.Write([]byte(text))
		sum := h.Sum32()
		if sum>>31 == 1 {
			weight = -weight
		}
		sums[int(sum&math.MaxInt32)%features] += weight
	}
	before := ""
	for i, word := range strings.Fields(clean) {
		count("w:"+word, 1)
		if i > 0 {
			count("b:"+before+" "+word, 0.7)
		}
		before = word
		runes := []rune("^" + word + "$")
		for i := 0; i+wordPiece <= len(runes); i++ {
			count("c:"+string(runes[i:i+wordPiece]), 0.4)
		}
	}
	out := make([]feature, 0, len(sums))
	for at, value := range sums {
		if value != 0 {
			out = append(out, feature{at, value})
		}
	}
	slices.SortFunc(out, func(a, b feature) int { return cmp.Compare(a.at, b.at) }) // so that sums round the same each time
	length := 0.0
	for _, f := range out {
		length += f.value * f.value
	}
	for i := range out {
		out[i].value *= wordWeight / math.Sqrt(length)
	}
	return out
}
