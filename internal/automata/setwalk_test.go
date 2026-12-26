package automata

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/Yui-Qi-Tang/calx/automaton"
	"github.com/Yui-Qi-Tang/pouch/internal/planning"
	"github.com/Yui-Qi-Tang/pouch/internal/run"
	"github.com/Yui-Qi-Tang/pouch/internal/validation"
)

// randomSystem returns a system of up to nine state bits. Its tables favor cells
// that keep their value, so that some runs are long and many goals are never met.
func randomSystem(t *testing.T, r *rand.Rand) *system {
	t.Helper()
	m := Model{Bits: 1 + r.IntN(3)}
	cells := 2 + r.IntN(2)
	size := cells * m.Bits
	for c := range cells {
		own := c * m.Bits
		if c > 0 && r.IntN(4) == 0 { // Share the rule of the cell before.
			last := m.Cells[c-1]
			m.Cells = append(m.Cells, Cell{Rule: last.Rule, Inputs: r.Perm(size)[:len(last.Inputs)]})
			continue
		}
		inputs := append([]int{own}, r.Perm(size)[:min(r.IntN(4), size)]...)
		slices.Sort(inputs)
		inputs = slices.Compact(inputs)
		self := slices.Index(inputs, own)
		rule := Rule{Inputs: len(inputs), Choices: r.IntN(5) / 2}
		table := make([]bool, m.Bits<<(rule.Inputs+rule.Choices))
		for i := range table {
			table[i] = r.IntN(3) == 0
			if i%m.Bits == 0 && r.IntN(3) > 0 {
				table[i] = i/m.Bits>>self&1 == 1
			}
		}
		rule.Table = encodeBits(table)
		m.Cells = append(m.Cells, Cell{Rule: len(m.Rules), Inputs: inputs})
		m.Rules = append(m.Rules, rule)
	}
	s, err := newSystem(m)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func randomGoal(r *rand.Rand, s *system) automaton.Pattern {
	goal := automaton.Pattern{}
	for range 1 + r.IntN(3) {
		goal[automaton.Bit{Cell: r.IntN(len(s.cells)), Index: r.IntN(s.bits)}] = r.IntN(2) == 0
	}
	return goal
}

func meets(s *system, state automaton.State, goal automaton.Pattern) bool {
	for b, value := range goal {
		if state[b.Cell*s.bits+b.Index] != value {
			return false
		}
	}
	return true
}

// The set walk must agree with trying every choice from every state: the same
// shortest length when a run exists, and a NoRun only when none does. A claim with
// any other exact bits must be refused when a run exists.
func TestSettleMatchesExhaustiveReachability(t *testing.T) {
	r := rand.New(rand.NewPCG(21, 22))
	runs, none, needExact := 0, 0, 0
	for range 12000 {
		s := randomSystem(t, r)
		size := len(s.cells) * s.bits
		start, goal := randomState(r, size), randomGoal(r, s)
		target := s.target(goal)
		shortest := -1
		for text, d := range reachable(&Authority{system: s}, start, 1<<size) {
			state, _ := decodeBits(text, size)
			if meets(s, state, goal) && (shortest < 0 || d < shortest) {
				shortest = d
			}
		}
		noRun, trace, err := s.settle(t.Context(), start, target, maxSetWork)
		if err != nil {
			t.Fatal(err)
		}
		if (noRun != nil) != (shortest < 0) || (trace != nil) != (shortest >= 0) {
			t.Fatalf("shortest %d, got %+v and %+v", shortest, noRun, trace)
		}
		if noRun != nil {
			none++
			if err := s.excludes(t.Context(), start, target, *noRun, maxSetWork); err != nil {
				t.Fatal(err)
			}
			if len(noRun.ExactBits) == 0 {
				continue
			}
			needExact++
			if err := s.excludes(t.Context(), start, target, NoRun{}, maxSetWork); err == nil {
				t.Fatalf("%v holds without its exact bits", noRun.ExactBits)
			}
			if again, _, _ := s.settle(t.Context(), start, target, maxSetWork); !slices.Equal(again.ExactBits, noRun.ExactBits) {
				t.Fatalf("exact bits changed from %v to %v", noRun.ExactBits, again.ExactBits)
			}
			continue
		}
		runs++
		a := &Authority{system: s, start: start}
		decoded, err := a.decodeTrace(*trace)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.Replay(decoded); err != nil {
			t.Fatal(err)
		}
		if len(decoded.Choices) != shortest || !slices.Equal(decoded.States[0], start) || !meets(s, decoded.States[shortest], goal) {
			t.Fatalf("shortest %d, got a run of %d", shortest, len(decoded.Choices))
		}
		var exact []int
		for i := range size {
			if r.IntN(2) == 0 {
				exact = append(exact, i)
			}
		}
		var claim *refusal
		if err := s.excludes(t.Context(), start, target, NoRun{ExactBits: exact}, maxSetWork); !errors.As(err, &claim) {
			t.Fatalf("a reachable goal was excluded with exact bits %v: %v", exact, err)
		}
	}
	t.Logf("%d with a run, %d without, %d of those need exact bits", runs, none, needExact)
	if runs < 2000 || none < 2000 || needExact < 50 {
		t.Fatal("the sample does not cover every outcome")
	}
}

// choiceAuthority builds an authority for one cell with the given rule, starting
// at 0. The goal and baseline are values of that cell.
func choiceAuthority(t *testing.T, bits int, rule Rule, goal, baseline uint16, forward, back int) (*Authority, string) {
	t.Helper()
	inputs := make([]int, rule.Inputs)
	for i := range inputs {
		inputs[i] = i
	}
	word := func(v uint16) string {
		set := make([]bool, bits)
		for i := range set {
			set[i] = v>>i&1 == 1
		}
		return encodeBits(set)
	}
	raw, err := json.Marshal(Contract{SchemaVersion: Version, RequestID: "choices", SourceBinding: map[string]string{"synthetic:rules": strings.Repeat("a", 64)}, Assumptions: map[string]string{}, Model: Model{Bits: bits, Rules: []Rule{rule}, Cells: []Cell{{Rule: 0, Inputs: inputs}}}, Start: word(0), Goal: Pattern{Mask: word(1<<bits - 1), Value: word(goal)}, Baseline: word(baseline), ForwardLimit: forward, ReturnLimit: back})
	if err != nil {
		t.Fatal(err)
	}
	digest := validation.Digest(raw)
	a, err := NewAuthority(raw, digest)
	if err != nil {
		t.Fatal(err)
	}
	return a, digest
}

// coin sets one of two bits at every step, never both.
func coin(t *testing.T, limit int) (*Authority, string) {
	return choiceAuthority(t, 2, Rule{Choices: 1, Table: encodeBits([]bool{true, false, false, true})}, 3, 0, limit, 0)
}

// counter is a three-bit count that a choice may advance. It stays at 7 when
// latched and wraps to 0 otherwise.
func counter(t *testing.T, latched bool, goal, baseline uint16, forward, back int) (*Authority, string) {
	var table []bool
	for row := range 16 {
		value, advance := row&7, row>>3
		next := (value + advance) & 7
		if latched && value == 7 {
			next = 7
		}
		table = append(table, next&1 == 1, next>>1&1 == 1, next>>2&1 == 1)
	}
	return choiceAuthority(t, 3, Rule{Inputs: 3, Choices: 1, Table: encodeBits(table)}, goal, baseline, forward, back)
}

func TestChoicesSettleEveryLength(t *testing.T) {
	for name, c := range map[string]struct {
		authority func() (*Authority, string)
		status    Status
		exact     []int
		longer    int
		recovery  RecoveryStatus
		reason    Reason
		steps     int
		complete  bool
	}{
		"goal excluded":         {func() (*Authority, string) { return coin(t, 3) }, StatusNoPathInModel, []int{0}, 0, RecoveryUnknown, "", 0, true},
		"goal beyond the limit": {func() (*Authority, string) { return counter(t, false, 5, 0, 2, 0) }, StatusNoPathWithinBound, nil, 5, RecoveryUnknown, "", 0, true},
		"no return":             {func() (*Authority, string) { return counter(t, true, 7, 0, 7, 2) }, StatusFound, nil, 0, RecoveryNoReturnInModel, "", 0, true},
		"return within limit":   {func() (*Authority, string) { return counter(t, false, 1, 0, 2, 7) }, StatusFound, nil, 0, RecoveryReturnVerified, "", 7, true},
		"return beyond limit":   {func() (*Authority, string) { return counter(t, false, 2, 0, 2, 3) }, StatusFound, nil, 0, RecoveryUnknown, ReasonReturnExistsBeyondSearchBound, 6, false},
		// The baseline differs from the start, and the return limit from the forward one.
		"return elsewhere": {func() (*Authority, string) { return counter(t, true, 2, 5, 7, 1) }, StatusFound, nil, 0, RecoveryUnknown, ReasonReturnExistsBeyondSearchBound, 3, false},
	} {
		t.Run(name, func(t *testing.T) {
			a, digest := c.authority()
			raw := savedBundle(t, a, digest)
			var b Bundle
			if err := json.Unmarshal(raw, &b); err != nil {
				t.Fatal(err)
			}
			if b.Status != c.status || b.RecoveryStatus != c.recovery || b.Reason != c.reason || b.Complete != c.complete {
				t.Fatalf("got %s %s %q complete=%v", b.Status, b.RecoveryStatus, b.Reason, b.Complete)
			}
			if (b.ReturnSteps != nil) != (c.steps > 0) || c.steps > 0 && *b.ReturnSteps != c.steps {
				t.Fatalf("return steps %v, want %d", b.ReturnSteps, c.steps)
			}
			if c.exact != nil && (b.Search.NoRun == nil || !slices.Equal(b.Search.NoRun.ExactBits, c.exact)) {
				t.Fatalf("no-run claim %+v, want exact bits %v", b.Search.NoRun, c.exact)
			}
			if (b.Search.LongerRun != nil) != (c.longer > 0) || c.longer > 0 && len(b.Search.LongerRun.Choices) != c.longer {
				t.Fatalf("longer run %+v, want %d steps", b.Search.LongerRun, c.longer)
			}
			receipt, err := Verify(t.Context(), a, digest, "choices", raw)
			if err != nil {
				t.Fatal(err)
			}
			if receipt.Status != c.status || receipt.RecoveryStatus != c.recovery {
				t.Fatalf("%+v", receipt)
			}
		})
	}
}

// A solver that stops early leaves the search incomplete, but not the answer.
func TestAnswersSurviveAnInterruptedSearch(t *testing.T) {
	a, _ := coin(t, 3)
	result, err := Search(t.Context(), a, truthSolver{}, WithMaxQueries(1))
	if !errors.Is(err, planning.ErrQueryLimit) {
		t.Fatal(err)
	}
	b, err := Certify(t.Context(), a, strings.Repeat("a", 64), run.SourceManifest{}, result)
	if err != nil {
		t.Fatal(err)
	}
	if b.Status != StatusNoPathInModel || b.Complete || !slices.Contains(b.Diagnostics, "RUN_NOT_FULLY_VERIFIED") {
		t.Fatalf("%+v", b)
	}
	a, _ = counter(t, false, 5, 0, 2, 0)
	if result, err = Search(t.Context(), a, truthSolver{}, WithMaxQueries(1)); !errors.Is(err, planning.ErrQueryLimit) {
		t.Fatal(err)
	}
	if b, err = Certify(t.Context(), a, strings.Repeat("a", 64), run.SourceManifest{}, result); err != nil {
		t.Fatal(err)
	}
	if b.Status != StatusInconclusive || b.Complete || b.Search.LongerRun == nil || len(b.Search.LongerRun.Choices) != 5 {
		t.Fatalf("%+v", b)
	}
	// Three queries find the goal of a latched counter, so the fourth stops the
	// return search.
	a, _ = counter(t, true, 2, 0, 2, 9)
	if result, err = Search(t.Context(), a, truthSolver{}, WithMaxQueries(4)); !errors.Is(err, planning.ErrQueryLimit) {
		t.Fatal(err)
	}
	if b, err = Certify(t.Context(), a, strings.Repeat("a", 64), run.SourceManifest{}, result); err != nil {
		t.Fatal(err)
	}
	if b.Status != StatusFound || b.RecoveryStatus != RecoveryNoReturnInModel || b.Reason != "" || b.Complete {
		t.Fatalf("%+v", b)
	}
}

// Each forged bundle also carries the conclusions its claim would support, so only
// the check of the claim itself can refuse it.
func TestCertifyRefusesFalseClaimsBeyondTheLimit(t *testing.T) {
	excluded, excludedDigest := coin(t, 3)
	reached, reachedDigest := counter(t, false, 5, 0, 2, 0)
	found, foundDigest := counter(t, false, 1, 0, 2, 7)
	far, farDigest := counter(t, true, 2, 5, 7, 1)
	stuck, stuckDigest := counter(t, true, 7, 0, 7, 2)
	fixed, fixedDigest := choiceAuthority(t, 1, Rule{Inputs: 1, Table: encodeBits([]bool{false, true})}, 1, 0, 1, 0)
	every := &NoRun{ExactBits: []int{0, 1, 2}}
	noPath := func(b *Bundle, claim *NoRun) {
		b.Search.NoRun, b.Search.LongerRun, b.Status = claim, nil, StatusNoPathInModel
	}
	noReturn := func(b *Bundle, claim *NoRun) {
		b.Search.Return.NoRun, b.Search.Return.LongerRun = claim, nil
		b.RecoveryStatus, b.Reason, b.ReturnSteps, b.Complete, b.Diagnostics = RecoveryNoReturnInModel, "", nil, true, []string{}
	}
	count := func(values ...int) *Trace {
		run := &Trace{}
		for i, v := range values {
			run.States = append(run.States, "0"+string(rune('0'+v)))
			if i > 0 {
				run.Choices = append(run.Choices, "0"+string(rune('0'+(v-values[i-1])&1)))
			}
		}
		return run
	}
	for name, c := range map[string]struct {
		a      *Authority
		digest string
		change func(*Bundle)
	}{
		"exact bit missing":   {excluded, excludedDigest, func(b *Bundle) { noPath(b, &NoRun{ExactBits: []int{}}) }},
		"exact bit repeated":  {excluded, excludedDigest, func(b *Bundle) { noPath(b, &NoRun{ExactBits: []int{0, 0}}) }},
		"exact bit unsorted":  {excluded, excludedDigest, func(b *Bundle) { noPath(b, &NoRun{ExactBits: []int{1, 0}}) }},
		"exact bit too high":  {excluded, excludedDigest, func(b *Bundle) { noPath(b, &NoRun{ExactBits: []int{0, 2}}) }},
		"exact bit negative":  {excluded, excludedDigest, func(b *Bundle) { noPath(b, &NoRun{ExactBits: []int{-1, 0}}) }},
		"goal is reachable":   {reached, reachedDigest, func(b *Bundle) { noPath(b, every) }},
		"return is reachable": {far, farDigest, func(b *Bundle) { noReturn(b, every) }},
		"true, beside a false longer run": {excluded, excludedDigest, func(b *Bundle) {
			b.Search.LongerRun = &Trace{States: []string{"00", "01", "02", "01", "03"}, Choices: []string{"00", "01", "00", "01"}}
		}},
		"beside a longer run": {reached, reachedDigest, func(b *Bundle) { b.Search.NoRun = every }},
		"beside a run":        {found, foundDigest, func(b *Bundle) { b.Search.NoRun = every }},
		"beside a return":     {found, foundDigest, func(b *Bundle) { b.Search.Return.NoRun = every }},
		"longer run beside a solver's run": {reached, reachedDigest, func(b *Bundle) {
			b.Search.ForwardComplete, b.Search.Complete, b.Search.Status, b.Search.Queries[1].Status = false, false, SearchInconclusive, planning.SolveSAT
			b.Status, b.Complete, b.Diagnostics = StatusInconclusive, false, []string{"RUN_NOT_FULLY_VERIFIED"}
		}},
		"beside a solver's run": {excluded, excludedDigest, func(b *Bundle) { b.Search.ForwardComplete, b.Search.Queries[1].Status = false, planning.SolveSAT }},
		"without choices":       {fixed, fixedDigest, func(b *Bundle) { noPath(b, &NoRun{ExactBits: []int{}}) }},
		"skips a step":          {reached, reachedDigest, func(b *Bundle) { b.Search.LongerRun = count(0, 1, 3, 4, 5) }},
		"starts late":           {reached, reachedDigest, func(b *Bundle) { b.Search.LongerRun = count(1, 2, 3, 4, 5) }},
		"stops early":           {reached, reachedDigest, func(b *Bundle) { b.Search.LongerRun = count(0, 1, 2, 3, 4) }},
		"goes past the goal":    {reached, reachedDigest, func(b *Bundle) { b.Search.LongerRun = count(0, 1, 2, 3, 4, 5, 5) }},
		"within the limit": {found, foundDigest, func(b *Bundle) {
			b.Search.Forward, b.Search.Return, b.Search.LongerRun, b.Search.ForwardComplete, b.Search.Complete, b.Search.Status = nil, nil, count(0, 1), false, false, SearchInconclusive
			b.Search.Queries = b.Search.Queries[:1] // The solver stopped before it found the run.
			b.Status, b.ForwardVerified, b.RecoveryStatus, b.ReturnSteps, b.Complete, b.Diagnostics = StatusInconclusive, false, RecoveryUnknown, nil, false, []string{"RUN_NOT_FULLY_VERIFIED"}
		}},
		"return stops early": {far, farDigest, func(b *Bundle) { steps := 2; b.Search.Return.LongerRun, b.ReturnSteps = count(2, 3, 4), &steps }},
		"unfinished return called complete": {stuck, stuckDigest, func(b *Bundle) {
			b.Search.Return.Status, b.Search.Queries = ReturnUnknown, b.Search.Queries[:8]
		}},
		"return without a run": {excluded, excludedDigest, func(b *Bundle) { b.Search.Return = &Return{Status: ReturnUnknown, QueryIDs: []string{}, NoRun: every} }},
	} {
		raw := tamper(t, savedBundle(t, c.a, c.digest), c.change)
		if _, err := Verify(t.Context(), c.a, c.digest, "choices", raw); !isRejection(err, "BUNDLE_CLAIM_REJECTED") {
			t.Errorf("%s: %v", name, err)
		}
	}
	raw := tamper(t, savedBundle(t, excluded, excludedDigest), func(b *Bundle) { b.Search.NoRun = nil })
	if _, err := Verify(t.Context(), excluded, excludedDigest, "choices", raw); !isRejection(err, "BUNDLE_CLAIM_MISMATCH") {
		t.Errorf("status without its claim: %v", err)
	}
}

// Results saved before no_run and longer_run existed make weaker claims, which
// must still verify.
func TestVerifyAcceptsBundlesWithoutClaimsBeyondTheLimit(t *testing.T) {
	for name, authority := range map[string]func() (*Authority, string){
		"goal excluded":       func() (*Authority, string) { return coin(t, 3) },
		"goal beyond limit":   func() (*Authority, string) { return counter(t, false, 5, 0, 2, 0) },
		"no return":           func() (*Authority, string) { return counter(t, true, 7, 0, 7, 2) },
		"return beyond limit": func() (*Authority, string) { return counter(t, false, 2, 0, 2, 3) },
	} {
		a, digest := authority()
		raw := tamper(t, savedBundle(t, a, digest), func(b *Bundle) {
			b.Search.NoRun, b.Search.LongerRun = nil, nil
			if b.Search.Forward == nil {
				b.Status = StatusNoPathWithinBound
				return
			}
			b.Search.Return.NoRun, b.Search.Return.LongerRun = nil, nil
			b.RecoveryStatus, b.Reason, b.ReturnSteps, b.Complete, b.Diagnostics = RecoveryUnknown, ReasonChoicesNotEnumerated, nil, false, []string{"RUN_NOT_FULLY_VERIFIED"}
		})
		if strings.Contains(string(raw), "no_run") || strings.Contains(string(raw), "longer_run") {
			t.Fatal("the older format had neither field")
		}
		if _, err := Verify(t.Context(), a, digest, "choices", raw); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// boolean builds a system of one-bit cells. Each cell is a list of input cells and
// a function of their values and, last, one choice.
type boolean struct {
	inputs []int
	next   func(in []bool) bool
}

func booleanSystem(t *testing.T, cells []boolean) *system {
	t.Helper()
	m := Model{Bits: 1}
	for i, c := range cells {
		table := make([]bool, 2<<len(c.inputs))
		in := make([]bool, len(c.inputs)+1)
		for row := range table {
			for k := range in {
				in[k] = row>>k&1 == 1
			}
			table[row] = c.next(in)
		}
		m.Rules = append(m.Rules, Rule{Inputs: len(c.inputs), Choices: 1, Table: encodeBits(table)})
		m.Cells = append(m.Cells, Cell{Rule: i, Inputs: slices.Clone(c.inputs)})
	}
	s, err := newSystem(m)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func free(in []bool) bool { return in[len(in)-1] }

// The goal needs both free cells with both values, so either could be blamed. A
// saved claim must not depend on the order Go visits a map in.
func TestSettleIsRepeatable(t *testing.T) {
	s := booleanSystem(t, []boolean{
		{[]int{2, 3}, func(in []bool) bool { return in[0] && in[1] }},
		{[]int{2, 3}, func(in []bool) bool { return !in[0] && !in[1] }},
		{nil, free}, {nil, free},
	})
	target := s.target(automaton.Pattern{{Cell: 0}: true, {Cell: 1}: true})
	first, _, err := s.settle(t.Context(), make(automaton.State, 4), target, maxSetWork)
	if err != nil || first == nil {
		t.Fatalf("%+v %v", first, err)
	}
	for range 50 {
		again, _, err := s.settle(t.Context(), make(automaton.State, 4), target, maxSetWork)
		if err != nil || !slices.Equal(again.ExactBits, first.ExactBits) {
			t.Fatalf("exact bits %v, then %v: %v", first.ExactBits, again.ExactBits, err)
		}
	}
}

// Only the first pair of free cells decides this goal. The other 39 pairs give the
// search for a real run 2^39 ways to fail before it could try the first pair again.
func TestSettleBoundsItsSearchForARealRun(t *testing.T) {
	var cells []boolean
	for range 80 {
		cells = append(cells, boolean{nil, free})
	}
	for i := range 40 {
		cells = append(cells, boolean{[]int{2 * i, 2*i + 1}, func(in []bool) bool { return in[0] != in[1] }})
	}
	cells = append(cells, boolean{[]int{0, 1}, func(in []bool) bool { return in[0] == in[1] }})
	s := booleanSystem(t, cells)
	goal := automaton.Pattern{}
	for c := 80; c < len(cells); c++ {
		goal[automaton.Bit{Cell: c}] = true
	}
	noRun, longer, err := s.settle(t.Context(), make(automaton.State, len(cells)), s.target(goal), maxSetWork)
	if err != nil || longer != nil || noRun == nil || !slices.Equal(noRun.ExactBits, []int{0, 1, 80}) {
		t.Fatalf("%+v %+v %v", noRun, longer, err)
	}
}

// The widest cell uses every bit of a cellSet. The second cell shifts its bits
// along. The goal does not read it, so it must not keep the sets from closing.
func TestSetWalkCoversTheWidestCell(t *testing.T) {
	const bits = 16
	coin := make([]bool, 2*bits)
	coin[0], coin[bits+15] = true, true // Choice 0 sets bit 0, choice 1 sets bit 15.
	shift, inputs := make([]bool, bits<<12), []int{}
	for i := range 12 {
		inputs = append(inputs, bits+i)
		for row := range 1 << 12 {
			shift[row*bits+i+1] = row>>i&1 == 1
		}
	}
	s, err := newSystem(Model{Bits: bits, Rules: []Rule{{Choices: 1, Table: encodeBits(coin)}, {Inputs: 12, Table: encodeBits(shift)}}, Cells: []Cell{{Rule: 0, Inputs: []int{}}, {Rule: 1, Inputs: inputs}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.anything(); got != 1<<32-1 {
		t.Fatalf("anything is %#x", got)
	}
	start := make(automaton.State, 2*bits)
	low, high := automaton.Bit{Cell: 0, Index: 0}, automaton.Bit{Cell: 0, Index: 15}
	both := s.target(automaton.Pattern{low: true, high: true})
	noRun, longer, err := s.settle(t.Context(), start, both, maxSetWork)
	if err != nil || longer != nil || noRun == nil || len(noRun.ExactBits) != 1 {
		t.Fatalf("both sides: %+v %+v %v", noRun, longer, err)
	}
	if err := s.excludes(t.Context(), start, both, *noRun, 1000); err != nil {
		t.Fatalf("the unrelated cell was followed: %v", err)
	}
	noRun, longer, err = s.settle(t.Context(), start, s.target(automaton.Pattern{high: true}), maxSetWork)
	if err != nil || noRun != nil || longer == nil || len(longer.Choices) != 1 {
		t.Fatalf("one side: %+v %+v %v", noRun, longer, err)
	}
}

func TestSetWalkLimits(t *testing.T) {
	a, _ := counter(t, true, 7, 0, 7, 0)
	target := a.system.target(a.goal)
	noRun, longer, err := a.system.settle(t.Context(), a.start, target, 10)
	if noRun != nil || longer != nil || err != nil {
		t.Fatalf("an exhausted budget answered: %+v %+v %v", noRun, longer, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := a.system.settle(ctx, a.start, target, maxSetWork); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// One table of 4096 rows is over this budget before any set is stepped.
	wide, _ := choiceAuthority(t, 1, Rule{Choices: 12, Table: encodeBits(make([]bool, 1<<12))}, 1, 0, 0, 0)
	if err := wide.system.excludes(t.Context(), wide.start, wide.system.target(wide.goal), NoRun{}, 1000); !errors.Is(err, errSetWork) {
		t.Fatal(err)
	}
}

// The goal is reached after three steps, but keeping all free cells exact makes
// more sets than the budget allows. That proves nothing and refuses nothing.
func TestCertifyLeavesAnUnfinishedCheckOpen(t *testing.T) {
	var cells []boolean
	var every []int
	for c := range 11 {
		cells = append(cells, boolean{nil, free})
		every = append(every, c)
	}
	cells = append(cells, boolean{every, func(in []bool) bool { return !slices.Contains(in[:11], false) }}, boolean{[]int{11}, func(in []bool) bool { return in[0] }})
	a := &Authority{system: booleanSystem(t, cells), start: make(automaton.State, 13), baseline: make(automaton.State, 13), goal: automaton.Pattern{{Cell: 12}: true}}
	claim := NoRun{ExactBits: every}
	b, err := Certify(t.Context(), a, strings.Repeat("a", 64), run.SourceManifest{}, Result{NoRun: &claim, Status: SearchInconclusive})
	var refused *refusal
	if !errors.Is(err, errSetWork) || errors.As(err, &refused) || b.Status != StatusInconclusive || b.Complete {
		t.Fatalf("%s complete=%v: %v", b.Status, b.Complete, err)
	}
}

// Particles on this ring swap places but are never created, which only sets with
// every bit exact could show. The search must then say nothing beyond its limit.
func TestSearchSaysNothingWhenTheBudgetRunsOut(t *testing.T) {
	const cells = 32
	m := Model{Bits: 2, Rules: []Rule{{Inputs: 2, Choices: 1}}}
	var table, start, goal []bool
	for row := range 8 {
		right, left, swap := row&1 == 1, row>>1&1 == 1, row>>2 == 1
		if swap {
			right, left = left, right
		}
		table = append(table, right, left)
	}
	m.Rules[0].Table = encodeBits(table)
	for c := range cells {
		m.Cells = append(m.Cells, Cell{Rule: 0, Inputs: []int{(c + cells - 1) % cells * 2, (c+1)%cells*2 + 1}})
		start = append(start, c%2 == 0, false)
		goal = append(goal, c%2 == 0, c == 0)
	}
	raw, err := json.Marshal(Contract{SchemaVersion: Version, RequestID: "ring", SourceBinding: map[string]string{"synthetic:rules": strings.Repeat("a", 64)}, Assumptions: map[string]string{}, Model: m, Start: encodeBits(start), Goal: Pattern{Mask: encodeBits(goal), Value: encodeBits(goal)}, Baseline: encodeBits(start), ForwardLimit: 0, ReturnLimit: 0})
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewAuthority(raw, validation.Digest(raw))
	if err != nil {
		t.Fatal(err)
	}
	result, b, err := certified(t, a)
	if err != nil {
		t.Fatal(err)
	}
	if result.NoRun != nil || result.LongerRun != nil || b.Status != StatusNoPathWithinBound || !b.Complete {
		t.Fatalf("%s complete=%v: %+v %+v", b.Status, b.Complete, result.NoRun, result.LongerRun)
	}
}
