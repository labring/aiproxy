package common_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/common"
)

// benchRequestBody carries an image as data url, which is the shape of a
// request that makes the cost of a decode visible.
func benchRequestBody(imageKB int) string {
	var b strings.Builder

	b.WriteString(`{"model":"gpt-4o","messages":[{"role":"user","content":[`)
	b.WriteString(`{"type":"text","text":"describe the image"},`)
	b.WriteString(`{"type":"image_url","image_url":{"url":"data:image/png;base64,`)
	b.WriteString(strings.Repeat("aB9/", imageKB*250))
	b.WriteString(`"}}]}]}`)

	return b.String()
}

func BenchmarkUnmarshalRequestReusable(b *testing.B) {
	b.Run("small", func(b *testing.B) {
		req := httptest.NewRequestWithContext(
			b.Context(),
			http.MethodPost,
			"/v1/chat/completions",
			strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}]}`),
		)
		b.ReportAllocs()

		for range b.N {
			var request struct {
				Model string `json:"model"`
			}

			if err := common.UnmarshalRequestReusable(req, &request); err != nil {
				b.Fatal(err)
			}

			if request.Model != "gpt-4o" {
				b.Fatal("wrong model")
			}
		}
	})

	b.Run("image-body", func(b *testing.B) {
		req := httptest.NewRequestWithContext(
			b.Context(),
			http.MethodPost,
			"/v1/chat/completions",
			strings.NewReader(benchRequestBody(500)),
		)
		b.ReportAllocs()

		for range b.N {
			var request struct {
				Model string `json:"model"`
			}

			if err := common.UnmarshalRequestReusable(req, &request); err != nil {
				b.Fatal(err)
			}
		}
	})
}
