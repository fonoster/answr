package nlu

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/fonoster/answr/spec"
)

const (
	headFormat    = "answr-head-1"
	maxHeaderSize = 1 << 20
)

// Head is nlu/head.safetensors: a trained classifier, with its thresholds and the vectors it was trained on.
type Head struct {
	model         spec.MatchModel
	words         int       // how many features come from the spelling. 0 is a head from before there were any
	intents       []string  // sorted
	coef          []float32 // a row of model.Dimensions and words for each intent
	bias          []float32
	vectors       []float32 // a row of model.Dimensions for each training phrasing
	owner         []int32   // the intent of each vector, by position
	alone         []float32 // a row of model.Dimensions for each phrasing that only names an intent
	aloneOwner    []int32   // the intent of each of those
	minConfidence float64
	minSimilarity float64
	vocabulary    map[string][]int32 // the intents that have a word in their phrasings, by position. Nil for a head from before it was kept
}

type header struct {
	Metadata metadata `json:"__metadata__"`
	Coef     tensor   `json:"coef"`
	Bias     tensor   `json:"bias"`
	Vectors  tensor   `json:"vectors"`
	Owner    tensor   `json:"owner"`

	// Only when there are any.
	Alone      *tensor `json:"alone,omitzero"`
	AloneOwner *tensor `json:"aloneOwner,omitzero"`
}

// metadata has only strings, because safetensors allows nothing else.
type metadata struct {
	Format        string `json:"format"`
	Intents       string `json:"intents"`
	Model         string `json:"model"`
	MinConfidence string `json:"minConfidence"`
	MinSimilarity string `json:"minSimilarity"`
	Words         string `json:"words,omitzero"`
	Vocabulary    string `json:"vocabulary,omitzero"`
}

type tensor struct {
	Type    string `json:"dtype"`
	Shape   []int  `json:"shape"`
	Offsets [2]int `json:"data_offsets"`
}

// layout is how Bytes writes the tensors: these types and shapes, in this order, with no gaps.
func layout(intents, dimensions, words, vectors, alone int) (head header) {
	end := 0
	next := func(dtype string, shape ...int) tensor {
		size := 4
		for _, n := range shape {
			size *= n
		}
		t := tensor{dtype, shape, [2]int{end, end + size}}
		end += size
		return t
	}
	head.Coef = next("F32", intents, dimensions+words)
	head.Bias = next("F32", intents)
	head.Vectors = next("F32", vectors, dimensions)
	head.Owner = next("I32", vectors)
	if alone > 0 {
		vecs, owner := next("F32", alone, dimensions), next("I32", alone)
		head.Alone, head.AloneOwner = &vecs, &owner
	}
	return head
}

// Bytes writes the head. The same head always has the same bytes.
func (h *Head) Bytes() ([]byte, error) {
	intents, err := json.Marshal(h.intents)
	if err != nil {
		return nil, fmt.Errorf("writing the intents: %w", err)
	}
	model, err := json.Marshal(h.model)
	if err != nil {
		return nil, fmt.Errorf("writing the model: %w", err)
	}
	head := layout(len(h.intents), h.model.Dimensions, h.words, len(h.owner), len(h.aloneOwner))
	head.Metadata = metadata{
		Format:        headFormat,
		Intents:       string(intents),
		Model:         string(model),
		MinConfidence: formatThreshold(h.minConfidence),
		MinSimilarity: formatThreshold(h.minSimilarity),
	}
	if h.words > 0 {
		head.Metadata.Words = strconv.Itoa(h.words)
	}
	if h.vocabulary != nil {
		vocabulary, err := json.Marshal(h.vocabulary, json.Deterministic(true))
		if err != nil {
			return nil, fmt.Errorf("writing the vocabulary: %w", err)
		}
		head.Metadata.Vocabulary = string(vocabulary)
	}
	text, err := json.Marshal(head)
	if err != nil {
		return nil, fmt.Errorf("writing the header: %w", err)
	}
	text = append(text, bytes.Repeat([]byte(" "), -len(text)&7)...)
	if len(text) > maxHeaderSize {
		return nil, fmt.Errorf("the header has %d bytes, and the limit is %d", len(text), maxHeaderSize)
	}
	out := binary.LittleEndian.AppendUint64(nil, uint64(len(text)))
	out = append(out, text...)
	floats := func(values []float32) {
		for _, v := range values {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
		}
	}
	owners := func(values []int32) {
		for _, v := range values {
			out = binary.LittleEndian.AppendUint32(out, uint32(v))
		}
	}
	floats(h.coef)
	floats(h.bias)
	floats(h.vectors)
	owners(h.owner)
	floats(h.alone)
	owners(h.aloneOwner)
	return out, nil
}

