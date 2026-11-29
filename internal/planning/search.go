package planning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Yui-Qi-Tang/calx/finite"
	"github.com/Yui-Qi-Tang/calx/sat"
	"github.com/Yui-Qi-Tang/pouch/internal/validation"
)

// Search resource limits are operational limits, never evidence of unreachability.
var (
	ErrQueryLimit    = errors.New("solver query budget exhausted")
	ErrPathLimit     = errors.New("forward path budget exhausted")
	ErrEncodingLimit = errors.New("formula size budget exhausted")
)

// Artifact identifies immutable solver evidence relative to the runner's directory.
type Artifact struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

// SolveStatus is a solver answer. It is not a check: see SolveResult.Verified.
type SolveStatus string

const (
	SolveSAT          SolveStatus = "SAT"
	SolveUNSAT        SolveStatus = "UNSAT"
	SolveInconclusive SolveStatus = "INCONCLUSIVE"
)

// Direction names the search a query belongs to.
type Direction string

const (
	DirectionForward Direction = "forward"
	DirectionReturn  Direction = "return"
)

// SearchStatus is the outcome of Search.
type SearchStatus string

const (
	SearchFound             SearchStatus = "FOUND"
	SearchNoPathWithinBound SearchStatus = "NO_PATH_WITHIN_BOUND"
	SearchInconclusive      SearchStatus = "INCONCLUSIVE"
)

// ReturnStatus is the outcome of one return search.
type ReturnStatus string

const (
	ReturnUnknown         ReturnStatus = "UNKNOWN"
	ReturnFound           ReturnStatus = "RETURN_FOUND"
	ReturnNoneWithinBound ReturnStatus = "NO_RETURN_WITHIN_BOUND"
)

// SolveResult preserves a solver answer and whether its evidence was checked.
// A SAT/UNSAT label alone is insufficient: callers must check Verified and error.
// Field values and failure cases are documented in this package's README.md.
type SolveResult struct {
	// SAT, UNSAT, or INCONCLUSIVE from the bundled runner.
	Status SolveStatus `json:"status"`
	// Total one-based DIMACS assignment for a verified SAT result.
	Assignment map[int]bool `json:"-"`
	// Formula evidence checked, not original-rule replay or source truth.
	Verified  bool       `json:"verified"`
	Artifacts []Artifact `json:"artifacts"`
}

// Solver is supplied by the application; the planner never selects executables.
type Solver interface {
	Solve(context.Context, string, sat.CNF) (SolveResult, error)
}

// Options caps work without changing the declared query or claiming exhaustion.
// Zero selects conservative defaults; negative values are rejected.
type Options struct {
	// Solver calls across directions; zero selects 10,000.
	MaxQueries int `json:"max_queries"`
	// Forward paths; zero selects 1,000.
	MaxPaths int `json:"max_paths"`
	// Variables per CNF; zero selects 100,000.
	MaxVariables int `json:"max_variables"`
	// Clauses per CNF; zero selects 1,000,000.
	MaxClauses int `json:"max_clauses"`
}

func (o Options) defaults() (Options, error) {
	if o.MaxQueries < 0 || o.MaxPaths < 0 || o.MaxVariables < 0 || o.MaxClauses < 0 {
		return o, fmt.Errorf("negative search budget")
	}
	if o.MaxQueries == 0 {
		o.MaxQueries = 10000
	}
	if o.MaxPaths == 0 {
		o.MaxPaths = 1000
	}
	if o.MaxVariables == 0 {
		o.MaxVariables = 100000
	}
	if o.MaxClauses == 0 {
		o.MaxClauses = 1000000
	}
	return o, nil
}

// Query records every solver invocation, including an unsuccessful tool call.
type Query struct {
	ID string `json:"id"`
	// forward or return.
	Direction Direction `json:"direction"`
	// Exact action count, including zero; not the maximum length.
	Horizon int `json:"horizon"`
	// Copied solver answer; inspect Verified and Error as well.
	Status    SolveStatus `json:"status"`
	Verified  bool        `json:"verified"`
	Artifacts []Artifact  `json:"artifacts"`
	Error     string      `json:"error,omitempty"`
}

// Path is one action-sequence-distinct forward trace and its return search index.
type Path struct {
	ID      string           `json:"id"`
	Trace   validation.Trace `json:"trace"`
	QueryID string           `json:"query_id"`
	// Zero-based Returns index; -1 means not assigned.
	ReturnIndex int `json:"return_index"`
}

