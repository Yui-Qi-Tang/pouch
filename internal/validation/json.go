package validation

import (
	"errors"

	"github.com/Yui-Qi-Tang/pouch/internal/strictjson"
)

// Decode applies the strict JSON rules of authority files to other schemas.
func Decode(raw []byte, dest any) error { return decode(raw, dest) }

// Strict JSON forbids null except the optional return certificate. All object
// keys are ASCII with exact casing; aliases, duplicates and unknown fields fail.
var strictRules = strictjson.Rules{MaxBytes: MaxBytes, MaxDepth: 32, FoldKeys: true, ASCIIKeys: true, ObjectRoot: true, AllowNull: func(key string) bool { return key == "return" }}

func decode(raw []byte, dest any) error {
	err := strictjson.Decode(raw, dest, strictRules)
	var e *strictjson.Error
	if !errors.As(err, &e) {
		return err
	}
	return reject(JSONCode(e.Kind))
}

// JSONCode is the rejection code for a strict JSON failure, such as
// JSON_DUPLICATE. Candidate inputs report the same codes.
func JSONCode(k strictjson.Kind) string {
	switch k {
	case strictjson.KindBound:
		return "JSON_BOUND_OR_UTF8"
	case strictjson.KindDepth:
		return "JSON_DEPTH"
	case strictjson.KindNull:
		return "JSON_NULL"
	case strictjson.KindObjectRequired:
		return "JSON_OBJECT_REQUIRED"
	case strictjson.KindKey:
		return "JSON_KEY"
	case strictjson.KindDuplicate:
		return "JSON_DUPLICATE"
	case strictjson.KindTrailing:
		return "JSON_TRAILING"
	case strictjson.KindFieldsOrTypes:
		return "JSON_FIELDS_OR_TYPES"
	}
	return "JSON_SCHEMA"
}
