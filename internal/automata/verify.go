package automata

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/Yui-Qi-Tang/calx/automaton"
	"github.com/Yui-Qi-Tang/pouch/internal/strictjson"
	"github.com/Yui-Qi-Tang/pouch/internal/validation"
)

// ReceiptVersion identifies the verification receipt schema.
const ReceiptVersion = "pouch-automaton-receipt/v1"

// SATProofsNotRetained is a diagnostic that solve-automaton adds after
// certification, when it deleted the unchecked proofs of SAT answers.
const SATProofsNotRetained = "SAT_PROOFS_NOT_RETAINED"

// MaxBundleBytes is the largest bundle Verify accepts.
const MaxBundleBytes = 64 << 20

// bundleRules reject a duplicate or case-aliased key, which encoding/json would
// resolve silently, so the verified bundle reads the same to every parser. A
// bundle has no map fields, so every key names a struct field.
var bundleRules = strictjson.Rules{MaxBytes: MaxBundleBytes, MaxDepth: 32, FoldKeys: true, ObjectRoot: true, AllowNull: func(string) bool { return true }}

// Receipt is a conditional model conclusion. It never authorizes admission or
// execution, and it does not recheck the saved CNF, assignments or proofs.
type Receipt struct {
	SchemaVersion   string `json:"schema_version"`
	RequestID       string `json:"request_id"`
	AuthoritySHA256 string `json:"authority_sha256"`
	BundleSHA256    string `json:"bundle_sha256"`
	Status          Status `json:"status"`
	Complete        bool   `json:"complete"`
	// Nil when there is no forward run.
	ForwardCost    *int           `json:"forward_cost"`
	RecoveryStatus RecoveryStatus `json:"recovery_status"`
	ReturnSteps    *int           `json:"return_steps"`
	Reason         Reason         `json:"reason,omitempty"`
	// True when walking the only run confirmed the length claims. False for a
	// system with choices, and when an early stop left no such claim.
	WalkChecked bool `json:"walk_checked"`
}

// Verify recomputes a saved bundle from the caller's authority and rejects it
// unless every conclusion matches. expected is the caller's authority digest, so
// a bundle cannot choose what it is checked against.
func Verify(ctx context.Context, a *Authority, expected, requestID string, raw []byte) (Receipt, error) {
	if err := strictjson.Check(raw, bundleRules); err != nil {
		return Receipt{}, reject("BUNDLE_SCHEMA")
	}
	var saved Bundle
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&saved); err != nil {
		return Receipt{}, reject("BUNDLE_SCHEMA")
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return Receipt{}, reject("BUNDLE_SCHEMA")
	}
	if saved.SchemaVersion != BundleVersion {
		return Receipt{}, reject("BUNDLE_SCHEMA")
	}
	if a.RequestID() != requestID || saved.RequestID != requestID || saved.AuthoritySHA256 != expected || saved.Sources.AuthoritySHA256 != expected || saved.Sources.RequestID != requestID {
		return Receipt{}, reject("BUNDLE_BINDING")
	}
	if saved.Search.Policy != "shortest-run/"+automaton.Profile || saved.Search.Options.MaxOrbitSteps < 1 {
		return Receipt{}, reject("BUNDLE_SEARCH")
	}
	recomputed, err := Certify(ctx, a, expected, saved.Sources, saved.Search)
	var rejection *validation.Rejection
	if recomputed.Status == StatusRejected || errors.As(err, &rejection) {
		return Receipt{}, reject("BUNDLE_CLAIM_REJECTED")
	}
	if err != nil {
		return Receipt{}, err
	}
	recomputed.ProjectVersion = saved.ProjectVersion
	// No conclusion depends on whether those proofs were kept, and Verify never
	// opens them, so it repeats the note instead of checking it.
	if n := len(saved.Diagnostics); n > 0 && saved.Diagnostics[n-1] == SATProofsNotRetained {
		recomputed.Diagnostics = append(recomputed.Diagnostics, SATProofsNotRetained)
	}
	want, err := json.Marshal(recomputed)
	if err != nil {
		return Receipt{}, err
	}
	got, err := json.Marshal(saved)
	if err != nil {
		return Receipt{}, err
	}
	if !bytes.Equal(want, got) {
		return Receipt{}, reject("BUNDLE_CLAIM_MISMATCH")
	}
	receipt := Receipt{SchemaVersion: ReceiptVersion, RequestID: requestID, AuthoritySHA256: expected, BundleSHA256: validation.Digest(raw), Status: saved.Status, Complete: saved.Complete, RecoveryStatus: saved.RecoveryStatus, ReturnSteps: saved.ReturnSteps, Reason: saved.Reason, WalkChecked: saved.Search.Deterministic && saved.Status != StatusInconclusive}
	if saved.Search.Forward != nil {
		cost := len(saved.Search.Forward.Choices)
		receipt.ForwardCost = &cost
	}
	return receipt, nil
}
