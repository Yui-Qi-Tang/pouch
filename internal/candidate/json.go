package candidate

import (
	"errors"

	"github.com/Yui-Qi-Tang/pouch/internal/strictjson"
	"github.com/Yui-Qi-Tang/pouch/internal/validation"
)

// Candidate input forbids null, duplicate exact keys and missing fields.
// Opaque map keys (test IDs, paths) retain case. Struct aliases are rejected
// by the structural roundtrip, without merging distinct map identities.
var strictRules = strictjson.Rules{MaxBytes: validation.MaxBytes, MaxDepth: 32, ObjectRoot: true}

func decode(raw []byte, dest any) error {
	err := strictjson.Decode(raw, dest, strictRules)
	var e *strictjson.Error
	if !errors.As(err, &e) {
		return err
	}
	return errors.New(validation.JSONCode(e.Kind))
}
