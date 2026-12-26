package automata

import (
	"context"
	"errors"
	"math/bits"
	"slices"

	"github.com/Yui-Qi-Tang/calx/automaton"
)

// maxClashes bounds the search for table rows behind one step between sets.
// Reaching it can only make more bits exact than necessary.
const maxClashes = 20_000

// settle answers what a length limit leaves open: it returns a run from start to
// the target, or bits whose exact values are enough to show that no run of any
// length exists. It returns neither when its budget runs out. Certify checks both
// answers without this file.
//
// It starts with no exact bits. Each time the state sets seem to reach the target,
// it looks for a real run behind them. If it finds none, some needed values exclude
// each other, and settle keeps one of their bits exact from then on.
func (s *system) settle(ctx context.Context, start automaton.State, target stateSet, limit int) (*NoRun, *Trace, error) {
	w := s.newSetWalk(limit)
	for {
		nodes, hit, err := w.explore(ctx, start, target)
		if err == nil && hit < 0 {
			return &NoRun{ExactBits: w.trim(ctx, start, target)}, nil, nil
		}
		var choices [][]bool
		var clash automaton.Bit
		if err == nil {
			choices, clash, err = w.follow(ctx, nodes, hit, target)
		}
		if errors.Is(err, errSetWork) {
			return nil, nil, nil
		}
		if err != nil {
			return nil, nil, err
		}
		if choices == nil {
			w.exact[clash.Cell] |= 1 << clash.Index
			continue
		}
		run := automaton.Trajectory{States: []automaton.State{start}, Choices: choices}
		for _, c := range choices {
			run.States = append(run.States, s.step(run.States[len(run.States)-1], c))
		}
		trace := encodeTrace(run)
		return nil, &trace, nil
	}
}

// trim drops exact bits that later ones made unnecessary, while the budget lasts,
// and returns the rest as state bit addresses in increasing order. A smaller choice
// may still exist.
func (w *setWalk) trim(ctx context.Context, start automaton.State, target stateSet) []int {
	addresses := []int{}
	for c := range w.exact {
		for i := range w.system.bits {
			if w.exact[c]>>i&1 == 0 {
				continue
			}
			w.exact[c] &^= 1 << i
			if _, hit, err := w.explore(ctx, start, target); err != nil || hit >= 0 {
				w.exact[c] |= 1 << i
				addresses = append(addresses, c*w.system.bits+i)
			}
		}
	}
	return addresses
}

// follow looks for a real run behind the set that explore stopped at. It walks
// backwards from the target and picks, at each step, an earlier set and table rows
// that produce the needed bits. It returns the choices of that run, or nil and a
// bit to keep exact. That bit is not exact yet, because every set knows its exact
// bits. Since follow never revises an earlier step, it can miss
// a run, which only costs more exact bits.
func (w *setWalk) follow(ctx context.Context, nodes []setNode, at int, target stateSet) ([][]bool, automaton.Bit, error) {
	need := slices.Clone(target)
	choices := [][]bool{}
	for at != 0 {
		for c, exact := range w.exact {
			need[c] |= nodes[at].set[c] & (cellSet(exact) | cellSet(exact)<<16)
		}
		clashes := map[automaton.Bit]int{}
		var rows map[int]int
		for _, from := range nodes[at].from {
			found, inputs, clash, err := w.support(ctx, nodes[from].set, need)
			if err != nil {
				return nil, clash, err
			}
			if found != nil {
				rows, need, at = found, inputs, from
				break
			}
			clashes[clash]++
		}
		if rows == nil {
			return nil, mostFrequent(clashes), nil
		}
		var step []bool
		for c, cell := range w.system.cells {
			for i := range cell.rule.choices {
				step = append(step, rows[c]>>(cell.rule.inputs+i)&1 == 1)
			}
		}
		choices = append(choices, step)
	}
	slices.Reverse(choices)
	return choices, automaton.Bit{}, nil
}

// mostFrequent breaks a tie by taking the lowest bit, since map order is random and
// a saved claim must not depend on it.
func mostFrequent(counts map[automaton.Bit]int) automaton.Bit {
	var most automaton.Bit
	for b, n := range counts {
		lower := b.Cell < most.Cell || b.Cell == most.Cell && b.Index < most.Index
		if n > counts[most] || n == counts[most] && lower {
			most = b
		}
	}
	return most
}

// support picks one table row for each cell with needed bits, so that the set
// before the step allows the row and the row produces those bits. Rows must agree
// on the inputs they share. It returns the rows by cell and the inputs they rely
// on. When it finds no such rows, it returns nil and the bit they disagreed on most.
func (w *setWalk) support(ctx context.Context, from, need stateSet) (map[int]int, stateSet, automaton.Bit, error) {
	var cells []int
	candidates := map[int][]int{}
	for c, want := range need {
		if want == 0 {
			continue
		}
		cells = append(cells, c)
		if err := w.spend(ctx, len(w.output[w.system.cells[c].rule])); err != nil {
			return nil, nil, automaton.Bit{}, err
		}
		mask, value := uint16(want|want>>16), uint16(want>>16)
		if candidates[c] = w.producers(c, from, mask, value); len(candidates[c]) > 0 {
			continue
		}
		// Some needed bits exclude each other. At least one of them is not exact,
		// because some row gives all the exact bits.
		return nil, nil, automaton.Bit{Cell: c, Index: bits.TrailingZeros16(mask &^ w.exact[c])}, nil
	}
	// Cells with few rows go first, because a wrong pick there shows soonest.
	slices.SortStableFunc(cells, func(a, b int) int { return len(candidates[a]) - len(candidates[b]) })
	rows, inputs := map[int]int{}, make(stateSet, len(need))
	clashes, total := map[automaton.Bit]int{}, 0
	tried, added := make([]int, len(cells)), make([][]automaton.Bit, len(cells))
	i := 0
	for i >= 0 && i < len(cells) && total <= maxClashes {
		if err := w.spend(ctx, 1); err != nil {
			return nil, nil, automaton.Bit{}, err
		}
		c := cells[i]
		for _, b := range added[i] {
			inputs[b.Cell] &^= may(b.Index, false) | may(b.Index, true)
		}
		added[i] = nil
		if tried[i] == len(candidates[c]) {
			tried[i] = 0
			i--
			continue
		}
		rows[c] = candidates[c][tried[i]]
		tried[i]++
		fits := true
		for k, b := range w.system.cells[c].inputs {
			value := rows[c]>>k&1 == 1
			switch {
			case !from.allows(b, !value) || inputs.allows(b, value):
				// The set knows this bit, or another row needs the same value.
			case inputs.allows(b, !value):
				clashes[b]++
				fits = false
			default:
				inputs[b.Cell] |= may(b.Index, value)
				added[i] = append(added[i], b)
			}
		}
		if fits {
			i++
		} else {
			total++
		}
	}
	if i < len(cells) {
		return nil, nil, mostFrequent(clashes), nil
	}
	return rows, inputs, automaton.Bit{}, nil
}

// producers lists rows that the set allows and that give a cell the masked bits,
// keeping one row for each input value.
func (w *setWalk) producers(cell int, from stateSet, mask, value uint16) []int {
	wired := w.system.cells[cell]
	seen := map[int]bool{}
	var found []int
	for row, out := range w.output[wired.rule] {
		in := row & (1<<wired.rule.inputs - 1)
		if out&mask != value || seen[in] {
			continue
		}
		allowed := true
		for i, b := range wired.inputs {
			allowed = allowed && from.allows(b, in>>i&1 == 1)
		}
		if allowed {
			seen[in] = true
			found = append(found, row)
		}
	}
	return found
}
