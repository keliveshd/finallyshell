package ai

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// What goes into the conversation is cut at a size the next request can
// carry, on a rune boundary, and says it was cut.
func TestClipForHistory(t *testing.T) {
	small := "a small output"
	if got := ClipForHistory(small); got != small {
		t.Fatalf("a small output was changed to %q", got)
	}
	// A rune straddling the limit must not be split in two.
	big := strings.Repeat("é", historyLimit) // two bytes each
	got := ClipForHistory(big)
	if len(got) <= historyLimit {
		t.Fatalf("a large output was not cut at %d bytes", len(got))
	}
	if !utf8.ValidString(got) {
		t.Fatal("the cut left half a rune")
	}
	if !strings.HasSuffix(got, "[output truncated for the conversation]") {
		t.Fatalf("the cut does not say so: %q", got[len(got)-40:])
	}
}
