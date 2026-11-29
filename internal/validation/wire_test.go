package validation

import "testing"

// TestWireValues pins the strings packages and receipts carry. Changing one
// changes the saved format: update the documentation and readers with it.
func TestWireValues(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{string(ReturnKindReturn), "return"},
		{string(ReturnKindNoReturn), "no_return"},
	} {
		if c.got != c.want {
			t.Errorf("constant for %q is %q", c.want, c.got)
		}
	}
}
