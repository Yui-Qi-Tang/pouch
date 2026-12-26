package automata

import (
	"context"
	"errors"
	"fmt"

	"github.com/Yui-Qi-Tang/calx/automaton"
	"github.com/Yui-Qi-Tang/pouch/internal/planning"
)

// Trace is a run as bit strings. Choices has one entry per step, holding every
// cell's choice bits in cell order; it is empty text for choice-free systems.
type Trace struct {
	States  []string `json:"states"`
	Choices []string `json:"choices"`
}

// Options caps work without changing the declared query. Search takes them as
// Option values; Result.Options records the effective budgets. Zero selects a
// default; negative values are rejected.
type Options struct {
	MaxQueries    int `json:"max_queries"`
	MaxVariables  int `json:"max_variables"`
	MaxClauses    int `json:"max_clauses"`
	MaxLiterals   int `json:"max_literals"`
	MaxOrbitSteps int `json:"max_orbit_steps"`
}

// Option sets one resource budget of Search.
type Option func(*Options)

// WithMaxQueries caps solver calls across directions; zero selects 10,000.
func WithMaxQueries(n int) Option { return func(o *Options) { o.MaxQueries = n } }

// WithMaxVariables caps variables per formula; zero selects 100,000.
func WithMaxVariables(n int) Option { return func(o *Options) { o.MaxVariables = n } }

// WithMaxClauses caps clauses per formula; zero selects 1,000,000.
func WithMaxClauses(n int) Option { return func(o *Options) { o.MaxClauses = n } }

// WithMaxLiterals caps literals per formula; zero selects 4,000,000.
func WithMaxLiterals(n int) Option { return func(o *Options) { o.MaxLiterals = n } }

// WithMaxOrbitSteps caps the steps walked to confirm a choice-free run, though the
// limit being confirmed is always walked in full; zero selects 100,000.
func WithMaxOrbitSteps(n int) Option { return func(o *Options) { o.MaxOrbitSteps = n } }

func (o Options) defaults() (Options, error) {
	if o.MaxQueries < 0 || o.MaxVariables < 0 || o.MaxClauses < 0 || o.MaxLiterals < 0 || o.MaxOrbitSteps < 0 {
		return o, errors.New("negative search budget")
	}
	if o.MaxQueries == 0 {
		o.MaxQueries = 10000
	}
	if o.MaxVariables == 0 {
		o.MaxVariables = 100000
	}
	if o.MaxClauses == 0 {
		o.MaxClauses = 1000000
	}
	if o.MaxLiterals == 0 {
		o.MaxLiterals = 4000000
	}
	if o.MaxOrbitSteps == 0 {
		o.MaxOrbitSteps = 100000
	}
	return o, nil
}

// SearchStatus is the outcome of Search.
type SearchStatus string

const (
	SearchFound             SearchStatus = "FOUND"
	SearchNoPathWithinBound SearchStatus = "NO_PATH_WITHIN_BOUND"
	SearchInconclusive      SearchStatus = "INCONCLUSIVE"
)

// ReturnStatus is the outcome of the return search.
type ReturnStatus string

const (
	ReturnUnknown         ReturnStatus = "UNKNOWN"
	ReturnFound           ReturnStatus = "RETURN_FOUND"
	ReturnNoneWithinBound ReturnStatus = "NO_RETURN_WITHIN_BOUND"
)

// NoRun claims that no run of any length reaches a target, in a system with
// choices. See README.md for the argument. Search proposes it without a solver, and
// Certify checks it against the rule tables.
type NoRun struct {
	// State bit addresses, in increasing order, that the check must keep exact.
	ExactBits []int `json:"exact_bits"`
}

// Return is a separate shortest search from the forward endpoint to the baseline.
type Return struct {
	// UNKNOWN, RETURN_FOUND, or NO_RETURN_WITHIN_BOUND.
	Status   ReturnStatus `json:"status"`
	Trace    *Trace       `json:"trace"`
	QueryIDs []string     `json:"query_ids"`
	// Like the fields of Result, for runs from the endpoint to the baseline.
	NoRun     *NoRun `json:"no_run,omitempty"`
	LongerRun *Trace `json:"longer_run,omitempty"`
}

