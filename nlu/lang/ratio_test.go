package lang

import (
	"math"
	"testing"
)

// The numbers are those of SequenceMatcher(None, a, b).ratio() in Python 3.14.
func TestRatio(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want float64
	}{
		{"sofia", "safia", 0.8},
		{"bennet", "bennett", 0.9230769230769231},
		{"priya", "priener", 0.5},
		{"osofia", "safia", 0.7272727272727273},
		{"perfect", "peter", 0.5},
		{"abcabc", "bcabca", 0.8333333333333334},
		{"mariana", "anamaria", 0.6666666666666666},
		{"dana", "adnan", 0.6666666666666666},
		{"sofía", "sofia", 0.8},
		{"nguyen", "win", 0.2222222222222222},
		{"", "ana", 0},
		{"ana", "ana", 1},
	} {
		if got := ratio(c.a, c.b); math.Abs(got-c.want) > 1e-12 {
			t.Errorf("ratio(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
