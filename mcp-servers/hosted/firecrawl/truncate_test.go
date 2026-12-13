//nolint:testpackage
package firecrawl

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestResultPreviewTruncationKeepsValidUTF8(t *testing.T) {
	// 3-byte runes put the 100-byte limit inside a rune.
	got := formatResults([]Document{{Markdown: strings.Repeat("中", 50)}})

	want := "Content: " + strings.Repeat("中", 33) + "..."
	if !strings.Contains(got, want) {
		t.Errorf("valid UTF-8: %v, got %q", utf8.ValidString(got), got)
	}
}
