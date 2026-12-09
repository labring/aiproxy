//nolint:testpackage
package openai

import (
	"strings"
	"testing"

	intertiktoken "github.com/labring/aiproxy/core/common/tiktoken"
)

func TestApproximateTokenNum(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		text string
		want int64
	}{
		{"empty", "", 0},
		{"ascii floor", "ab", 1},
		{"ascii exact", "abcd", 1},
		{"ascii ceil", "abcde", 2},
		{"cjk one per char", "你好世界", 4},
		{
			"mixed",
			"用 Go 写一个 HTTP 服务",
			int64(len([]rune("用写一个服务"))) + // CJK characters
				(int64(len([]rune(" Go  HTTP ")))+3)/4, // other text
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := approximateTokenNum(tt.text); got != tt.want {
				t.Errorf("approximateTokenNum(%q) = %d, want %d", tt.text, got, tt.want)
			}
		})
	}
}

// BenchmarkCountTokenText compares the default approximate counting with the
// precise BPE counting that PreciseTokenCount enables.
func BenchmarkCountTokenText(b *testing.B) {
	english := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 500)
	chinese := strings.Repeat("今天天气很好，我们去公园散步吧。", 500)

	for _, text := range []struct {
		name string
		text string
	}{
		{"english-22KB", english},
		{"chinese-19KB", chinese},
	} {
		b.Run(text.name+"/approx", func(b *testing.B) {
			b.ReportAllocs()

			for range b.N {
				if n := approximateTokenNum(text.text); n <= 0 {
					b.Fatal("zero tokens")
				}
			}
		})

		b.Run(text.name+"/precise", func(b *testing.B) {
			b.ReportAllocs()

			encoder := intertiktoken.GetTokenEncoder("gpt-4o")

			for range b.N {
				if n := getTokenNum(encoder, text.text); n <= 0 {
					b.Fatal("zero tokens")
				}
			}
		})
	}
}
