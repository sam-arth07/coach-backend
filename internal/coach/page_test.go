package coach

import (
	"strings"
	"testing"
)

// A server error must not read as if the coach had left.
func TestPageForAFailureAsksToTryAgain(t *testing.T) {
	var b strings.Builder
	if err := pageTemplate.Execute(&b, page{Failed: true}); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); !strings.Contains(got, "try again") || strings.Contains(got, "may have left") {
		t.Errorf("page = %s", got)
	}
}
