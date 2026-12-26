package automata

import (
	"context"
	"errors"
	"slices"

	"github.com/Yui-Qi-Tang/calx/automaton"
	"github.com/Yui-Qi-Tang/pouch/internal/planning"
	"github.com/Yui-Qi-Tang/pouch/internal/run"
)

// BundleVersion identifies the automaton result schema.
const BundleVersion = "pouch-automaton-bundle/v1"

// Status is a certification outcome, distinct from SearchStatus.
type Status string

const (
	StatusFound             Status = "FOUND"
	StatusNoPathWithinBound Status = "NO_PATH_WITHIN_BOUND"
	StatusNoPathInModel     Status = "NO_PATH_IN_MODEL"
	StatusInconclusive      Status = "INCONCLUSIVE"
	StatusRejected          Status = "REJECTED"
)

// RecoveryStatus is the certified recovery conclusion.
type RecoveryStatus string

const (
	RecoveryReturnVerified  RecoveryStatus = "RETURN_VERIFIED"
	RecoveryNoReturnInModel RecoveryStatus = "NO_RETURN_IN_MODEL"
	RecoveryUnknown         RecoveryStatus = "UNKNOWN"
)

// Reason explains an UNKNOWN recovery.
type Reason string

const (
	ReasonReturnSearchIncomplete        Reason = "RETURN_SEARCH_INCOMPLETE"
	ReasonChoicesNotEnumerated          Reason = "CHOICES_NOT_ENUMERATED"
	ReasonReturnExistsBeyondSearchBound Reason = "RETURN_EXISTS_BEYOND_SEARCH_BOUND"
	ReasonOrbitNotClosed                Reason = "ORBIT_NOT_CLOSED"
)

// Bundle records a search and its checks against the authority's rule tables.
// Its status is a certification outcome, distinct from Search.Status.
type Bundle struct {
	SchemaVersion   string `json:"schema_version"`
	ProjectVersion  string `json:"project_version"`
	RequestID       string `json:"request_id"`
	AuthoritySHA256 string `json:"authority_sha256"`
	// FOUND, NO_PATH_WITHIN_BOUND, NO_PATH_IN_MODEL, INCONCLUSIVE, or REJECTED.
	Status Status `json:"status"`
	// Search and forward and recovery certification finished.
	Complete bool `json:"complete"`
	// model_conditional_conclusion.
	ConclusionKind string             `json:"conclusion_kind"`
	ObservedFact   bool               `json:"observed_fact"`
	Sources        run.SourceManifest `json:"sources"`
	// State bits per cell, and how to lay out cells.
	Bits            int     `json:"bits"`
	Display         Display `json:"display"`
	Search          Result  `json:"search"`
	ForwardVerified bool    `json:"forward_verified"`
	// RETURN_VERIFIED, NO_RETURN_IN_MODEL, or UNKNOWN.
	RecoveryStatus RecoveryStatus `json:"recovery_status"`
	// Steps from the endpoint to the baseline, when a run established them. It
	// can exceed the return limit; see Reason.
	ReturnSteps *int `json:"return_steps"`
	// Unknown-recovery explanation.
	Reason      Reason   `json:"reason,omitempty"`
	Diagnostics []string `json:"diagnostics"`
}

// Certify checks the search result against the rule tables, without the CNF. For
// a choice-free system it also walks the only run, which independently confirms
// every UNSAT answer the shortest claims depend on, and can prove there is no
// return when the run closes without reaching the baseline. With choices it checks
// a NoRun claim instead, by closing sets of states that cover every run.
func Certify(ctx context.Context, a *Authority, digest string, sources run.SourceManifest, result Result) (Bundle, error) {
	b := Bundle{SchemaVersion: BundleVersion, ProjectVersion: "0.1.0-dev", RequestID: a.RequestID(), AuthoritySHA256: digest, Status: StatusInconclusive, ConclusionKind: "model_conditional_conclusion", Sources: sources, Bits: a.system.bits, Display: a.display, Search: result, RecoveryStatus: RecoveryUnknown, Diagnostics: []string{}}
	err := certify(ctx, a, result, &b)
	var r *refusal
	if errors.As(err, &r) {
		b.Status = StatusRejected
	}
	return b, err
}

// refusal marks an error that refuses the saved claims; Certify reports it as
// REJECTED. Other errors, such as a timeout, leave the status that certify had
// set: FOUND stays when only a later recovery check stops.
type refusal struct{ err error }

func (r *refusal) Error() string { return r.err.Error() }
func (r *refusal) Unwrap() error { return r.err }

func refuse(err error) error { return &refusal{err: err} }

