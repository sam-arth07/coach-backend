package messaging

import (
	"net/http/httptest"
	"testing"
)

func TestPagination(t *testing.T) {
	tests := []struct {
		query                 string
		wantLimit, wantOffset int32
	}{
		{"", 20, 0},
		{"?limit=5&offset=40", 5, 40},
		{"?limit=500", 100, 0},
		// 2^32+1 used to wrap around to 1, and 2^31 to a negative offset.
		{"?limit=4294967297&offset=2147483648", 20, 0},
	}
	for _, tt := range tests {
		limit, offset := pagination(httptest.NewRequest("GET", "/me/threads"+tt.query, nil))
		if limit != tt.wantLimit || offset != tt.wantOffset {
			t.Errorf("pagination(%q) = (%d, %d), want (%d, %d)", tt.query, limit, offset, tt.wantLimit, tt.wantOffset)
		}
	}
}
