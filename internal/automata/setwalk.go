package automata

import (
	"context"
	"errors"
	"iter"
	"maps"
	"slices"

	"github.com/Yui-Qi-Tang/calx/automaton"
)

// maxSetWork bounds one question about runs of every length, counted roughly in
// cells and table rows visited. It is a second or two of work, and keeps the sets
// within a few hundred megabytes.
const maxSetWork = 100_000_000

// setOverhead is the work charged for a set besides its cells, because the memory
// around a set outweighs a small one.
const setOverhead = 50

// errSetWork reports a set walk stopped at its budget. It is a resource limit, not
// evidence about any run.
var errSetWork = errors.New("state set budget exhausted")

// cellSet holds the values each bit of a cell may take. Bit i of the low half
// means that bit i may be 0, and bit i of the high half that it may be 1.
type cellSet uint32

// may is the cellSet that lets one bit take one value.
func may(index int, value bool) cellSet {
	if value {
		index += 16
	}
	return 1 << index
}

// stateSet is every state whose bits each take an allowed value.
type stateSet []cellSet

func (s stateSet) allows(b automaton.Bit, value bool) bool {
	return s[b.Cell]&may(b.Index, value) != 0
}

func (s *system) singleton(state automaton.State) stateSet {
	set := make(stateSet, len(s.cells))
	for i, value := range state {
		set[i/s.bits] |= may(i%s.bits, value)
	}
	return set
}

// target holds only the values that a goal needs, so a set admits a state of the
// goal exactly when it contains the target.
func (s *system) target(goal automaton.Pattern) stateSet {
	set := make(stateSet, len(s.cells))
	for b, value := range goal {
		set[b.Cell] |= may(b.Index, value)
	}
	return set
}

func (s *system) anything() cellSet {
	all := cellSet(1)<<s.bits - 1
	return all | all<<16
}

// setWalk follows every run of a system with choices at once, where walk can only
// follow a single run. It steps sets of states. Since a set treats its bits as
// independent, a step can add states that no run reaches, but it never drops one
// that a run does reach. Bits in exact have a single value in each set, which
// keeps the connection between them and the other bits. Cells that the target does
// not depend on stay open, whatever exact says about them.
type setWalk struct {
	system *system
	exact  []uint16            // Per cell.
	output map[*table][]uint16 // Per row.
	next   map[nextKey][]cellSet
	work   int
	limit  int
}

// setNode is one set of a walk. Its states come from sets one step earlier.
type setNode struct {
	set  stateSet
	from []int
}

type nextKey struct {
	rule  *table
	in    uint32 // Two bits per input: may be 0, may be 1.
	exact uint16
}

func (s *system) newSetWalk(limit int) *setWalk {
	w := &setWalk{system: s, exact: make([]uint16, len(s.cells)), output: map[*table][]uint16{}, next: map[nextKey][]cellSet{}, limit: limit}
	for _, c := range s.cells {
		if w.output[c.rule] != nil {
			continue
		}
		rows := make([]uint16, len(c.rule.output)/s.bits)
		for i, one := range c.rule.output {
			if one {
				rows[i/s.bits] |= 1 << (i % s.bits)
			}
		}
		w.output[c.rule] = rows
	}
	return w
}

// spend counts work and reports a cancelled context or an exhausted budget.
func (w *setWalk) spend(ctx context.Context, n int) error {
	if w.work += n; w.work > w.limit {
		return errSetWork
	}
	return ctx.Err()
}

// explore steps start until every new set lies inside an earlier one. It returns
// -1 when no set admits the target, so that no run of any length reaches it.
// Otherwise it returns the index of the first set that does.
//
// Saved claims depend on what it merges and leaves open. Coarser sets would still
// be sound, but could refuse the exact bits of an older bundle.
func (w *setWalk) explore(ctx context.Context, start automaton.State, target stateSet) ([]setNode, int, error) {
	matters := w.system.influences(target)
	first := w.system.singleton(start)
	for c := range first {
		if !matters[c] {
			first[c] = w.system.anything()
		}
	}
	nodes := []setNode{{set: first}}
	// Only sets with equal exact bits can contain each other.
	alike := map[string][]int{w.key(first): {0}}
	for begin, end := 0, 1; begin < end; begin, end = end, len(nodes) {
		for i := begin; i < end; i++ {
			if w.contains(nodes[i].set, target) {
				return nodes, i, nil
			}
		}
		// New sets with equal exact bits are merged. A union still covers both and
		// only loses some connections between bits that are not exact.
		merged := map[string]int{}
		for i := begin; i < end; i++ {
			next, err := w.step(ctx, nodes[i].set, matters)
			if err != nil {
				return nil, 0, err
			}
			for set := range combinations(next) {
				if err := w.spend(ctx, setOverhead+2*len(set)); err != nil {
					return nil, 0, err
				}
				key := w.key(set)
				if slices.ContainsFunc(alike[key], func(j int) bool { return w.contains(nodes[j].set, set) }) {
					continue
				}
				j, ok := merged[key]
				if !ok {
					merged[key] = len(nodes)
					nodes = append(nodes, setNode{set, []int{i}})
					continue
				}
				for c := range set {
					nodes[j].set[c] |= set[c]
				}
				nodes[j].from = append(nodes[j].from, i)
			}
		}
		for key, i := range merged {
			alike[key] = append(alike[key], i)
		}
	}
	return nodes, -1, nil
}

