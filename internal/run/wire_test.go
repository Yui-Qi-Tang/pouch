package run

import "testing"

// TestWireValues pins the strings bundles carry. Changing one changes the saved
// format: update the documentation and readers with it.
func TestWireValues(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{string(StatusFound), "FOUND"},
		{string(StatusNoPathWithinBound), "NO_PATH_WITHIN_BOUND"},
		{string(StatusNoPathInModel), "NO_PATH_IN_MODEL"},
		{string(StatusInconclusive), "INCONCLUSIVE"},
		{string(StatusRejected), "REJECTED"},
		{string(RecoveryReturnVerified), "RETURN_VERIFIED"},
		{string(RecoveryNoReturnInModel), "NO_RETURN_IN_MODEL"},
		{string(RecoveryUnknown), "UNKNOWN"},
		{string(ReasonStateBudgetExhausted), "STATE_BUDGET_EXHAUSTED"},
		{string(ReasonReturnExistsBeyondSearchBound), "RETURN_EXISTS_BEYOND_SEARCH_BOUND"},
		{string(ReasonReturnSearchIncomplete), "RETURN_SEARCH_INCOMPLETE"},
		{string(ReasonReturnSearchNotCompleted), "RETURN_SEARCH_NOT_COMPLETED"},
		{string(ReasonPackageSizeLimit), "PACKAGE_SIZE_LIMIT"},
	} {
		if c.got != c.want {
			t.Errorf("constant for %q is %q", c.want, c.got)
		}
	}
}
