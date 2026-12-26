package nlu

import (
	"bytes"
	"encoding/binary"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/fonoster/answr/spec"
)

func TestHeadRoundTrip(t *testing.T) {
	t.Run("without words", func(t *testing.T) { checkRoundTrip(t, trained(t)) })
	h, err := Train(t.Context(), newFake(), Examples{"book": {Train: []string{"book it"}, Alone: []string{"booking"}}, spec.OffMap: {Train: []string{"no"}}})
	if err != nil {
		t.Fatal(err)
	}
	if h.words != wordFeatures || len(h.coef) != 2*(8+wordFeatures) {
		t.Errorf("got %d words and %d weights", h.words, len(h.coef))
	}
	if len(h.alone) != 8 || len(h.aloneOwner) != 1 {
		t.Errorf("got %d numbers and %d owners of alone", len(h.alone), len(h.aloneOwner))
	}
	t.Run("with words and alone", func(t *testing.T) { checkRoundTrip(t, h) })
}

func checkRoundTrip(t *testing.T, h *Head) {
	t.Helper()
	first, err := h.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	read, err := ReadHead(first)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(read, h) {
		t.Errorf("got %+v\nwant %+v", read, h)
	}
	again, err := read.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, again) {
		t.Error("the bytes differ the second time")
	}
	if size := binary.LittleEndian.Uint64(first); size%8 != 0 {
		t.Errorf("the header has %d bytes, not a multiple of 8", size)
	}
}

func TestReadHeadWithTensorsInAnotherOrder(t *testing.T) {
	h := trained(t)
	h.bias = []float32{0.5, -0.5}
	ours, err := h.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	// owner, vectors, bias, coef
	start := 8 + int(binary.LittleEndian.Uint64(ours))
	header, data := string(ours[:start]), ours[start:]
	theirs := []byte(strings.NewReplacer("[0,64]", "[116,180]", "[64,72]", "[108,116]", "[72,168]", "[12,108]", "[168,180]", "[0,12]").
		Replace(header))
	binary.LittleEndian.PutUint64(theirs, uint64(len(theirs)-8))
	for _, part := range [][]byte{data[168:], data[72:168], data[64:72], data[:64]} {
		theirs = append(theirs, part...)
	}
	read, err := ReadHead(theirs)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(read, h) {
		t.Errorf("got %+v\nwant %+v", read, h)
	}
	again, err := read.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, ours) {
		t.Error("the bytes differ from the ones in our order")
	}
}

func TestFormatThreshold(t *testing.T) {
	for v, want := range map[float64]string{0.45: "0.45", 0.5: "0.50", 1: "1.00", 0.125: "0.125"} {
		if got := formatThreshold(v); got != want {
			t.Errorf("%v: got %s, want %s", v, got, want)
		}
	}
}

