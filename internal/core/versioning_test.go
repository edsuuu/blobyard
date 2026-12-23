package core

import "testing"

func TestVersioningRules(t *testing.T) {
	tests := []struct {
		state        string
		replacesNull bool
		leavesMarker bool
	}{
		{state: "", replacesNull: true},
		{state: VersioningEnabled, leavesMarker: true},
		{state: VersioningSuspended, replacesNull: true, leavesMarker: true},
	}
	for _, tt := range tests {
		if got := ReplacesNull(tt.state); got != tt.replacesNull {
			t.Errorf("ReplacesNull(%q) = %v", tt.state, got)
		}
		if got := LeavesMarker(tt.state); got != tt.leavesMarker {
			t.Errorf("LeavesMarker(%q) = %v", tt.state, got)
		}
	}
}