// influences marks the cells that a target reads, directly or through other cells.
func (s *system) influences(target stateSet) []bool {
	marked := make([]bool, len(s.cells))
	var queue []int
	mark := func(c int) {
		if !marked[c] {
			marked[c] = true
			queue = append(queue, c)
		}
	}
	for c, needs := range target {
		if needs != 0 {
			mark(c)
		}
	}
	for len(queue) > 0 {
		c := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, b := range s.cells[c].inputs {
			mark(b.Cell)
		}
	}
	return marked
}

func (w *setWalk) contains(outer, inner stateSet) bool {
	for c := range outer {
		if inner[c]&^outer[c] != 0 {
			w.work += c + 1
			return false
		}
	}
	w.work += len(outer)
	return true
}

// key spells the exact bits of a set.
func (w *setWalk) key(set stateSet) string {
	var key []byte
	for c, exact := range w.exact {
		if exact != 0 {
			ones := uint16(set[c]>>16) & exact
			key = append(key, byte(ones), byte(ones>>8))
		}
	}
	return string(key)
}

// step lists what each cell can become one step after a set. A cell that cannot
// affect the target may hold anything. Otherwise an unrelated counter, for
// example, would make every step look new.
func (w *setWalk) step(ctx context.Context, from stateSet, matters []bool) ([][]cellSet, error) {
	next := make([][]cellSet, len(from))
	open := []cellSet{w.system.anything()}
	for c := range next {
		next[c] = open
		if matters[c] {
			var err error
			if next[c], err = w.successors(ctx, c, from); err != nil {
				return nil, err
			}
		}
	}
	return next, nil
}

// successors lists what a cell can become after one step from the set: one entry
// per value of its exact bits, covering every input the set allows and every choice.
func (w *setWalk) successors(ctx context.Context, cell int, from stateSet) ([]cellSet, error) {
	wired := w.system.cells[cell]
	key := nextKey{rule: wired.rule, exact: w.exact[cell]}
	for i, b := range wired.inputs {
		if from.allows(b, false) {
			key.in |= 1 << (2 * i)
		}
		if from.allows(b, true) {
			key.in |= 2 << (2 * i)
		}
	}
	if found, ok := w.next[key]; ok {
		return found, nil
	}
	if err := w.spend(ctx, len(w.output[wired.rule])); err != nil {
		return nil, err
	}
	all := uint16(1)<<w.system.bits - 1
	byExact := map[uint16]cellSet{}
	for row, out := range w.output[wired.rule] {
		allowed := true
		for i := range wired.inputs {
			allowed = allowed && key.in>>(2*i+row>>i&1)&1 == 1
		}
		if allowed {
			byExact[out&key.exact] |= cellSet(all&^out) | cellSet(out)<<16
		}
	}
	found := make([]cellSet, 0, len(byExact))
	for _, exact := range slices.Sorted(maps.Keys(byExact)) {
		found = append(found, byExact[exact])
	}
	w.next[key] = found
	return found, nil
}

// combinations yields one set for every way to pick an entry for each cell.
// Together they hold every state that the entries allow.
func combinations(next [][]cellSet) iter.Seq[stateSet] {
	return func(yield func(stateSet) bool) {
		pick := make([]int, len(next))
		for c := 0; c < len(next); {
			set := make(stateSet, len(next))
			for i := range set {
				set[i] = next[i][pick[i]]
			}
			if !yield(set) {
				return
			}
			for c = 0; c < len(next); c++ {
				if pick[c]++; pick[c] < len(next[c]) {
					break
				}
				pick[c] = 0
			}
		}
	}
}

// excludes checks a NoRun without searching for its bits: state sets that keep
// them exact must close without admitting the target.
func (s *system) excludes(ctx context.Context, start automaton.State, target stateSet, claim NoRun, limit int) error {
	w := s.newSetWalk(limit)
	last := -1
	for _, address := range claim.ExactBits {
		if address <= last || address >= len(s.cells)*s.bits {
			return refuse(errors.New("exact bits are not increasing state bit addresses"))
		}
		w.exact[address/s.bits] |= 1 << (address % s.bits)
		last = address
	}
	_, hit, err := w.explore(ctx, start, target)
	if err != nil {
		return err
	}
	if hit >= 0 {
		return refuse(errors.New("state sets do not exclude the target"))
	}
	return nil
}
