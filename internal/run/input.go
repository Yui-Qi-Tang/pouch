// Package run coordinates input binding, search, independent validation and artifacts.
package run

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Yui-Qi-Tang/pouch/internal/strictjson"
	"github.com/Yui-Qi-Tang/pouch/internal/validation"
)

// Source identifies exact source bytes within a portable bundle.
type Source struct {
	ID     string `json:"id"`
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
}

// SourceManifest binds explicit source files to a caller-selected authority.
type SourceManifest struct {
	SchemaVersion   string   `json:"schema_version"`
	AuthoritySHA256 string   `json:"authority_sha256"`
	RequestID       string   `json:"request_id"`
	Sources         []Source `json:"sources"`
}

// Inputs owns the validated authority and exact source material.
type Inputs struct {
	Authority    *validation.Authority
	AuthorityRaw []byte
	Sources      SourceManifest
	Content      map[string][]byte
}

// ReadInputs requires the caller's digest and request ID independently of the manifest.
func ReadInputs(authorityFile, expectedSHA, requestID, sourceManifest string) (Inputs, error) {
	var in Inputs
	raw, err := readFile(authorityFile, validation.MaxBytes)
	if err != nil {
		return in, err
	}
	a, err := validation.NewAuthority(raw, expectedSHA)
	if err != nil {
		return in, err
	}
	if a.Contract().RequestID != requestID {
		return in, errors.New("caller request mismatch")
	}
	m, contents, err := ReadSources(a.Contract().SourceBinding, expectedSHA, requestID, sourceManifest)
	if err != nil {
		return in, err
	}
	in = Inputs{Authority: a, AuthorityRaw: raw, Sources: m, Content: contents}
	return in, nil
}

// ReadSources checks a source manifest against the digests an authority binds.
func ReadSources(binding map[string]string, expectedSHA, requestID, sourceManifest string) (SourceManifest, map[string][]byte, error) {
	var m SourceManifest
	mraw, err := readFile(sourceManifest, validation.MaxBytes)
	if err != nil {
		return m, nil, err
	}
	if err := decodeExact(mraw, &m); err != nil {
		return m, nil, fmt.Errorf("source manifest: %w", err)
	}
	if m.SchemaVersion != "pouch-sources/v1" || m.AuthoritySHA256 != expectedSHA || m.RequestID != requestID || len(m.Sources) != len(binding) {
		return m, nil, errors.New("source manifest binding mismatch")
	}
	root, err := os.OpenRoot(filepath.Dir(sourceManifest))
	if err != nil {
		return m, nil, err
	}
	defer root.Close()
	contents := map[string][]byte{}
	for _, s := range m.Sources {
		expected, ok := binding[s.ID]
		if !ok || expected != s.SHA256 || contents[s.ID] != nil {
			return m, nil, errors.New("source identity or digest mismatch")
		}
		if !filepath.IsLocal(s.File) || strings.Contains(s.File, "\\") {
			return m, nil, errors.New("source file must be a confined relative path")
		}
		f, err := root.Open(s.File)
		if err != nil {
			return m, nil, err
		}
		content, readErr := io.ReadAll(io.LimitReader(f, validation.MaxBytes+1))
		closeErr := f.Close()
		if readErr != nil {
			return m, nil, readErr
		}
		if closeErr != nil {
			return m, nil, closeErr
		}
		if len(content) > validation.MaxBytes || validation.Digest(content) != expected {
			return m, nil, errors.New("source bytes mismatch or bound exceeded")
		}
		contents[s.ID] = content
	}
	return m, contents, nil
}

func readFile(path string, limit int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, errors.New("input byte limit")
	}
	return b, nil
}

// decodeExact rejects duplicate/aliased members, missing fields and coercions.
// manifestRules reject duplicate and case-aliased keys, unknown and missing
// fields, and trailing data. Null values are allowed.
var manifestRules = strictjson.Rules{MaxBytes: validation.MaxBytes, MaxDepth: 32, FoldKeys: true, AllowNull: func(string) bool { return true }}

func decodeExact(raw []byte, dst any) error {
	err := strictjson.Decode(raw, dst, manifestRules)
	var e *strictjson.Error
	if !errors.As(err, &e) {
		return err
	}
	switch e.Kind {
	case strictjson.KindBound:
		return errors.New("json bound or utf8")
	case strictjson.KindDepth:
		return errors.New("json depth")
	case strictjson.KindDuplicate:
		return errors.New("duplicate json key")
	case strictjson.KindTrailing:
		return errors.New("json trailing data")
	case strictjson.KindFieldsOrTypes:
		return errors.New("json fields or types mismatch")
	}
	if e.Err != nil {
		return e.Err
	}
	return e
}
