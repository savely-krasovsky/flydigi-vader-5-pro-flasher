package main

import "testing"

func TestIsolatedSIUSBTree(t *testing.T) {
	for _, tt := range []struct {
		entries []string
		target  string
		want    bool
	}{
		{[]string{"8-1", "8-1.3", "8-1.3:1.0", "8-1:1.0"}, "8-1.3", true},
		{[]string{"8-1", "8-1.3", "8-1.4"}, "8-1.3", false},
		{[]string{"8-1", "8-1.31"}, "8-1.3", false},
		{[]string{"8-1.3:1.0"}, "8-1.3:1.0", false},
		{[]string{"8-1.3"}, "", false},
	} {
		if got := isolatedSIUSBTree(tt.entries, tt.target); got != tt.want {
			t.Fatalf("isolation %v target %q = %v", tt.entries, tt.target, got)
		}
	}
}
