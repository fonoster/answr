package spec

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
)

// Ordered is a JSON object that keeps the order of its keys. The outcomes of a tool need it: the first `when` that
// matches wins.
type Ordered[T any] []Entry[T]

// Entry is one key of an Ordered object.
type Entry[T any] struct {
	Name  string
	Value T
}

// Get finds a key.
func (o Ordered[T]) Get(name string) (T, bool) {
	for _, e := range o {
		if e.Name == name {
			return e.Value, true
		}
	}
	var zero T
	return zero, false
}

// MarshalJSONTo writes the object with its keys in order.
func (o Ordered[T]) MarshalJSONTo(enc *jsontext.Encoder) error {
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for _, e := range o {
		if err := enc.WriteToken(jsontext.String(e.Name)); err != nil {
			return err
		}
		if err := json.MarshalEncode(enc, e.Value); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndObject)
}

// UnmarshalJSONFrom reads an object and keeps the order of its keys.
func (o *Ordered[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if k := dec.PeekKind(); k != '{' {
		return &json.SemanticError{JSONKind: k}
	}
	if _, err := dec.ReadToken(); err != nil {
		return err
	}
	*o = Ordered[T]{}
	for dec.PeekKind() != '}' {
		var e Entry[T]
		if err := json.UnmarshalDecode(dec, &e.Name); err != nil {
			return err
		}
		if err := json.UnmarshalDecode(dec, &e.Value); err != nil {
			return err
		}
		*o = append(*o, e)
	}
	_, err := dec.ReadToken()
	return err
}