// Return is a separate shortest-path search from a complete reached state.
// NO_RETURN_WITHIN_BOUND does not establish no-return in the full finite model.
type Return struct {
	Endpoint validation.State `json:"endpoint"`
	// UNKNOWN, RETURN_FOUND, or NO_RETURN_WITHIN_BOUND.
	Status ReturnStatus `json:"status"`
	// Nil means no witness; a non-nil zero-step trace is valid.
	Trace *validation.Trace `json:"trace"`
	// Shortest witness found, or all allowed lengths exhausted; not all
	// returns enumerated.
	CompleteWithinBound bool     `json:"complete_within_bound"`
	QueryIDs            []string `json:"query_ids"`
}

// Result keeps solver evidence on interruption; Complete never survives an error.
// It is a search result, not an original-rule validation receipt. See README.md
// in this package for all fields, status transitions and partial-result examples.
type Result struct {
	// pouch-search/v1.
	SchemaVersion string `json:"schema_version"`
	// Fixed simple-first-hit/action-sequence; not a selectable strategy.
	Policy string `json:"policy"`
	// Operation rules used for encoding, not evidence adjacency.
	Matrix Matrix `json:"matrix"`
	// Effective resource budgets after defaults.
	Options Options `json:"options"`
	// Inclusive maximum forward action count from the contract.
	ForwardLimit int `json:"forward_limit"`
	// Inclusive maximum return action count from the contract.
	ReturnLimit int `json:"return_limit"`
	// Paths found so far; may be partial.
	Forward []Path `json:"forward"`
	// One shortest-return search per distinct complete endpoint.
	Returns []Return `json:"returns"`
	// Attempted solver calls, including failed calls.
	Queries []Query `json:"queries"`
	// Every allowed forward length exhausted by verified UNSAT.
	ForwardComplete bool `json:"forward_complete"`
	// Enumeration and requested return searches finished, not all paths
	// recoverable.
	Complete bool `json:"complete"`
	// FOUND, NO_PATH_WITHIN_BOUND, or INCONCLUSIVE; see README.md.
	Status SearchStatus `json:"status"`
	// Returned error text; diagnostic, not a stable code.
	Error string `json:"error,omitempty"`
}

