package planning

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Yui-Qi-Tang/calx/finite"
	"github.com/Yui-Qi-Tang/calx/sat"
	"github.com/Yui-Qi-Tang/pouch/internal/validation"
)

func twoBits() validation.Contract {
	return validation.Contract{SchemaVersion: validation.Version, RequestID: "two-bits", SourceBinding: map[string]string{"synthetic:rules": strings.Repeat("a", 64)}, Assumptions: map[string]string{}, Model: validation.Model{Fields: map[string][]string{"a": {"0", "1"}, "b": {"0", "1"}}, Forbidden: []validation.State{}, Actions: []validation.Action{
		{ID: "a-on", Guard: validation.State{"a": "0"}, Effect: validation.State{"a": "1"}, Frame: []string{"b"}},
		{ID: "b-on", Guard: validation.State{"b": "0"}, Effect: validation.State{"b": "1"}, Frame: []string{"a"}},
		{ID: "a-off", Guard: validation.State{"a": "1"}, Effect: validation.State{"a": "0"}, Frame: []string{"b"}},
		{ID: "b-off", Guard: validation.State{"b": "1"}, Effect: validation.State{"b": "0"}, Frame: []string{"a"}},
	}}, Start: validation.State{"a": "0", "b": "0"}, Goal: validation.State{"a": "1", "b": "1"}, Baseline: validation.State{"a": "0", "b": "0"}, ForwardLimit: 3, ReturnLimit: 2}
}

// This small exhaustive test oracle is deliberately test-only. Production uses
// external pinned solvers and never this recursive propositional evaluator.
type truthSolver struct{}