// formatThreshold writes two decimals, or more when the number has more.
func formatThreshold(v float64) string {
	short := strconv.FormatFloat(v, 'f', -1, 64)
	if two := strconv.FormatFloat(v, 'f', 2, 64); len(two) > len(short) {
		return two
	}
	return short
}

// ReadHead reads and checks a head.
func ReadHead(data []byte) (*Head, error) {
	h, err := readHead(data)
	if err != nil {
		return nil, fmt.Errorf("reading the classifier: %w", err)
	}
	return h, nil
}

func readHead(data []byte) (*Head, error) {
	if len(data) < 8 {
		return nil, errors.New("the file is too short")
	}
	size, data := binary.LittleEndian.Uint64(data), data[8:]
	if size > maxHeaderSize {
		return nil, fmt.Errorf("the header has %d bytes, and the limit is %d", size, maxHeaderSize)
	}
	if size > uint64(len(data)) {
		return nil, errors.New("the file ends inside the header")
	}
	var head header
	if err := json.Unmarshal(data[:size], &head, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("the header: %w", err)
	}
	data = data[size:]

	h, err := head.Metadata.read()
	if err != nil {
		return nil, err
	}
	if err := head.checkTensors(len(h.intents), h.model.Dimensions, h.words, len(data)); err != nil {
		return nil, err
	}
	floats := []struct {
		name string
		at   tensor
		to   *[]float32
	}{{"coef", head.Coef, &h.coef}, {"bias", head.Bias, &h.bias}, {"vectors", head.Vectors, &h.vectors}}
	owners := []struct {
		name string
		at   tensor
		to   *[]int32
	}{{"owner", head.Owner, &h.owner}}
	if head.Alone != nil {
		floats = append(floats, floats[0])
		floats[3].name, floats[3].at, floats[3].to = "alone", *head.Alone, &h.alone
		owners = append(owners, owners[0])
		owners[1].name, owners[1].at, owners[1].to = "aloneOwner", *head.AloneOwner, &h.aloneOwner
	}
	for _, t := range floats {
		for b := range slices.Chunk(data[t.at.Offsets[0]:t.at.Offsets[1]], 4) {
			v := math.Float32frombits(binary.LittleEndian.Uint32(b))
			if f := float64(v); math.IsNaN(f) || math.IsInf(f, 0) {
				return nil, fmt.Errorf("%s has a number that isn't finite", t.name)
			}
			*t.to = append(*t.to, v)
		}
	}
	for _, t := range owners {
		for b := range slices.Chunk(data[t.at.Offsets[0]:t.at.Offsets[1]], 4) {
			v := int32(binary.LittleEndian.Uint32(b))
			if v < 0 || int(v) >= len(h.intents) {
				return nil, fmt.Errorf("%s %d is not one of the %d intents", t.name, v, len(h.intents))
			}
			*t.to = append(*t.to, v)
		}
	}
	return h, nil
}

