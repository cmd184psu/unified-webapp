package api

import "testing"

func TestPeerCapacityParsersDistinguishZeroAndUnknown(t *testing.T) {
	for _, input := range []string{"", "unavailable", "NaN", "-1", "+Inf"} {
		if got := parseHostLoad(input); got != nil {
			t.Errorf("load for %q = %v, want unknown", input, *got)
		}
	}
	if got := parseHostLoad("{ 0.00 1.20 1.00 }"); got == nil || *got != 0 {
		t.Fatal("valid zero load must be distinguishable from unavailable load")
	}
	if got := parseHostLoad("7.25 2.00 1.00 2/110 33"); got == nil || *got != 7.25 {
		t.Fatal("Linux load sample did not parse")
	}
}
