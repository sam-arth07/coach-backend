package jobs

import "testing"

func TestComputeReplyRateTier(t *testing.T) {
	tests := []struct {
		name                         string
		totalThreads, repliedThreads int64
		wantPercent                  int
		wantTier                     string
	}{
		{"zero threads defensive default", 0, 0, 0, "STANDARD"},
		{"all threads replied", 10, 10, 100, "RESPONSIVE"},
		{"no threads replied", 10, 0, 0, "STANDARD"},
		{"exactly at threshold is responsive", 5, 4, 80, "RESPONSIVE"},    // 4/5 = 80%
		{"just below threshold is standard", 25, 19, 76, "STANDARD"},      // 19/25 = 76%
		{"just above threshold is responsive", 100, 81, 81, "RESPONSIVE"}, // 81/100 = 81%
		{"rounds up across threshold", 6, 5, 83, "RESPONSIVE"},            // 5/6 = 83.33.. -> 83
		{"rounds down, stays standard", 3, 2, 67, "STANDARD"},             // 2/3 = 66.67.. -> 67
		{"half rounds away from zero", 8, 3, 38, "STANDARD"},              // 3/8 = 37.5 -> 38
		{"single thread, replied", 1, 1, 100, "RESPONSIVE"},
		{"single thread, not replied", 1, 0, 0, "STANDARD"},
		{"negative total is defensive default", -1, 0, 0, "STANDARD"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotPercent, gotTier := ComputeReplyRateTier(tt.totalThreads, tt.repliedThreads)
			if gotPercent != tt.wantPercent {
				t.Errorf("ComputeReplyRateTier(%d, %d) percent = %d, want %d",
					tt.totalThreads, tt.repliedThreads, gotPercent, tt.wantPercent)
			}
			if gotTier != tt.wantTier {
				t.Errorf("ComputeReplyRateTier(%d, %d) tier = %s, want %s",
					tt.totalThreads, tt.repliedThreads, gotTier, tt.wantTier)
			}
		})
	}
}

func TestResponsiveThresholdPercentIsDocumentedValue(t *testing.T) {
	// Guards against an accidental edit to the tunable constant going
	// unnoticed — if this legitimately changes, update it here deliberately.
	if ResponsiveThresholdPercent != 80 {
		t.Fatalf("ResponsiveThresholdPercent = %d, want 80 (update this test if the tunable is intentionally changed)", ResponsiveThresholdPercent)
	}
}