// Search enumerates all simple first-hit forward paths within the declared bound,
// then seeks one shortest return for every distinct complete endpoint. It uses no
// direct evaluator, expected path collection or historical answer as search input.
func Search(ctx context.Context, c validation.Contract, solver Solver, options Options) (result Result, err error) {
	result = Result{SchemaVersion: "pouch-search/v1", Policy: "simple-first-hit/action-sequence", Status: SearchInconclusive, ForwardLimit: c.ForwardLimit, ReturnLimit: c.ReturnLimit, Forward: []Path{}, Returns: []Return{}, Queries: []Query{}}
	defer func() {
		if err != nil {
			result.Complete = false
			result.Status = SearchInconclusive
			result.Error = err.Error()
		}
	}()
	opts, err := options.defaults()
	if err != nil {
		return result, err
	}
	result.Options = opts
	if solver == nil {
		return result, fmt.Errorf("missing solver")
	}
	matrix, err := Project(c)
	if err != nil {
		return result, err
	}
	result.Matrix = matrix
	model := finiteModel(c.Model)
	solve := func(direction Direction, h int, blocked [][]string, start, goal validation.State) (*finite.Encoding, SolveResult, string, error) {
		if err := ctx.Err(); err != nil {
			return nil, SolveResult{}, "", err
		}
		if len(result.Queries) >= opts.MaxQueries {
			return nil, SolveResult{}, "", ErrQueryLimit
		}
		enc, err := encode(ctx, model, start, goal, h, blocked, opts)
		if err != nil {
			return nil, SolveResult{}, "", err
		}
		formula, err := enc.CNF()
		if err != nil {
			return nil, SolveResult{}, "", err
		}
		id := fmt.Sprintf("q%06d", len(result.Queries))
		response, err := solver.Solve(ctx, id, formula)
		q := Query{ID: id, Direction: direction, Horizon: h, Status: response.Status, Verified: response.Verified, Artifacts: response.Artifacts}
		if err != nil {
			q.Error = err.Error()
		}
		result.Queries = append(result.Queries, q)
		if err != nil {
			return enc, response, id, err
		}
		if !response.Verified || (response.Status != SolveSAT && response.Status != SolveUNSAT) {
			return enc, response, id, fmt.Errorf("solver result lacks verified status")
		}
		return enc, response, id, nil
	}
	shortest := -1
	for h := 0; h <= c.ForwardLimit; h++ {
		blocked := [][]string{}
		for {
			enc, response, id, solveErr := solve(DirectionForward, h, blocked, c.Start, c.Goal)
			if solveErr != nil {
				return result, solveErr
			}
			if response.Status == SolveUNSAT {
				break
			}
			trace, decodeErr := decode(enc, response.Assignment)
			if decodeErr != nil {
				return result, decodeErr
			}
			// The next UNSAT is permitted at the exact path budget, so a fully enumerated
			// set is not mislabeled incomplete merely because its size equals the cap.
			if len(result.Forward) >= opts.MaxPaths {
				return result, ErrPathLimit
			}
			if shortest < 0 {
				shortest = h
			}
			trace.ClaimShortest = h == shortest
			result.Forward = append(result.Forward, Path{ID: fmt.Sprintf("p%06d", len(result.Forward)), Trace: trace, QueryID: id, ReturnIndex: -1})
			blocked = append(blocked, trace.Actions)
		}
	}
	result.ForwardComplete = true
	endpoints := map[string]int{}
	for i, path := range result.Forward {
		endpoint := path.Trace.States[len(path.Trace.States)-1]
		keyBytes, _ := json.Marshal(endpoint) // State consists only of strings.
		key := string(keyBytes)
		if index, ok := endpoints[key]; ok {
			result.Forward[i].ReturnIndex = index
			continue
		}
		index := len(result.Returns)
		endpoints[key] = index
		result.Forward[i].ReturnIndex = index
		result.Returns = append(result.Returns, Return{Endpoint: endpoint, Status: ReturnUnknown, QueryIDs: []string{}})
		for h := 0; h <= c.ReturnLimit; h++ {
			enc, response, id, solveErr := solve(DirectionReturn, h, nil, endpoint, c.Baseline)
			if id != "" {
				result.Returns[index].QueryIDs = append(result.Returns[index].QueryIDs, id)
			}
			if solveErr != nil {
				return result, solveErr
			}
			if response.Status == SolveSAT {
				trace, decodeErr := decode(enc, response.Assignment)
				if decodeErr != nil {
					return result, decodeErr
				}
				trace.ClaimShortest = true
				result.Returns[index].Trace = &trace
				result.Returns[index].Status = ReturnFound
				result.Returns[index].CompleteWithinBound = true
				break
			}
		}
		if result.Returns[index].Trace == nil {
			result.Returns[index].Status = ReturnNoneWithinBound
			result.Returns[index].CompleteWithinBound = true
		}
	}
	result.Complete = true
	result.Status = SearchFound
	if len(result.Forward) == 0 {
		result.Status = SearchNoPathWithinBound
	}
	return result, nil
}

func finiteModel(m validation.Model) finite.Model {
	out := finite.Model{Fields: m.Fields, Forbidden: make([]finite.State, len(m.Forbidden)), Actions: make([]finite.Action, len(m.Actions))}
	for i, pattern := range m.Forbidden {
		out.Forbidden[i] = finite.State(pattern)
	}
	for i, a := range m.Actions {
		out.Actions[i] = finite.Action{ID: a.ID, Guard: finite.State(a.Guard), Effect: finite.State(a.Effect), Frame: a.Frame}
	}
	return out
}

func encode(ctx context.Context, model finite.Model, start, goal validation.State, horizon int, blocked [][]string, opts Options) (*finite.Encoding, error) {
	enc, err := finite.Compile(ctx, model, finite.Query{Start: finite.State(start), Goal: finite.State(goal), Horizon: horizon, Blocked: blocked}, finite.WithMaxVariables(opts.MaxVariables), finite.WithMaxClauses(opts.MaxClauses))
	if errors.Is(err, finite.ErrEncodingLimit) {
		return nil, ErrEncodingLimit
	}
	return enc, err
}

// decode reads the witness of a checked assignment. Replay against the original
// rules stays in the validation package, so it does not share this encoder.
func decode(e *finite.Encoding, values map[int]bool) (validation.Trace, error) {
	witness, err := e.Decode(values)
	if err != nil {
		return validation.Trace{}, err
	}
	trace := validation.Trace{States: make([]validation.State, len(witness.States)), Actions: witness.Actions}
	for i, state := range witness.States {
		trace.States[i] = validation.State(state)
	}
	return trace, nil
}