// certify fills b step by step and sets each status only after the checks it
// depends on pass.
func certify(ctx context.Context, a *Authority, result Result, b *Bundle) error {
	meets := func(state automaton.State) bool {
		for bit, value := range a.goal {
			if state[bit.Cell*a.system.bits+bit.Index] != value {
				return false
			}
		}
		return true
	}
	if result.ForwardLimit != a.contract.ForwardLimit || result.ReturnLimit != a.contract.ReturnLimit || result.Deterministic != (a.system.totalChoices == 0) {
		return refuse(errors.New("search does not match the authority"))
	}
	if !result.fits() {
		return refuse(errors.New("search statuses do not fit its evidence"))
	}
	budget := result.Options.MaxOrbitSteps
	if err := a.checkBeyond(ctx, result, planning.DirectionForward, a.start, meets); err != nil {
		return err
	}
	if result.Forward == nil {
		if result.NoRun != nil {
			b.Status = StatusNoPathInModel
		}
		if !result.ForwardComplete {
			b.Diagnostics = append(b.Diagnostics, "RUN_NOT_FULLY_VERIFIED")
			return nil
		}
		if err := result.checkLedger(planning.DirectionForward, result.ForwardLimit, false); err != nil {
			return refuse(err)
		}
		if !result.Deterministic {
			if result.NoRun == nil {
				b.Status = StatusNoPathWithinBound
			}
			b.Complete = result.Complete
			return nil
		}
		hit, closed, err := a.system.exhaust(ctx, a.start, meets, result.ForwardLimit, budget)
		switch {
		case err != nil:
			return err
		case hit >= 0 && hit <= result.ForwardLimit:
			return refuse(errors.New("false forward exhaustion"))
		case closed:
			b.Status = StatusNoPathInModel
		default:
			b.Status = StatusNoPathWithinBound
		}
		b.Complete = result.Complete
		return nil
	}
	forward, err := a.decodeTrace(*result.Forward)
	if err != nil {
		return refuse(err)
	}
	if err := a.Replay(forward); err != nil {
		return refuse(err)
	}
	endpoint := forward.States[len(forward.States)-1]
	if !slices.Equal(forward.States[0], a.start) || !meets(endpoint) {
		return refuse(errors.New("forward run misses start or goal"))
	}
	if err := result.checkLedger(planning.DirectionForward, len(forward.Choices), true); err != nil {
		return refuse(err)
	}
	if result.Deterministic {
		hit, _, err := a.system.walk(ctx, a.start, meets, len(forward.Choices))
		if err != nil {
			return err
		}
		if hit != len(forward.Choices) {
			return refuse(errors.New("false shortest forward claim"))
		}
	}
	b.ForwardVerified = true
	b.Status = StatusFound
	reached := func(state automaton.State) bool { return slices.Equal(state, a.baseline) }
	if err := a.checkBeyond(ctx, result, planning.DirectionReturn, endpoint, reached); err != nil {
		return err
	}
	switch {
	case result.Return == nil || result.Return.Status == ReturnUnknown:
		b.Reason = ReasonReturnSearchIncomplete
	case result.Return.Status == ReturnFound:
		back, err := a.decodeTrace(*result.Return.Trace)
		if err != nil {
			return refuse(err)
		}
		if err := a.Replay(back); err != nil {
			return refuse(err)
		}
		if !slices.Equal(back.States[0], endpoint) || !reached(back.States[len(back.States)-1]) {
			return refuse(errors.New("return run misses endpoint or baseline"))
		}
		cost := len(back.Choices)
		if err := result.checkLedger(planning.DirectionReturn, cost, true); err != nil {
			return refuse(err)
		}
		if result.Deterministic {
			hit, _, err := a.system.walk(ctx, endpoint, reached, cost)
			if err != nil {
				return err
			}
			if hit != cost {
				return refuse(errors.New("false shortest return claim"))
			}
		}
		b.RecoveryStatus, b.ReturnSteps = RecoveryReturnVerified, &cost
	case !result.Deterministic:
		if err := result.checkLedger(planning.DirectionReturn, result.ReturnLimit, false); err != nil {
			return refuse(err)
		}
		b.Reason = ReasonChoicesNotEnumerated
		if result.Return.LongerRun != nil {
			cost := len(result.Return.LongerRun.Choices)
			b.ReturnSteps, b.Reason = &cost, ReasonReturnExistsBeyondSearchBound
		}
	default:
		if err := result.checkLedger(planning.DirectionReturn, result.ReturnLimit, false); err != nil {
			return refuse(err)
		}
		hit, closed, err := a.system.exhaust(ctx, endpoint, reached, result.ReturnLimit, budget)
		switch {
		case err != nil:
			return err
		case hit >= 0 && hit <= result.ReturnLimit:
			return refuse(errors.New("false return exhaustion"))
		case hit >= 0:
			b.ReturnSteps, b.Reason = &hit, ReasonReturnExistsBeyondSearchBound
		case closed:
			b.RecoveryStatus = RecoveryNoReturnInModel
		default:
			b.Reason = ReasonOrbitNotClosed
		}
	}
	if result.Return != nil && result.Return.NoRun != nil {
		b.RecoveryStatus, b.Reason = RecoveryNoReturnInModel, ""
	}
	b.Complete = result.Complete && b.RecoveryStatus != RecoveryUnknown
	if !b.Complete {
		b.Diagnostics = append(b.Diagnostics, "RUN_NOT_FULLY_VERIFIED")
	}
	return nil
}

