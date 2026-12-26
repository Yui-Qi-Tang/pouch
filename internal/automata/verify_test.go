package automata

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Yui-Qi-Tang/calx/automaton"
	"github.com/Yui-Qi-Tang/calx/lga"
	"github.com/Yui-Qi-Tang/pouch/internal/planning"
	"github.com/Yui-Qi-Tang/pouch/internal/run"
	"github.com/Yui-Qi-Tang/pouch/internal/validation"
)

// savedBundle runs the whole pipeline and returns the bytes solve-automaton saves.
func savedBundle(t *testing.T, a *Authority, digest string, opts ...Option) []byte {
	t.Helper()
	result, err := Search(context.Background(), a, truthSolver{}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	sources := run.SourceManifest{SchemaVersion: "pouch-sources/v1", AuthoritySHA256: digest, RequestID: a.RequestID(), Sources: []run.Source{}}
	bundle, err := Certify(context.Background(), a, digest, sources, result)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func deterministicCase(t *testing.T) (*Authority, string) {
	t.Helper()
	h := lga.HPP{Width: 2, Height: 2}
	start := longCycleStart(t, h)
	goal, err := h.Run(start, 2)
	if err != nil {
		t.Fatal(err)
	}
	s := testSpec(Lattice{Rule: "hpp", Width: 2, Height: 2, Walls: []int{}}, start)
	s.Goal, s.ForwardLimit, s.ReturnLimit = exactGoal(goal), 12, 12
	raw, a := prepare(t, s)
	return a, validation.Digest(raw)
}

func choiceCase(t *testing.T) (*Authority, string, automaton.State) {
	t.Helper()
	f := lga.FHP{Width: 2, Height: 2}
	start := make(automaton.State, 24)
	start[lga.HexE], start[lga.HexW+6] = true, true
	end, err := f.Run(start, 1, func(_, _ int) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	s := testSpec(Lattice{Rule: "fhp", Width: 2, Height: 2, Walls: []int{}}, start)
	s.Goal, s.ForwardLimit, s.ReturnLimit = exactGoal(end), 3, 3
	raw, a := prepare(t, s)
	return a, validation.Digest(raw), end
}

func TestVerifyAcceptsSavedBundles(t *testing.T) {
	a, digest := deterministicCase(t)
	raw := savedBundle(t, a, digest)
	receipt, err := Verify(context.Background(), a, digest, a.RequestID(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.BundleSHA256 != validation.Digest(raw) || receipt.ForwardCost == nil || *receipt.ForwardCost != 2 || receipt.ReturnSteps == nil || *receipt.ReturnSteps != 10 || !receipt.WalkChecked || !receipt.Complete || receipt.RecoveryStatus != RecoveryReturnVerified {
		t.Fatalf("%+v", receipt)
	}
	a, digest, _ = choiceCase(t)
	receipt, err = Verify(context.Background(), a, digest, a.RequestID(), savedBundle(t, a, digest))
	if err != nil {
		t.Fatal(err)
	}
	if receipt.WalkChecked {
		t.Fatalf("%+v", receipt)
	}
}

func TestVerifySettlesNoReturn(t *testing.T) {
	raw := merge("01", "01", "03", 3, 3)
	digest := validation.Digest(raw)
	a, err := NewAuthority(raw, digest)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := Verify(context.Background(), a, digest, "merge", savedBundle(t, a, digest))
	if err != nil {
		t.Fatal(err)
	}
	if receipt.RecoveryStatus != RecoveryNoReturnInModel || !receipt.Complete {
		t.Fatalf("%+v", receipt)
	}
}

func tamper(t *testing.T, raw []byte, change func(*Bundle)) []byte {
	t.Helper()
	var b Bundle
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	change(&b)
	changed, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func TestVerifyRejectsTamperedBundles(t *testing.T) {
	a, digest := deterministicCase(t)
	raw := savedBundle(t, a, digest)
	longer := 3
	cases := map[string]struct {
		change func(*Bundle)
		code   string
	}{
		"status":         {func(b *Bundle) { b.Status = StatusNoPathInModel }, "BUNDLE_CLAIM_MISMATCH"},
		"complete":       {func(b *Bundle) { b.Complete = false }, "BUNDLE_CLAIM_MISMATCH"},
		"recovery":       {func(b *Bundle) { b.RecoveryStatus = RecoveryNoReturnInModel }, "BUNDLE_CLAIM_MISMATCH"},
		"return steps":   {func(b *Bundle) { b.ReturnSteps = &longer }, "BUNDLE_CLAIM_MISMATCH"},
		"reason":         {func(b *Bundle) { b.Reason = ReasonOrbitNotClosed }, "BUNDLE_CLAIM_MISMATCH"},
		"observed fact":  {func(b *Bundle) { b.ObservedFact = true }, "BUNDLE_CLAIM_MISMATCH"},
		"bits":           {func(b *Bundle) { b.Bits = 1 }, "BUNDLE_CLAIM_MISMATCH"},
		"display":        {func(b *Bundle) { b.Display.Columns = 4 }, "BUNDLE_CLAIM_MISMATCH"},
		"diagnostics":    {func(b *Bundle) { b.Diagnostics = []string{"NOTE"} }, "BUNDLE_CLAIM_MISMATCH"},
		"forward state":  {func(b *Bundle) { b.Search.Forward.States[1] = strings.Repeat("0", 4) }, "BUNDLE_CLAIM_REJECTED"},
		"return state":   {func(b *Bundle) { b.Search.Return.Trace.States[1] = strings.Repeat("0", 4) }, "BUNDLE_CLAIM_REJECTED"},
		"query answer":   {func(b *Bundle) { b.Search.Queries[0].Status = planning.SolveSAT }, "BUNDLE_CLAIM_REJECTED"},
		"query verified": {func(b *Bundle) { b.Search.Queries[0].Verified = false }, "BUNDLE_CLAIM_REJECTED"},
		"query dropped":  {func(b *Bundle) { b.Search.Queries = b.Search.Queries[1:] }, "BUNDLE_CLAIM_REJECTED"},
		"forward limit":  {func(b *Bundle) { b.Search.ForwardLimit = 2 }, "BUNDLE_CLAIM_REJECTED"},
		"return limit":   {func(b *Bundle) { b.Search.ReturnLimit = 2 }, "BUNDLE_CLAIM_REJECTED"},
		"deterministic":  {func(b *Bundle) { b.Search.Deterministic = false }, "BUNDLE_CLAIM_REJECTED"},
		"policy":         {func(b *Bundle) { b.Search.Policy = "other" }, "BUNDLE_SEARCH"},
		"orbit budget":   {func(b *Bundle) { b.Search.Options.MaxOrbitSteps = 0 }, "BUNDLE_SEARCH"},
		"schema":         {func(b *Bundle) { b.SchemaVersion = "pouch-bundle/v1" }, "BUNDLE_SCHEMA"},
		"request":        {func(b *Bundle) { b.RequestID = "other" }, "BUNDLE_BINDING"},
		"digest":         {func(b *Bundle) { b.AuthoritySHA256 = strings.Repeat("0", 64) }, "BUNDLE_BINDING"},
		"source digest":  {func(b *Bundle) { b.Sources.AuthoritySHA256 = strings.Repeat("0", 64) }, "BUNDLE_BINDING"},
		"source request": {func(b *Bundle) { b.Sources.RequestID = "other" }, "BUNDLE_BINDING"},
	}
	for name, c := range cases {
		if _, err := Verify(context.Background(), a, digest, a.RequestID(), tamper(t, raw, c.change)); !isRejection(err, c.code) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := Verify(context.Background(), a, digest, "other", raw); !isRejection(err, "BUNDLE_BINDING") {
		t.Fatal(err)
	}
	if _, err := Verify(context.Background(), a, strings.Repeat("0", 64), a.RequestID(), raw); !isRejection(err, "BUNDLE_BINDING") {
		t.Fatal(err)
	}
	for name, changed := range map[string][]byte{
		"unknown field": bytes.Replace(raw, []byte(`"status"`), []byte(`"extra": 1, "status"`), 1),
		// The genuine value comes last, which encoding/json alone would keep.
		"duplicate key": bytes.Replace(raw, []byte(`"status"`), []byte(`"status": "NO_PATH_IN_MODEL", "status"`), 1),
		"case alias":    bytes.Replace(raw, []byte(`"status"`), []byte(`"Status": "NO_PATH_IN_MODEL", "status"`), 1),
		"trailing":      append(bytes.Clone(raw), []byte("{}")...),
		"not json":      []byte("<html>"),
	} {
		if _, err := Verify(context.Background(), a, digest, a.RequestID(), changed); !isRejection(err, "BUNDLE_SCHEMA") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// With choices no run can be walked. This run is genuine, replays and ends at the
// goal, so only the query ledger shows that it is not the shortest.
func TestVerifyRejectsLongerRunWithChoices(t *testing.T) {
	a, digest, _ := choiceCase(t)
	raw := savedBundle(t, a, digest)
	changed := tamper(t, raw, func(b *Bundle) {
		forward, back := b.Search.Forward, b.Search.Return.Trace
		if back == nil {
			t.Fatal("the case needs a return to build a longer run")
		}
		longer := Trace{States: append(append(append([]string{}, forward.States...), back.States[1:]...), forward.States[1:]...), Choices: append(append(append([]string{}, forward.Choices...), back.Choices...), forward.Choices...)}
		run, err := a.decodeTrace(longer)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.Replay(run); err != nil {
			t.Fatalf("the longer run must replay: %v", err)
		}
		b.Search.Forward = &longer
	})
	if _, err := Verify(context.Background(), a, digest, a.RequestID(), changed); !isRejection(err, "BUNDLE_CLAIM_REJECTED") {
		t.Fatal(err)
	}
}

// A consistent lie in both the run and the ledger still fails the walk, even when
// the bundle also asks for a walk too short to notice.
func TestWalkRejectsConsistentFalseExhaustion(t *testing.T) {
	a, digest := deterministicCase(t)
	raw := savedBundle(t, a, digest)
	exhausted := func(direction planning.Direction, limit int) []planning.Query {
		var queries []planning.Query
		for h := 0; h <= limit; h++ {
			queries = append(queries, planningQuery(direction, h))
		}
		return queries
	}
	forward := func(b *Bundle) {
		b.Search.Forward, b.Search.Return, b.Search.Status, b.Status = nil, nil, SearchNoPathWithinBound, StatusNoPathWithinBound
		b.Search.Queries = exhausted(planning.DirectionForward, b.Search.ForwardLimit)
		b.ForwardVerified, b.RecoveryStatus, b.ReturnSteps = false, RecoveryUnknown, nil
	}
	back := func(b *Bundle) {
		b.Search.Return = &Return{Status: ReturnNoneWithinBound, QueryIDs: []string{}}
		b.Search.Queries = append(b.Search.Queries[:len(b.Search.Forward.Choices)+1], exhausted(planning.DirectionReturn, b.Search.ReturnLimit)...)
		b.RecoveryStatus, b.ReturnSteps, b.Reason = RecoveryUnknown, nil, ReasonOrbitNotClosed
		b.Complete, b.Diagnostics = false, []string{"RUN_NOT_FULLY_VERIFIED"}
	}
	for name, change := range map[string]func(*Bundle){"forward": forward, "return": back} {
		for _, steps := range []int{1, 100000} {
			changed := tamper(t, raw, func(b *Bundle) {
				change(b)
				b.Search.Options.MaxOrbitSteps = steps
			})
			if _, err := Verify(context.Background(), a, digest, a.RequestID(), changed); !isRejection(err, "BUNDLE_CLAIM_REJECTED") {
				t.Errorf("%s with a walk of %d: %v", name, steps, err)
			}
		}
	}
}

// A walk budget below the limit has always left the weaker conclusion, so results
// saved with one must still verify.
func TestSmallWalkBudgetKeepsItsConclusion(t *testing.T) {
	// One cell goes 0, 1, 2, 1, 2 and so on. It closes after the budget but within the
	// limit, never holds 3 and never returns to 0.
	rule := Rule{Inputs: 2, Table: "d9"}
	for goal, want := range map[string]struct {
		status Status
		reason Reason
	}{"03": {StatusNoPathWithinBound, ""}, "01": {StatusFound, ReasonOrbitNotClosed}} {
		raw, err := json.Marshal(Contract{SchemaVersion: Version, RequestID: "loop", SourceBinding: map[string]string{"synthetic:rules": strings.Repeat("a", 64)}, Assumptions: map[string]string{}, Model: Model{Bits: 2, Rules: []Rule{rule}, Cells: []Cell{{Rule: 0, Inputs: []int{0, 1}}}}, Start: "00", Goal: Pattern{Mask: "03", Value: goal}, Baseline: "00", ForwardLimit: 4, ReturnLimit: 4})
		if err != nil {
			t.Fatal(err)
		}
		digest := validation.Digest(raw)
		a, err := NewAuthority(raw, digest)
		if err != nil {
			t.Fatal(err)
		}
		saved := savedBundle(t, a, digest, WithMaxOrbitSteps(1))
		receipt, err := Verify(context.Background(), a, digest, a.RequestID(), saved)
		if err != nil || receipt.Status != want.status || receipt.RecoveryStatus != RecoveryUnknown || receipt.Reason != want.reason {
			t.Errorf("goal %s: %+v %v", goal, receipt, err)
		}
	}
}

// Dropping the proofs of SAT answers is noted in the bundle, but changes nothing
// that verification concludes.
func TestVerifyAcceptsResultsWithoutSATProofs(t *testing.T) {
	a, digest := deterministicCase(t)
	raw := tamper(t, savedBundle(t, a, digest), func(b *Bundle) { b.Diagnostics = append(b.Diagnostics, "SAT_PROOFS_NOT_RETAINED") })
	if _, err := Verify(context.Background(), a, digest, a.RequestID(), raw); err != nil {
		t.Fatal(err)
	}
}

// Readers use the statuses and runs under search directly, so they must fit each
// other. The viewer, for one, replays any return run that is there.
func TestVerifyChecksTheSearchStatus(t *testing.T) {
	run, runDigest := deterministicCase(t)
	raw := merge("01", "01", "02", 3, 3)
	none, err := NewAuthority(raw, validation.Digest(raw))
	if err != nil {
		t.Fatal(err)
	}
	// open is what Certify concludes when a search stopped early.
	open := func(b *Bundle) { b.Complete, b.Diagnostics = false, []string{"RUN_NOT_FULLY_VERIFIED"} }
	openReturn := func(b *Bundle) {
		open(b)
		b.RecoveryStatus, b.ReturnSteps, b.Reason = RecoveryUnknown, nil, ReasonReturnSearchIncomplete
	}
	openForward := func(b *Bundle) {
		open(b)
		b.Status = StatusInconclusive
	}
	for name, change := range map[string]func(*Bundle){
		"no path beside a run":    func(b *Bundle) { b.Search.Status = SearchNoPathWithinBound },
		"finished, inconclusive":  func(b *Bundle) { b.Search.Status = SearchInconclusive },
		"finished, unknown word":  func(b *Bundle) { b.Search.Status = "OTHER" },
		"finished, forward open":  func(b *Bundle) { b.Search.ForwardComplete = false },
		"finished, return open":   func(b *Bundle) { b.Search.Return.Status, b.Search.Return.Trace = ReturnUnknown, nil; openReturn(b) },
		"finished, no return":     func(b *Bundle) { b.Search.Return = nil; openReturn(b) },
		"stopped, return settled": func(b *Bundle) { b.Search.Status, b.Search.Complete = SearchInconclusive, false; open(b) },
		"stopped, found": func(b *Bundle) {
			b.Search.Complete, b.Search.Return.Status, b.Search.Return.Trace = false, ReturnUnknown, nil
			openReturn(b)
		},
		"stopped, forward open": func(b *Bundle) {
			b.Search.Status, b.Search.Complete, b.Search.ForwardComplete, b.Search.Return = SearchInconclusive, false, false, nil
			openReturn(b)
		},
		"stopped, false return run": func(b *Bundle) {
			b.Search.Return.Trace.States[1] = strings.Repeat("0", 4)
			b.Search.Return.Status, b.Search.Status, b.Search.Complete = ReturnUnknown, SearchInconclusive, false
			openReturn(b)
		},
	} {
		if _, err := Verify(context.Background(), run, runDigest, run.RequestID(), tamper(t, savedBundle(t, run, runDigest), change)); !isRejection(err, "BUNDLE_CLAIM_REJECTED") {
			t.Errorf("with a run, %s: %v", name, err)
		}
	}
	for name, change := range map[string]func(*Bundle){
		"finished, found":        func(b *Bundle) { b.Search.Status = SearchFound },
		"finished, forward open": func(b *Bundle) { b.Search.ForwardComplete = false; openForward(b) },
		"finished, with return":  func(b *Bundle) { b.Search.Return = &Return{Status: ReturnNoneWithinBound, QueryIDs: []string{}} },
		"stopped, forward done":  func(b *Bundle) { b.Search.Status, b.Search.Complete, b.Complete = SearchInconclusive, false, false },
		"stopped, with return": func(b *Bundle) {
			b.Search.Status, b.Search.Complete, b.Search.ForwardComplete = SearchInconclusive, false, false
			b.Search.Return = &Return{Status: ReturnUnknown, QueryIDs: []string{}}
			openForward(b)
		},
	} {
		if _, err := Verify(context.Background(), none, validation.Digest(raw), none.RequestID(), tamper(t, savedBundle(t, none, validation.Digest(raw)), change)); !isRejection(err, "BUNDLE_CLAIM_REJECTED") {
			t.Errorf("without a run, %s: %v", name, err)
		}
	}
}

// walk_checked is about length claims that the walk confirmed. A search that
// stopped early makes none.
func TestReceiptSaysWhetherTheWalkWasChecked(t *testing.T) {
	a, digest := deterministicCase(t)
	result, err := Search(context.Background(), a, truthSolver{}, WithMaxQueries(1))
	if !errors.Is(err, planning.ErrQueryLimit) {
		t.Fatal(err)
	}
	sources := run.SourceManifest{SchemaVersion: "pouch-sources/v1", AuthoritySHA256: digest, RequestID: a.RequestID(), Sources: []run.Source{}}
	bundle, err := Certify(context.Background(), a, digest, sources, result)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := Verify(context.Background(), a, digest, a.RequestID(), raw)
	if err != nil || receipt.Status != StatusInconclusive || receipt.WalkChecked {
		t.Fatalf("%+v %v", receipt, err)
	}
}

func planningQuery(direction planning.Direction, horizon int) planning.Query {
	return planning.Query{Direction: direction, Horizon: horizon, Status: planning.SolveUNSAT, Verified: true}
}