// Result keeps solver evidence on interruption; Complete never survives an error.
type Result struct {
	// pouch-automaton-search/v1.
	SchemaVersion string  `json:"schema_version"`
	Policy        string  `json:"policy"`
	Options       Options `json:"options"`
	ForwardLimit  int     `json:"forward_limit"`
	ReturnLimit   int     `json:"return_limit"`
	// A deterministic system has one run, so Forward is the only path. With
	// choices, Forward is one shortest witness and others may exist.
	Deterministic bool `json:"deterministic"`
	// Nil means no run reached the goal within the checked lengths.
	Forward *Trace  `json:"forward"`
	Return  *Return `json:"return"`
	// In a system with choices, whether a run of any length reaches the goal: NoRun
	// says that none does, and LongerRun is one longer than ForwardLimit. Both are
	// nil when a run within the limit does, or when neither was established.
	NoRun     *NoRun `json:"no_run,omitempty"`
	LongerRun *Trace `json:"longer_run,omitempty"`
	// Attempted solver calls, including failed calls.
	Queries []planning.Query `json:"queries"`
	// Every shorter length, or every allowed length, ended in verified UNSAT.
	ForwardComplete bool `json:"forward_complete"`
	Complete        bool `json:"complete"`
	// FOUND, NO_PATH_WITHIN_BOUND, or INCONCLUSIVE.
	Status SearchStatus `json:"status"`
	Error  string       `json:"error,omitempty"`
}

// Search finds the shortest run from the start to the goal, then the shortest run
// from its endpoint to the baseline. Shortest implies first hit: an earlier hit
// would be a shorter run. Its queries use no simulation or recorded answer.
func Search(ctx context.Context, a *Authority, solver planning.Solver, opts ...Option) (Result, error) {
	result := Result{SchemaVersion: "pouch-automaton-search/v1", Policy: "shortest-run/" + automaton.Profile, Status: SearchInconclusive, ForwardLimit: a.contract.ForwardLimit, ReturnLimit: a.contract.ReturnLimit, Deterministic: a.system.totalChoices == 0, Queries: []planning.Query{}}
	if err := search(ctx, a, solver, &result, opts...); err != nil {
		result.Complete = false
		result.Status = SearchInconclusive
		result.Error = err.Error()
		return result, err
	}
	return result, nil
}

// search fills result step by step and sets the final status only on success.
// On error, result keeps the evidence gathered so far.
func search(ctx context.Context, a *Authority, solver planning.Solver, result *Result, opts ...Option) error {
	var requested Options
	for _, opt := range opts {
		opt(&requested)
	}
	options, err := requested.defaults()
	if err != nil {
		return err
	}
	result.Options = options
	if solver == nil {
		return errors.New("missing solver")
	}
	s := &searcher{ctx: ctx, authority: a, solver: solver, opts: options, result: result}
	if err := s.forward(); err != nil {
		return err
	}
	if result.Forward == nil {
		result.Complete = true
		result.Status = SearchNoPathWithinBound
		return nil
	}
	if err := s.returns(); err != nil {
		return err
	}
	result.Complete = true
	result.Status = SearchFound
	return nil
}

// searcher holds the state of one Search call. Every solver call is appended
// to result.Queries, including a failed one.
type searcher struct {
	ctx       context.Context
	authority *Authority
	solver    planning.Solver
	opts      Options
	result    *Result
}

// solve runs one exact-length query and records it. It returns the decoded run
// for SAT and nil for UNSAT, and the query ID whenever a query was attempted,
// even on error.
func (s *searcher) solve(direction planning.Direction, h int, start automaton.State, goal automaton.Pattern) (*Trace, string, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, "", err
	}
	if len(s.result.Queries) >= s.opts.MaxQueries {
		return nil, "", planning.ErrQueryLimit
	}
	sys := s.authority.system
	enc, err := automaton.Compile(s.ctx, sys, automaton.Query{Steps: h, Start: sys.pattern(start), Goal: goal}, automaton.WithMaxVariables(s.opts.MaxVariables), automaton.WithMaxClauses(s.opts.MaxClauses), automaton.WithMaxLiterals(s.opts.MaxLiterals))
	if errors.Is(err, automaton.ErrEncodingLimit) {
		return nil, "", planning.ErrEncodingLimit
	}
	if err != nil {
		return nil, "", err
	}
	formula, err := enc.CNF()
	if err != nil {
		return nil, "", err
	}
	id := fmt.Sprintf("q%06d", len(s.result.Queries))
	response, err := s.solver.Solve(s.ctx, id, formula)
	q := planning.Query{ID: id, Direction: direction, Horizon: h, Status: response.Status, Verified: response.Verified, Artifacts: response.Artifacts}
	if err != nil {
		q.Error = err.Error()
	}
	s.result.Queries = append(s.result.Queries, q)
	if err != nil {
		return nil, id, err
	}
	if !response.Verified || (response.Status != planning.SolveSAT && response.Status != planning.SolveUNSAT) {
		return nil, id, errors.New("solver result lacks verified status")
	}
	if response.Status == planning.SolveUNSAT {
		return nil, id, nil
	}
	trajectory, err := enc.Decode(response.Assignment)
	if err != nil {
		return nil, id, err
	}
	trace := encodeTrace(trajectory)
	return &trace, id, nil
}

