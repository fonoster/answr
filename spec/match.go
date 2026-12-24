package spec

// OffMap is the reserved intent of a sentence that nothing else fits.
const OffMap = "off_map"

// MatchModel names the model that turns sentences into vectors, and how sentences are prepared for it. A classifier only
// runs on a model where all of it is equal.
type MatchModel struct {
	ID         string `json:"id"`        // with the exact revision
	Digest     string `json:"digest"`    // of the ONNX file
	Tokenizer  string `json:"tokenizer"` // the digest of its tokenizer
	Dimensions int    `json:"dimensions"`
	MaxTokens  int    `json:"maxTokens"`
	Pooling    string `json:"pooling"`
	Cleaning   string `json:"cleaning"`
}
