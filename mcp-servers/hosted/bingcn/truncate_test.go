//nolint:testpackage
package bingcn

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"
)

func TestSnippetTruncationKeepsValidUTF8(t *testing.T) {
	// One ASCII byte followed by 3-byte runes puts the 150-byte limit inside a rune.
	text := "a" + strings.Repeat("中", 100)

	doc, err := goquery.NewDocumentFromReader(strings.NewReader("<li>" + text + "</li>"))
	if err != nil {
		t.Fatal(err)
	}

	got := (&SearchEngine{}).extractSnippet(doc.Find("li"), "")
	if want := "a" + strings.Repeat("中", 49) + "..."; got != want {
		t.Errorf("valid UTF-8: %v, got %q", utf8.ValidString(got), got)
	}
}

func TestWebpageTruncationKeepsValidUTF8(t *testing.T) {
	got, err := (&WebpageFetcher{}).extractContent(
		"a"+strings.Repeat("中", 10),
		FetchOptions{MaxLength: 12},
	)
	if err != nil {
		t.Fatal(err)
	}

	if want := "a中中中... (内容已截断)"; got.Content != want {
		t.Errorf("valid UTF-8: %v, got %q", utf8.ValidString(got.Content), got.Content)
	}
}
