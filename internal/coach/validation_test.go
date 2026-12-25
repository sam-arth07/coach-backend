package coach

import (
	"math"
	"net/http/httptest"
	"testing"
)

func TestValidateProfileWriteRejectsNumbersTooLargeForTheDatabase(t *testing.T) {
	tooLarge := math.MaxInt32 + 1
	largest := math.MaxInt32

	tests := []struct {
		name    string
		profile CoachProfile
		wantErr bool
	}{
		{"largest price fits", CoachProfile{PricePerSession: &largest}, false},
		{"pricePerSession", CoachProfile{PricePerSession: &tooLarge}, true},
		{"experienceYears", CoachProfile{ExperienceYears: &tooLarge}, true},
		{"hourlyPrice", CoachProfile{Packages: []SessionPackage{{HourlyPrice: tooLarge}}}, true},
		{"monthlyPrice", CoachProfile{Packages: []SessionPackage{{MonthlyPrice: tooLarge}}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := validateProfileWrite(coachProfileUpdate{CoachProfile: tt.profile}); (err != nil) != tt.wantErr {
				t.Errorf("validateProfileWrite() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestToInt32Clamps(t *testing.T) {
	for in, want := range map[int]int32{
		-1: -1, 42: 42, math.MaxInt32 + 1: math.MaxInt32, math.MinInt32 - 1: math.MinInt32,
	} {
		if got := toInt32(in); got != want {
			t.Errorf("toInt32(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestParseLimitOffsetHugeOffsetStaysPositive(t *testing.T) {
	_, offset := parseLimitOffset(httptest.NewRequest("GET", "/coaches?offset=4294967297", nil))
	if got := toInt32(offset); got != math.MaxInt32 {
		t.Errorf("offset = %d, want it past the end of any list", got)
	}
}