// exhaust walks the only run through the recorded budget, to check that it misses a
// target and to see whether it closes. A bundle must not choose how little of its
// claim is checked, so a budget below the claimed limit gets a second walk. That one
// only looks for a hit, which leaves honest results saved with such a budget as they
// were.
func (s *system) exhaust(ctx context.Context, start automaton.State, reached func(automaton.State) bool, claimed, budget int) (int, bool, error) {
	hit, closed, err := s.walk(ctx, start, reached, budget)
	if err == nil && hit < 0 && !closed && budget < claimed {
		hit, _, err = s.walk(ctx, start, reached, claimed)
	}
	return hit, closed, err
}

// fits reports whether the statuses are ones that Search sets beside this evidence.
// Readers use them directly, and nothing else in Certify checks them all.
func (r Result) fits() bool {
	back := r.Return
	if r.ForwardComplete != (r.Complete || r.Forward != nil) || back != nil && (back.Trace != nil) != (back.Status == ReturnFound) {
		return false
	}
	switch {
	case !r.Complete:
		return r.Status == SearchInconclusive && (back == nil || r.Forward != nil && back.Status == ReturnUnknown)
	case r.Forward == nil:
		return r.Status == SearchNoPathWithinBound && back == nil
	default:
		return r.Status == SearchFound && back != nil && (back.Status == ReturnFound || back.Status == ReturnNoneWithinBound)
	}
}

// checkBeyond checks what a search claims about runs of every length from start,
// in one direction. It uses neither the solver's answers nor the way the search
// found its claims, but refuses a claim that contradicts a recorded answer.
func (a *Authority) checkBeyond(ctx context.Context, result Result, direction planning.Direction, start automaton.State, reached func(automaton.State) bool) error {
	limit, none, longer := result.ForwardLimit, result.NoRun, result.LongerRun
	if direction == planning.DirectionReturn {
		if result.Return == nil {
			return nil
		}
		limit, none, longer = result.ReturnLimit, result.Return.NoRun, result.Return.LongerRun
	}
	if none == nil && longer == nil {
		return nil
	}
	if result.Deterministic || none != nil && longer != nil {
		return refuse(errors.New("claim about longer runs does not fit the search"))
	}
	for _, q := range result.Queries {
		if q.Direction == direction && q.Status == planning.SolveSAT {
			return refuse(errors.New("claim about longer runs contradicts a solver answer"))
		}
	}
	if none != nil {
		target := a.system.singleton(a.baseline)
		if direction == planning.DirectionForward {
			target = a.system.target(a.goal)
		}
		return a.system.excludes(ctx, start, target, *none, maxSetWork)
	}
	run, err := a.decodeTrace(*longer)
	if err != nil {
		return refuse(err)
	}
	if err := a.Replay(run); err != nil {
		return refuse(err)
	}
	// An earlier hit would be a shorter run, perhaps within the limit.
	if hit := slices.IndexFunc(run.States, reached); hit != len(run.Choices) || hit <= limit || !slices.Equal(run.States[0], start) {
		return refuse(errors.New("longer run misses its start, its length or its first hit"))
	}
	return nil
}

// checkLedger requires the recorded queries of one direction to support a claim:
// verified UNSAT at every length before last, then a verified answer at last,
// SAT when found and UNSAT otherwise. A system with choices has no walk, so this
// is what ties its shortest claims to the solver's checked answers.
func (r Result) checkLedger(direction planning.Direction, last int, found bool) error {
	horizon := 0
	for _, q := range r.Queries {
		if q.Direction != direction {
			continue
		}
		want := planning.SolveUNSAT
		if found && horizon == last {
			want = planning.SolveSAT
		}
		if q.Horizon != horizon || horizon > last || q.Status != want || !q.Verified {
			return errors.New("query ledger does not support the claim")
		}
		horizon++
	}
	if horizon != last+1 {
		return errors.New("query ledger does not support the claim")
	}
	return nil
}