func (m metadata) read() (*Head, error) {
	for _, field := range []struct{ name, value string }{
		{"format", m.Format}, {"intents", m.Intents}, {"model", m.Model},
		{"minConfidence", m.MinConfidence}, {"minSimilarity", m.MinSimilarity},
	} {
		if field.value == "" {
			return nil, fmt.Errorf("__metadata__ has no %s", field.name)
		}
	}
	if m.Format != headFormat {
		return nil, fmt.Errorf("unknown format %q", m.Format)
	}
	h := new(Head)
	if m.Words != "" {
		n, err := strconv.Atoi(m.Words)
		if err != nil || n < 1 || n > maxWordFeatures || strconv.Itoa(n) != m.Words {
			return nil, fmt.Errorf("words is %q, not a number from 1 to %d", m.Words, maxWordFeatures)
		}
		h.words = n
	}
	if err := json.Unmarshal([]byte(m.Intents), &h.intents); err != nil {
		return nil, fmt.Errorf("intents: %w", err)
	}
	if len(h.intents) == 0 {
		return nil, errors.New("there are no intents")
	}
	for i, intent := range h.intents[1:] {
		if before := h.intents[i]; strings.Compare(before, intent) >= 0 {
			return nil, fmt.Errorf("intents are not sorted, or repeated: %q comes after %q", intent, before)
		}
	}
	if m.Vocabulary != "" {
		if err := json.Unmarshal([]byte(m.Vocabulary), &h.vocabulary); err != nil {
			return nil, fmt.Errorf("vocabulary: %w", err)
		}
		for word, owners := range h.vocabulary {
			if slices.ContainsFunc(owners, func(i int32) bool { return i < 0 || int(i) >= len(h.intents) }) {
				return nil, fmt.Errorf("vocabulary: %q has an intent that is not one of the %d", word, len(h.intents))
			}
		}
	}
	if err := json.Unmarshal([]byte(m.Model), &h.model, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("model: %w", err)
	}
	for _, field := range []struct {
		name, value string
		to          *float64
	}{{"minConfidence", m.MinConfidence, &h.minConfidence}, {"minSimilarity", m.MinSimilarity, &h.minSimilarity}} {
		// JSON has no NaN, infinity or hexadecimal numbers, which strconv would take.
		if err := json.Unmarshal([]byte(field.value), field.to); err != nil || field.value == "null" ||
			*field.to < 0 || *field.to > 1 {
			return nil, fmt.Errorf("%s is %q, not a number from 0 to 1", field.name, field.value)
		}
	}
	return h, nil
}

func (head header) checkTensors(intents, dimensions, words, size int) error {
	vectors := 0
	if len(head.Vectors.Shape) > 0 {
		vectors = head.Vectors.Shape[0]
	}
	// Each one takes at least 4 bytes. Checked first, so that the sizes can't overflow.
	if dimensions < 1 || dimensions > size/4 || vectors < 1 || vectors > size/4 {
		return fmt.Errorf("%d vectors of %d dimensions don't fit in %d bytes", vectors, dimensions, size)
	}
	alone := 0
	if (head.Alone == nil) != (head.AloneOwner == nil) {
		return errors.New("alone and aloneOwner need each other")
	}
	if head.Alone != nil {
		if len(head.Alone.Shape) > 0 {
			alone = head.Alone.Shape[0]
		}
		if alone < 1 || alone > size/4 {
			return fmt.Errorf("%d vectors of alone don't fit in %d bytes", alone, size)
		}
	}
	want := layout(intents, dimensions, words, vectors, alone)
	type entry struct {
		name      string
		got, want tensor
	}
	tensors := []entry{{"coef", head.Coef, want.Coef}, {"bias", head.Bias, want.Bias},
		{"vectors", head.Vectors, want.Vectors}, {"owner", head.Owner, want.Owner}}
	if alone > 0 {
		tensors = append(tensors, entry{"alone", *head.Alone, *want.Alone}, entry{"aloneOwner", *head.AloneOwner, *want.AloneOwner})
	}
	for _, t := range tensors {
		if t.got.Type != t.want.Type || !slices.Equal(t.got.Shape, t.want.Shape) {
			return fmt.Errorf("tensor %s is %s %v, not %s %v", t.name, t.got.Type, t.got.Shape, t.want.Type, t.want.Shape)
		}
	}
	// Other writers choose their own order.
	slices.SortFunc(tensors, func(a, b entry) int { return cmp.Compare(a.got.Offsets[0], b.got.Offsets[0]) })
	end := 0
	for _, t := range tensors {
		want := [2]int{end, end + t.want.Offsets[1] - t.want.Offsets[0]}
		if t.got.Offsets != want {
			return fmt.Errorf("tensor %s is at %v, not %v, which leaves a gap or an overlap", t.name, t.got.Offsets, want)
		}
		end = want[1]
	}
	if end != size {
		return fmt.Errorf("the tensors take %d bytes, and the file has %d", end, size)
	}
	return nil
}
