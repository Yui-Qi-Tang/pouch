// Package strictjson checks JSON documents before encoding/json reads them, so
// that a duplicate key, an alias or a trailing value cannot change what a
// document means. Each caller states its own Rules and maps a failure to its
// own error codes.
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"unicode/utf8"
)

// Rules says what a strict document may contain.
type Rules struct {
	// Largest accepted document, in bytes.
	MaxBytes int
	// Deepest accepted nesting; the root value is at depth 0.
	MaxDepth int
	// Compare object keys case-insensitively when looking for duplicates, so a
	// case alias of a key also fails.
	FoldKeys bool
	// Reject object keys that contain non-ASCII characters.
	ASCIIKeys bool
	// Require the root value to be an object.
	ObjectRoot bool
	// Reports whether a null may appear as the value of the named object key.
	// The key is empty for the root and for array elements. Nil rejects every
	// null.
	AllowNull func(key string) bool
}

// Kind names the rule a document broke.
type Kind string

const (
	// Too large, or not valid UTF-8.
	KindBound Kind = "bound"
	// Nested deeper than MaxDepth.
	KindDepth Kind = "depth"
	// Not well-formed JSON.
	KindSyntax Kind = "syntax"
	// A null where AllowNull does not permit one.
	KindNull Kind = "null"
	// The root is not an object although ObjectRoot requires one.
	KindObjectRequired Kind = "object required"
	// An object key with non-ASCII characters although ASCIIKeys forbids them.
	KindKey Kind = "key"
	// A repeated object key, or a case alias of one when FoldKeys is set.
	KindDuplicate Kind = "duplicate"
	// More than one value.
	KindTrailing Kind = "trailing"
	// The document does not decode into the destination, or names a field the
	// destination does not have.
	KindSchema Kind = "schema"
	// Decoding and encoding again does not give back the same document: a
	// missing field, a case alias of a field name, or a value of another type.
	KindFieldsOrTypes Kind = "fields or types"
)

// Error reports the rule a document broke.
type Error struct {
	Kind Kind
	// The offending key for KindKey and KindDuplicate.
	Key string
	// The underlying encoding/json error, when there is one.
	Err error
}

func (e *Error) Error() string {
	switch {
	case e.Key != "":
		return fmt.Sprintf("strict JSON: %s: %q", e.Kind, e.Key)
	case e.Err != nil:
		return fmt.Sprintf("strict JSON: %s: %v", e.Kind, e.Err)
	}
	return "strict JSON: " + string(e.Kind)
}

func (e *Error) Unwrap() error { return e.Err }

// Check requires raw to hold exactly one JSON value that follows r.
func Check(raw []byte, r Rules) error {
	if len(raw) > r.MaxBytes || !utf8.Valid(raw) {
		return &Error{Kind: KindBound}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := walk(d, r, 0, ""); err != nil {
		return err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return &Error{Kind: KindTrailing}
	}
	return nil
}

// Decode checks raw with Check, decodes it into dest without unknown fields,
// and requires dest to encode back to the same document.
func Decode(raw []byte, dest any, r Rules) error {
	if err := Check(raw, r); err != nil {
		return err
	}
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if err := strict.Decode(dest); err != nil {
		return &Error{Kind: KindSchema, Err: err}
	}
	original, err := generic(raw)
	if err != nil {
		return &Error{Kind: KindSchema, Err: err}
	}
	encoded, err := json.Marshal(dest)
	if err != nil {
		return &Error{Kind: KindSchema, Err: err}
	}
	normalized, err := generic(encoded)
	if err != nil {
		return &Error{Kind: KindSchema, Err: err}
	}
	if !reflect.DeepEqual(original, normalized) {
		return &Error{Kind: KindFieldsOrTypes}
	}
	return nil
}

func generic(raw []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err
}

// walk reads one value at the given depth; key names the object field that
// holds it.
func walk(d *json.Decoder, r Rules, depth int, key string) error {
	if depth > r.MaxDepth {
		return &Error{Kind: KindDepth}
	}
	token, err := d.Token()
	if err != nil {
		return &Error{Kind: KindSyntax, Err: err}
	}
	if token == nil && (r.AllowNull == nil || !r.AllowNull(key)) {
		return &Error{Kind: KindNull}
	}
	delim, container := token.(json.Delim)
	if depth == 0 && r.ObjectRoot && (!container || delim != '{') {
		return &Error{Kind: KindObjectRequired}
	}
	if !container {
		return nil
	}
	seen := map[string]bool{}
	for d.More() {
		child := ""
		if delim == '{' {
			token, err := d.Token()
			if err != nil {
				return &Error{Kind: KindSyntax, Err: err}
			}
			name, ok := token.(string)
			if !ok {
				return &Error{Kind: KindSyntax, Err: errors.New("object key is not a string")}
			}
			if r.ASCIIKeys && !isASCII(name) {
				return &Error{Kind: KindKey, Key: name}
			}
			folded := name
			if r.FoldKeys {
				folded = strings.ToLower(name)
			}
			if seen[folded] {
				return &Error{Kind: KindDuplicate, Key: name}
			}
			seen[folded] = true
			child = name
		}
		if err := walk(d, r, depth+1, child); err != nil {
			return err
		}
	}
	if _, err := d.Token(); err != nil {
		return &Error{Kind: KindSyntax, Err: err}
	}
	return nil
}

func isASCII(s string) bool {
	for _, c := range s {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
