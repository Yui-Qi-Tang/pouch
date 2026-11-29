package planning

import "testing"

// TestWireValues pins the strings saved results carry. Changing one changes the
// saved format: update the documentation and readers with it.
func TestWireValues(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{string(SolveSAT), "SAT"},
		{string(SolveUNSAT), "UNSAT"},
		{string(SolveInconclusive), "INCONCLUSIVE"},
		{string(DirectionForward), "forward"},
		{string(DirectionReturn), "return"},
		{string(SearchFound), "FOUND"},
		{string(SearchNoPathWithinBound), "NO_PATH_WITHIN_BOUND"},
		{string(SearchInconclusive), "INCONCLUSIVE"},
		{string(ReturnUnknown), "UNKNOWN"},
		{string(ReturnFound), "RETURN_FOUND"},
		{string(ReturnNoneWithinBound), "NO_RETURN_WITHIN_BOUND"},
	} {
		if c.got != c.want {
			t.Errorf("constant for %q is %q", c.want, c.got)
		}
	}
}
