package strictjson

import (
	"errors"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	base := Rules{MaxBytes: 1 << 10, MaxDepth: 2}
	strict := Rules{MaxBytes: 1 << 10, MaxDepth: 2, FoldKeys: true, ASCIIKeys: true, ObjectRoot: true, AllowNull: func(key string) bool { return key == "return" }}
	for _, c := range []struct {
		name  string
		raw   string
		rules Rules
		want  Kind // empty means accepted
	}{
		{"object", `{"a":1,"b":[1,2]}`, strict, ""},
		{"too large", strings.Repeat(" ", 1025) + `{}`, base, KindBound},
		{"invalid utf-8", "{\"a\":\"\xff\"}", base, KindBound},
		{"depth at limit", `{"a":{"b":1}}`, base, ""},
		{"too deep", `{"a":{"b":{"c":1}}}`, base, KindDepth},
		{"syntax", `{"a":}`, base, KindSyntax},
		{"null rejected", `{"a":null}`, base, KindNull},
		{"null allowed for its key", `{"return":null}`, strict, ""},
		{"null in array under allowed key", `{"return":[null]}`, strict, KindNull},
		{"null root before object check", `null`, strict, KindNull},
		{"array root", `[1]`, strict, KindObjectRequired},
		{"scalar root", `1`, strict, KindObjectRequired},
		{"scalar root allowed", `1`, base, ""},
		{"non-ascii key", `{"é":1}`, strict, KindKey},
		{"non-ascii key allowed", `{"é":1}`, base, ""},
		{"exact duplicate", `{"a":1,"a":2}`, base, KindDuplicate},
		{"case alias without folding", `{"a":1,"A":2}`, base, ""},
		{"case alias with folding", `{"a":1,"A":2}`, strict, KindDuplicate},
		{"same key in sibling objects", `{"x":{"a":1},"y":{"a":2}}`, strict, ""},
		{"trailing value", `{} {}`, base, KindTrailing},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := Check([]byte(c.raw), c.rules)
			var e *Error
			switch {
			case c.want == "" && err != nil:
				t.Fatalf("rejected: %v", err)
			case c.want != "" && (!errors.As(err, &e) || e.Kind != c.want):
				t.Fatalf("got %v, want kind %q", err, c.want)
			}
		})
	}
}

func TestDuplicateNamesTheKey(t *testing.T) {
	var e *Error
	err := Check([]byte(`{"name":1,"Name":2}`), Rules{MaxBytes: 64, MaxDepth: 1, FoldKeys: true})
	if !errors.As(err, &e) || e.Key != "Name" {
		t.Fatalf("got %v", err)
	}
}

func TestDecode(t *testing.T) {
	type doc struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	rules := Rules{MaxBytes: 1 << 10, MaxDepth: 4, FoldKeys: true, ObjectRoot: true}
	for _, c := range []struct {
		name string
		raw  string
		want Kind
	}{
		{"exact", `{"name":"x","count":1}`, ""},
		{"unknown field", `{"name":"x","count":1,"extra":true}`, KindSchema},
		{"wrong type", `{"name":"x","count":"1"}`, KindSchema},
		{"missing field", `{"name":"x"}`, KindFieldsOrTypes},
		{"case alias of a field", `{"Name":"x","count":1}`, KindFieldsOrTypes},
		{"float for an int", `{"name":"x","count":1.0}`, KindSchema},
		{"check runs first", `{"name":"x","name":"y","count":1}`, KindDuplicate},
	} {
		t.Run(c.name, func(t *testing.T) {
			var d doc
			err := Decode([]byte(c.raw), &d, rules)
			var e *Error
			switch {
			case c.want == "" && err != nil:
				t.Fatalf("rejected: %v", err)
			case c.want != "" && (!errors.As(err, &e) || e.Kind != c.want):
				t.Fatalf("got %v, want kind %q", err, c.want)
			}
		})
	}
}
