//nolint:testpackage
package tavily

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCrawlPreviewTruncationKeepsValidUTF8(t *testing.T) {
	// 3-byte runes put the 200-byte limit inside a rune.
	got := (&Server{}).formatCrawlResults(CrawlResponse{
		Results: []CrawlResult{{RawContent: strings.Repeat("中", 100)}},
	})

	want := "Content: " + strings.Repeat("中", 66) + "..."
	if !strings.HasSuffix(got, want) {
		t.Errorf("valid UTF-8: %v, got %q", utf8.ValidString(got), got)
	}
}