// The head these tests change has 2 intents, 3 vectors and 8 dimensions: coef is 64 bytes, bias 8, vectors 96, owner 12.
func TestReadHeadRefuses(t *testing.T) {
	valid, err := trained(t).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	size := binary.LittleEndian.Uint64(valid)
	header, data := string(valid[8:8+size]), valid[8+size:]
	file := func(header string, data []byte) []byte {
		out := binary.LittleEndian.AppendUint64(nil, uint64(len(header)))
		return append(append(out, header...), data...)
	}

	const coef = `"coef":{"dtype":"F32","shape":[2,8],"data_offsets":[0,64]}`
	for _, c := range []struct{ name, old, new, want string }{
		{"an unknown format", "answr-head-1", "answr-head-2", "unknown format"},
		{"a missing key", `"minSimilarity":"0.50"`, "", "minSimilarity"},
		{"an unknown key", `"format":`, `"extra":"1","format":`, "extra"},
		{"a repeated key", `"format":`, `"format":"answr-head-1","format":`, "duplicate"},
		{"an unknown key of the model", `{\"id\":`, `{\"extra\":1,\"id\":`, "extra"},
		{"unsorted intents", `[\"book\",\"off_map\"]`, `[\"off_map\",\"book\"]`, "not sorted"},
		{"repeated intents", `[\"book\",\"off_map\"]`, `[\"book\",\"book\"]`, "repeated"},
		{"no intents", `[\"book\",\"off_map\"]`, `[]`, "no intents"},
		{"a threshold that isn't a number", `"0.50"`, `"NaN"`, "not a number"},
		{"a null threshold", `"0.50"`, `"null"`, "not a number"},
		{"a threshold under 0", `"0.50"`, `"-0.1"`, "not a number"},
		{"a threshold over 1", `"0.50"`, `"1.1"`, "not a number"},
		{"a vocabulary with an intent that isn't there", `{\"a\":[0`, `{\"a\":[2`, "not one of the 2"},
		{"words that aren't there", `"format":`, `"words":"4","format":`, "coef"},
		{"no words", `"format":`, `"words":"0","format":`, "words"},
		{"words that aren't a number", `"format":`, `"words":"+4","format":`, "words"},
		{"too many words", `"format":`, `"words":"65537","format":`, "words"},
		{"a missing tensor", coef + ",", "", "coef"},
		{"an extra tensor", coef, coef + `,"extra":{"dtype":"F32","shape":[0],"data_offsets":[180,180]}`, "extra"},
		{"alone without its owners", coef, coef + `,"alone":{"dtype":"F32","shape":[1,8],"data_offsets":[180,212]}`, "need each other"},
		{"a wrong type", `"I32"`, `"F32"`, "owner"},
		{"a wrong shape", `"shape":[2,8]`, `"shape":[8,2]`, "coef"},
		{"a gap", `"data_offsets":[64,72]`, `"data_offsets":[68,76]`, "bias"},
		{"an overlap", `"data_offsets":[72,168]`, `"data_offsets":[64,160]`, "overlap"},
		{"offsets outside the file", `"data_offsets":[168,180]`, `"data_offsets":[168,184]`, "owner"},
		{"a shape too big to multiply", `"shape":[3,8]`, `"shape":[4611686018427387904,8]`, "don't fit"},
	} {
		t.Run(c.name, func(t *testing.T) {
			changed := strings.Replace(header, c.old, c.new, 1)
			if c.name == "a missing key" {
				changed = strings.Replace(strings.Replace(changed, ",}", "}", 1), ",,", ",", 1)
			}
			if changed == header {
				t.Fatalf("nothing to change in %s", header)
			}
			_, err := ReadHead(file(changed, data))
			wantError(t, err, c.want)
		})
	}

	with := func(at int, bits uint32) []byte {
		out := bytes.Clone(data)
		binary.LittleEndian.PutUint32(out[at:], bits)
		return out
	}
	for _, c := range []struct {
		name string
		file []byte
		want string
	}{
		{"an owner over the last intent", file(header, with(168, 2)), "owner"},
		{"a negative owner", file(header, with(168, math.MaxUint32)), "owner"},
		{"a weight that isn't a number", file(header, with(0, math.Float32bits(float32(math.NaN())))), "coef"},
		{"an infinite bias", file(header, with(64, math.Float32bits(float32(math.Inf(1))))), "bias"},
		{"an infinite vector", file(header, with(72, math.Float32bits(float32(math.Inf(-1))))), "vectors"},
		{"tensors cut short", valid[:len(valid)-4], "tensors take"},
		{"bytes after the tensors", append(bytes.Clone(valid), 0, 0, 0, 0), "tensors take"},
		{"a header over 1 MB", file(header+strings.Repeat(" ", maxHeaderSize), data), "limit"},
		{"a header cut short", valid[:20], "inside the header"},
		{"no header", valid[:4], "too short"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := ReadHead(c.file)
			wantError(t, err, c.want)
		})
	}
}
