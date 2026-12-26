package automata

import (
	"testing"

	"github.com/Yui-Qi-Tang/pouch/internal/planning"
	"github.com/Yui-Qi-Tang/pouch/internal/run"
)

// TestWireValues pins the strings automaton bundles carry. Changing one changes
// the saved format: update the documentation and readers with it.
func TestWireValues(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{string(SearchFound), "FOUND"},
		{string(SearchNoPathWithinBound), "NO_PATH_WITHIN_BOUND"},
		{string(SearchInconclusive), "INCONCLUSIVE"},
		{string(ReturnUnknown), "UNKNOWN"},
		{string(ReturnFound), "RETURN_FOUND"},
		{string(ReturnNoneWithinBound), "NO_RETURN_WITHIN_BOUND"},
		{string(StatusFound), "FOUND"},
		{string(StatusNoPathWithinBound), "NO_PATH_WITHIN_BOUND"},
		{string(StatusNoPathInModel), "NO_PATH_IN_MODEL"},
		{string(StatusInconclusive), "INCONCLUSIVE"},
		{string(StatusRejected), "REJECTED"},
		{string(RecoveryReturnVerified), "RETURN_VERIFIED"},
		{string(RecoveryNoReturnInModel), "NO_RETURN_IN_MODEL"},
		{string(RecoveryUnknown), "UNKNOWN"},
		{string(ReasonReturnSearchIncomplete), "RETURN_SEARCH_INCOMPLETE"},
		{string(ReasonChoicesNotEnumerated), "CHOICES_NOT_ENUMERATED"},
		{string(ReasonReturnExistsBeyondSearchBound), "RETURN_EXISTS_BEYOND_SEARCH_BOUND"},
		{string(ReasonOrbitNotClosed), "ORBIT_NOT_CLOSED"},
		{SATProofsNotRetained, "SAT_PROOFS_NOT_RETAINED"},
	} {
		if c.got != c.want {
			t.Errorf("constant for %q is %q", c.want, c.got)
		}
	}
}

// TestValuesSharedWithFiniteModels keeps the outcomes that automaton and
// finite-model results share spelled the same way, since readers treat them
// alike. Each package defines its own constants, so nothing else ties them.
func TestValuesSharedWithFiniteModels(t *testing.T) {
	for _, c := range []struct{ name, automaton, finite string }{
		{"search found", string(SearchFound), string(planning.SearchFound)},
		{"search no path within bound", string(SearchNoPathWithinBound), string(planning.SearchNoPathWithinBound)},
		{"search inconclusive", string(SearchInconclusive), string(planning.SearchInconclusive)},
		{"return unknown", string(ReturnUnknown), string(planning.ReturnUnknown)},
		{"return found", string(ReturnFound), string(planning.ReturnFound)},
		{"return none within bound", string(ReturnNoneWithinBound), string(planning.ReturnNoneWithinBound)},
		{"status found", string(StatusFound), string(run.StatusFound)},
		{"status no path within bound", string(StatusNoPathWithinBound), string(run.StatusNoPathWithinBound)},
		{"status no path in model", string(StatusNoPathInModel), string(run.StatusNoPathInModel)},
		{"status inconclusive", string(StatusInconclusive), string(run.StatusInconclusive)},
		{"status rejected", string(StatusRejected), string(run.StatusRejected)},
		{"recovery return verified", string(RecoveryReturnVerified), string(run.RecoveryReturnVerified)},
		{"recovery no return in model", string(RecoveryNoReturnInModel), string(run.RecoveryNoReturnInModel)},
		{"recovery unknown", string(RecoveryUnknown), string(run.RecoveryUnknown)},
		{"reason return search incomplete", string(ReasonReturnSearchIncomplete), string(run.ReasonReturnSearchIncomplete)},
		{"reason return beyond bound", string(ReasonReturnExistsBeyondSearchBound), string(run.ReasonReturnExistsBeyondSearchBound)},
	} {
		if c.automaton != c.finite {
			t.Errorf("%s: automaton %q, finite model %q", c.name, c.automaton, c.finite)
		}
	}
}