// forward finds the shortest run from the start to the goal within the
// forward limit, leaving Forward nil when every length is UNSAT.
func (s *searcher) forward() error {
	a := s.authority
	// This comes first so that its answer survives a query that stops the search.
	var err error
	if s.result.NoRun, s.result.LongerRun, err = s.settle(a.start, a.system.target(a.goal), a.contract.ForwardLimit); err != nil {
		return err
	}
	for h := 0; h <= a.contract.ForwardLimit && s.result.Forward == nil; h++ {
		if s.result.Forward, _, err = s.solve(planning.DirectionForward, h, a.start, a.goal); err != nil {
			return err
		}
	}
	s.result.ForwardComplete = true
	return nil
}

// settle looks past a length limit in a system with choices. It leaves a run within
// the limit to the queries, and a choice-free system, which has one run, to Certify.
func (s *searcher) settle(start automaton.State, target stateSet, limit int) (*NoRun, *Trace, error) {
	if s.result.Deterministic {
		return nil, nil, nil
	}
	none, run, err := s.authority.system.settle(s.ctx, start, target, maxSetWork)
	if run != nil && len(run.Choices) <= limit {
		run = nil
	}
	return none, run, err
}

// returns finds the shortest run from the forward endpoint to the baseline
// within the return limit.
func (s *searcher) returns() error {
	a := s.authority
	endpoint, ok := decodeBits(s.result.Forward.States[len(s.result.Forward.States)-1], len(a.start))
	if !ok {
		return errors.New("decoded endpoint has the wrong size")
	}
	ret := &Return{Status: ReturnUnknown, QueryIDs: []string{}}
	s.result.Return = ret
	var err error
	if ret.NoRun, ret.LongerRun, err = s.settle(endpoint, a.system.singleton(a.baseline), a.contract.ReturnLimit); err != nil {
		return err
	}
	baseline := a.system.pattern(a.baseline)
	for h := 0; h <= a.contract.ReturnLimit && ret.Trace == nil; h++ {
		trace, id, err := s.solve(planning.DirectionReturn, h, endpoint, baseline)
		if id != "" {
			ret.QueryIDs = append(ret.QueryIDs, id)
		}
		if err != nil {
			return err
		}
		ret.Trace = trace
	}
	ret.Status = ReturnNoneWithinBound
	if ret.Trace != nil {
		ret.Status = ReturnFound
	}
	return nil
}

func (s *system) pattern(state automaton.State) automaton.Pattern {
	p := make(automaton.Pattern, len(state))
	for i, set := range state {
		p[automaton.Bit{Cell: i / s.bits, Index: i % s.bits}] = set
	}
	return p
}

func encodeTrace(t automaton.Trajectory) Trace {
	out := Trace{States: make([]string, len(t.States)), Choices: make([]string, len(t.Choices))}
	for i, state := range t.States {
		out.States[i] = encodeBits(state)
	}
	for i, choices := range t.Choices {
		out.Choices[i] = encodeBits(choices)
	}
	return out
}

func (a *Authority) decodeTrace(t Trace) (automaton.Trajectory, error) {
	out := automaton.Trajectory{States: make([]automaton.State, len(t.States)), Choices: make([][]bool, len(t.Choices))}
	for i, text := range t.States {
		state, ok := decodeBits(text, len(a.start))
		if !ok {
			return out, reject("TRAJECTORY_SHAPE")
		}
		out.States[i] = state
	}
	for i, text := range t.Choices {
		choices, ok := decodeBits(text, a.system.totalChoices)
		if !ok {
			return out, reject("TRAJECTORY_SHAPE")
		}
		out.Choices[i] = choices
	}
	return out, nil
}