func (truthSolver) Solve(_ context.Context, _ string, c sat.CNF) (SolveResult, error) {
	values, ok := solveTruth(c.Clauses, make(map[int]bool), len(c.Variables))
	if !ok {
		return SolveResult{Status: SolveUNSAT, Verified: true}, nil
	}
	return SolveResult{Status: SolveSAT, Verified: true, Assignment: values}, nil
}
func solveTruth(clauses [][]int, values map[int]bool, n int) (map[int]bool, bool) {
	for {
		changed := false
		for _, clause := range clauses {
			satisfied, unassigned, last := false, 0, 0
			for _, lit := range clause {
				id := lit
				if id < 0 {
					id = -id
				}
				value, ok := values[id]
				if !ok {
					unassigned++
					last = lit
				} else if value == (lit > 0) {
					satisfied = true
					break
				}
			}
			if satisfied {
				continue
			}
			if unassigned == 0 {
				return nil, false
			}
			if unassigned == 1 {
				id := last
				if id < 0 {
					id = -id
				}
				values[id] = last > 0
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	if len(values) == n {
		return values, true
	}
	var next int
	for next = 1; next <= n; next++ {
		if _, ok := values[next]; !ok {
			break
		}
	}
	for _, v := range []bool{false, true} {
		branch := maps.Clone(values)
		branch[next] = v
		if result, ok := solveTruth(clauses, branch, n); ok {
			return result, true
		}
	}
	return nil, false
}
func TestAllSameLengthPathsAndReturn(t *testing.T) {
	result, err := Search(context.Background(), twoBits(), truthSolver{})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Complete || !result.ForwardComplete || len(result.Forward) != 2 || len(result.Returns) != 1 {
		t.Fatalf("unexpected counts: %+v", result)
	}
	got := []string{}
	for _, p := range result.Forward {
		got = append(got, strings.Join(p.Trace.Actions, ","))
		if !p.Trace.ClaimShortest || p.ReturnIndex != 0 {
			t.Fatalf("bad path metadata %+v", p)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"a-on,b-on", "b-on,a-on"}) {
		t.Fatal(got)
	}
	ret := result.Returns[0]
	if ret.Status != ReturnFound || len(ret.Trace.Actions) != 2 || !ret.Trace.ClaimShortest {
		t.Fatalf("bad return %+v", ret)
	}
	for _, q := range result.Queries {
		if !q.Verified {
			t.Fatal("unverified query")
		}
	}
}
func TestZeroStepAndExactPathBudget(t *testing.T) {
	c := twoBits()
	c.Goal = maps.Clone(c.Start)
	r, err := Search(context.Background(), c, truthSolver{}, WithMaxPaths(1))
	if err != nil || !r.Complete || len(r.Forward) != 1 || len(r.Forward[0].Trace.Actions) != 0 {
		t.Fatalf("zero step: %+v %v", r, err)
	}
	if len(r.Returns) != 1 || len(r.Returns[0].Trace.Actions) != 0 {
		t.Fatal("zero step return")
	}
	r, err = Search(context.Background(), twoBits(), truthSolver{}, WithMaxPaths(2))
	if err != nil || !r.Complete {
		t.Fatalf("exact path cap must allow exhaustion: %v", err)
	}
	r, err = Search(context.Background(), twoBits(), truthSolver{}, WithMaxPaths(1))
	if !errors.Is(err, ErrPathLimit) || r.Complete || len(r.Forward) != 1 || r.Status != SearchInconclusive {
		t.Fatalf("partial path cap: %+v %v", r, err)
	}
}
func TestBoundedReturnMissIsNotNoReturn(t *testing.T) {
	c := twoBits()
	c.ReturnLimit = 1
	r, err := Search(context.Background(), c, truthSolver{})
	if err != nil || !r.Complete {
		t.Fatal(err)
	}
	if r.Returns[0].Status != ReturnNoneWithinBound || r.Returns[0].Trace != nil {
		t.Fatalf("false no-return: %+v", r.Returns)
	}
}
func TestLimitsAndCancellationRemainIncomplete(t *testing.T) {
	r, err := Search(context.Background(), twoBits(), truthSolver{}, WithMaxQueries(1))
	if !errors.Is(err, ErrQueryLimit) || r.Complete || len(r.Queries) != 1 {
		t.Fatalf("query cap: %+v %v", r, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, err = Search(ctx, twoBits(), truthSolver{})
	if !errors.Is(err, context.Canceled) || r.Complete || len(r.Queries) != 0 {
		t.Fatalf("cancel: %+v %v", r, err)
	}
	c := twoBits()
	opts, _ := Options{}.defaults()
	_, err = encode(context.Background(), finiteModel(c.Model), c.Start, c.Goal, 4095, nil, opts)
	if !errors.Is(err, ErrEncodingLimit) {
		t.Fatalf("large encoding must be rejected before allocation: %v", err)
	}
}

// limitedSolver answers like truthSolver until a formula limit stops it.
type limitedSolver struct {
	remaining *int
}

func (s limitedSolver) Solve(ctx context.Context, id string, c sat.CNF) (SolveResult, error) {
	if *s.remaining == 0 {
		return SolveResult{Status: SolveInconclusive}, sat.ErrLimit
	}
	*s.remaining--
	return truthSolver{}.Solve(ctx, id, c)
}

func TestSolverLimitKeepsFoundPaths(t *testing.T) {
	// Horizons 0 and 1 are UNSAT, and horizon 2 yields the first path.
	remaining := 3
	r, err := Search(context.Background(), twoBits(), limitedSolver{remaining: &remaining})
	if !errors.Is(err, sat.ErrLimit) || r.Status != SearchInconclusive || r.Complete || r.ForwardComplete || len(r.Forward) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if last := r.Queries[len(r.Queries)-1]; last.Error == "" || last.Verified {
		t.Fatalf("%+v", last)
	}
}

func TestMatrixRoundTripAndStableOrdering(t *testing.T) {
	c := twoBits()
	m, err := Project(c)
	if err != nil {
		t.Fatal(err)
	}
	actions, err := m.Actions()
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(c.Model.Actions, func(a, b validation.Action) int { return strings.Compare(a.ID, b.ID) })
	if !reflect.DeepEqual(actions, c.Model.Actions) {
		t.Fatalf("round trip mismatch: %+v", actions)
	}
	slices.Reverse(c.Model.Actions)
	slices.Reverse(c.Model.Fields["a"])
	other, err := Project(c)
	if err != nil || !reflect.DeepEqual(m, other) {
		t.Fatalf("unstable projection: %v", err)
	}
}
func TestOneStepMatchesOriginalTruthTable(t *testing.T) {
	c := twoBits()
	c.Model.Forbidden = []validation.State{{"a": "1", "b": "1"}}
	model := finiteModel(c.Model)
	opts, _ := Options{}.defaults()
	states := []validation.State{{"a": "0", "b": "0"}, {"a": "0", "b": "1"}, {"a": "1", "b": "0"}, {"a": "1", "b": "1"}}
	for _, start := range states {
		for _, end := range states {
			for _, action := range c.Model.Actions {
				e, err := encode(context.Background(), model, start, end, 1, nil, opts)
				if start["a"] == "1" && start["b"] == "1" {
					if !errors.Is(err, finite.ErrInput) {
						t.Fatalf("forbidden start accepted: %v", err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				cnf, err := e.CNF()
				if err != nil {
					t.Fatal(err)
				}
				variables, err := e.Variables()
				if err != nil {
					t.Fatal(err)
				}
				for _, v := range variables {
					if v.Kind == finite.ActionVariable && string(v.Action) == action.ID {
						cnf.Clauses = append(cnf.Clauses, []int{v.ID})
					}
				}
				result, err := truthSolver{}.Solve(context.Background(), "", cnf)
				if err != nil {
					t.Fatal(err)
				}
				valid := !(end["a"] == "1" && end["b"] == "1") && !maps.Equal(start, end)
				next := maps.Clone(start)
				for f, v := range action.Guard {
					valid = valid && start[f] == v
				}
				for f, v := range action.Effect {
					next[f] = v
				}
				valid = valid && maps.Equal(next, end)
				if (result.Status == SolveSAT) != valid {
					t.Fatalf("%v --%s--> %v: %s want %v", start, action.ID, end, result.Status, valid)
				}
			}
		}
	}
}

func TestDistinctActionsWithIdenticalStateTrace(t *testing.T) {
	c := twoBits()
	c.Model.Fields = map[string][]string{"x": {"0", "1"}}
	c.Model.Actions = []validation.Action{
		{ID: "first", Guard: validation.State{"x": "0"}, Effect: validation.State{"x": "1"}, Frame: []string{}},
		{ID: "second", Guard: validation.State{"x": "0"}, Effect: validation.State{"x": "1"}, Frame: []string{}},
		{ID: "undo", Guard: validation.State{"x": "1"}, Effect: validation.State{"x": "0"}, Frame: []string{}},
	}
	c.Start = validation.State{"x": "0"}
	c.Baseline = maps.Clone(c.Start)
	c.Goal = validation.State{"x": "1"}
	c.ForwardLimit = 1
	c.ReturnLimit = 1
	r, err := Search(context.Background(), c, truthSolver{})
	if err != nil || !r.Complete || len(r.Forward) != 2 || len(r.Returns) != 1 {
		t.Fatalf("action identities collapsed: %+v %v", r, err)
	}
	if !reflect.DeepEqual(r.Forward[0].Trace.States, r.Forward[1].Trace.States) {
		t.Fatal("fixture should have identical state traces")
	}
}

func TestSimplePolicyRejectsLegalCycleBeforeGoal(t *testing.T) {
	c := twoBits()
	c.Model.Fields = map[string][]string{"x": {"0", "1", "2"}}
	c.Model.Actions = []validation.Action{
		{ID: "detour", Guard: validation.State{"x": "0"}, Effect: validation.State{"x": "1"}, Frame: []string{}},
		{ID: "back", Guard: validation.State{"x": "1"}, Effect: validation.State{"x": "0"}, Frame: []string{}},
		{ID: "finish", Guard: validation.State{"x": "0"}, Effect: validation.State{"x": "2"}, Frame: []string{}},
	}
	c.Start = validation.State{"x": "0"}
	c.Baseline = maps.Clone(c.Start)
	c.Goal = validation.State{"x": "2"}
	c.ForwardLimit = 3
	c.ReturnLimit = 1
	r, err := Search(context.Background(), c, truthSolver{})
	if err != nil || !r.Complete || len(r.Forward) != 1 || !slices.Equal(r.Forward[0].Trace.Actions, []string{"finish"}) {
		t.Fatalf("cycle escaped simple policy: %+v %v", r, err)
	}
}

func TestEncodeAcceptsComposedModelShape(t *testing.T) {
	fields := map[string][]string{}
	start := validation.State{}
	for field, size := range map[string]int{"a": 115, "b": 18, "c": 2} {
		start[field] = "0"
		for v := range size {
			fields[field] = append(fields[field], fmt.Sprint(v))
		}
	}
	actions := []validation.Action{}
	for i := range 243 {
		actions = append(actions, validation.Action{ID: fmt.Sprintf("a%03d", i), Guard: validation.State{"a": fmt.Sprint(i % 114)}, Effect: validation.State{"a": fmt.Sprint(i%114 + 1)}, Frame: []string{"b", "c"}})
	}
	c := validation.Contract{SchemaVersion: validation.Version, RequestID: "q", SourceBinding: map[string]string{"source:1": validation.Digest([]byte("rule"))}, Assumptions: map[string]string{}, Model: validation.Model{Fields: fields, Forbidden: []validation.State{}, Actions: actions}, Start: start, Goal: validation.State{"a": "8"}, Baseline: start, ForwardLimit: 8, ReturnLimit: 8}
	if _, err := Project(c); err != nil {
		t.Fatal(err)
	}
	opts, err := Options{}.defaults()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := encode(t.Context(), finiteModel(c.Model), c.Start, c.Goal, c.ForwardLimit, nil, opts); err != nil {
		t.Fatal(err)
	}
}

// optionContract chooses options one at a time, then takes one guarded step. With
// fixed nil the choices stay in the model as on/off fields. Otherwise they are
// fixed, so the options become separate models of the same rules.
func optionContract(count int, fixed []bool) validation.Contract {
	stages := []string{"run", "done"}
	if fixed == nil {
		stages = []string{}
		for i := range count {
			stages = append(stages, fmt.Sprintf("choose%d", i))
		}
		stages = append(stages, "run", "done")
	}
	fields := map[string][]string{"stage": stages, "work": {"0", "1"}}
	for i := range 13 {
		fields[fmt.Sprintf("base%02d", i)] = []string{"0", "1"}
	}
	if fixed == nil {
		for i := range count {
			fields[fmt.Sprintf("option%d", i)] = []string{"off", "on"}
		}
	}
	frame := func(effect validation.State) []string {
		out := []string{}
		for field := range fields {
			if _, ok := effect[field]; !ok {
				out = append(out, field)
			}
		}
		slices.Sort(out)
		return out
	}
	actions := []validation.Action{}
	add := func(id string, guard, effect validation.State) {
		actions = append(actions, validation.Action{ID: id, Guard: guard, Effect: effect, Frame: frame(effect)})
	}
	if fixed == nil {
		for i := range count {
			on := validation.State{"stage": stages[i+1], fmt.Sprintf("option%d", i): "on"}
			add(fmt.Sprintf("set%d-on", i), validation.State{"stage": stages[i]}, on)
			add(fmt.Sprintf("set%d-off", i), validation.State{"stage": stages[i]}, validation.State{"stage": stages[i+1]})
		}
	}
	for i := range count {
		guard := validation.State{"stage": "run", "work": "0"}
		if fixed == nil {
			guard[fmt.Sprintf("option%d", i)] = "on"
		} else if !fixed[i] {
			continue
		}
		add(fmt.Sprintf("work-with-%d", i), guard, validation.State{"work": "1"})
	}
	add("work-plain", validation.State{"stage": "run", "work": "0"}, validation.State{"work": "1"})
	add("finish", validation.State{"stage": "run", "work": "1"}, validation.State{"stage": "done"})
	start := validation.State{}
	for field, values := range fields {
		start[field] = values[0]
	}
	limit := 2
	if fixed == nil {
		limit += count
	}
	return validation.Contract{SchemaVersion: validation.Version, RequestID: "options", SourceBinding: map[string]string{"synthetic:rules": strings.Repeat("a", 64)}, Assumptions: map[string]string{}, Model: validation.Model{Fields: fields, Forbidden: []validation.State{}, Actions: actions}, Start: start, Goal: validation.State{"stage": "done"}, Baseline: start, ForwardLimit: limit, ReturnLimit: 0}
}

func searchedActions(t *testing.T, c validation.Contract) []string {
	t.Helper()
	result, err := Search(t.Context(), c, truthSolver{})
	if err != nil {
		t.Fatal(err)
	}
	if !result.ForwardComplete {
		t.Fatalf("forward search incomplete: %+v", result)
	}
	out := []string{}
	for _, p := range result.Forward {
		out = append(out, strings.Join(p.Trace.Actions, ","))
	}
	slices.Sort(out)
	return out
}

func TestWideModelMatchesItsSeparateCombinations(t *testing.T) {
	const options = 4
	wide := optionContract(options, nil)
	if len(wide.Model.Fields) != 19 {
		t.Fatalf("got %d fields", len(wide.Model.Fields))
	}
	want := []string{}
	for mask := range 1 << options {
		fixed := make([]bool, options)
		prefix := []string{}
		for i := range fixed {
			fixed[i] = mask&(1<<i) != 0
			state := "off"
			if fixed[i] {
				state = "on"
			}
			prefix = append(prefix, fmt.Sprintf("set%d-%s", i, state))
		}
		for _, actions := range searchedActions(t, optionContract(options, fixed)) {
			want = append(want, strings.Join(prefix, ",")+","+actions)
		}
	}
	slices.Sort(want)
	if got := searchedActions(t, wide); !slices.Equal(got, want) {
		t.Fatalf("single model has %d paths, separate models have %d:\n%v\n%v", len(got), len(want), got, want)
	}
}

func TestValidatedLimitsCompile(t *testing.T) {
	model := func(fields, values int) validation.Contract {
		c := validation.Contract{Model: validation.Model{Fields: map[string][]string{}, Forbidden: []validation.State{}}, Start: validation.State{}}
		names := []string{}
		for i := range fields {
			name := fmt.Sprintf("f%03d", i)
			names = append(names, name)
			for v := range values {
				c.Model.Fields[name] = append(c.Model.Fields[name], fmt.Sprint(v))
			}
			c.Start[name] = "0"
		}
		c.Model.Actions = []validation.Action{{ID: "a", Guard: validation.State{}, Effect: validation.State{"f000": "1"}, Frame: names[1:]}}
		c.Goal = validation.State{"f000": "1"}
		return c
	}
	opts, err := Options{}.defaults()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []validation.Contract{model(128, 2), model(16, 256), model(128, 32)} {
		if _, err := encode(t.Context(), finiteModel(c.Model), c.Start, c.Goal, 0, nil, opts); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []validation.Contract{model(17, 241)} {
		if _, err := encode(t.Context(), finiteModel(c.Model), c.Start, c.Goal, 0, nil, opts); !errors.Is(err, finite.ErrInput) {
			t.Fatalf("got %v, want the encoder to refuse the model", err)
		}
	}
}

func TestSearchOptions(t *testing.T) {
	r, err := Search(t.Context(), twoBits(), truthSolver{}, WithMaxQueries(50), WithMaxClauses(5000))
	if err != nil {
		t.Fatal(err)
	}
	if want := (Options{MaxQueries: 50, MaxPaths: 1000, MaxVariables: 100000, MaxClauses: 5000}); r.Options != want {
		t.Fatalf("effective options %+v, want %+v", r.Options, want)
	}
	r, err = Search(t.Context(), twoBits(), truthSolver{}, WithMaxVariables(-1))
	if err == nil || r.Status != SearchInconclusive || r.Error != "negative search budget" || len(r.Queries) != 0 {
		t.Fatalf("negative budget: %+v %v", r, err)
	}
}
