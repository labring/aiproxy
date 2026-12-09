//nolint:testpackage
package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/meta"
)

func benchChatRequestBody(imageKB int) string {
	var b strings.Builder

	b.WriteString(`{"model":"gpt-4o","messages":[{"role":"user","content":[`)
	b.WriteString(`{"type":"text","text":"describe the image"},`)
	b.WriteString(`{"type":"image_url","image_url":{"url":"data:image/png;base64,`)
	b.WriteString(strings.Repeat("aB9/", imageKB*250))
	b.WriteString(`"}}]}]}`)

	return b.String()
}

func BenchmarkConvertChatCompletionsRequest(b *testing.B) {
	body := benchChatRequestBody(500)

	// The body is cached once, the way the distributor leaves it for the
	// relay.
	req := httptest.NewRequestWithContext(
		b.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(body),
	)

	if _, err := common.GetRequestBodyReusable(req); err != nil {
		b.Fatal(err)
	}

	m := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o"}

	b.Run("passthrough", func(b *testing.B) {
		b.ReportAllocs()

		for range b.N {
			result, err := ConvertChatCompletionsRequest(m, req, false)
			if err != nil {
				b.Fatal(err)
			}

			if _, err := io.Copy(io.Discard, result.Body); err != nil {
				b.Fatal(err)
			}
		}
	})

	// The model of the request doesn't match the upstream one, so the
	// request has to be parsed and rewritten.
	b.Run("parsed", func(b *testing.B) {
		mapped := &meta.Meta{OriginModel: "gpt-4o", ActualModel: "gpt-4o-2024-11-20"}

		b.ReportAllocs()

		for range b.N {
			result, err := ConvertChatCompletionsRequest(mapped, req, false)
			if err != nil {
				b.Fatal(err)
			}

			if _, err := io.Copy(io.Discard, result.Body); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkConvertResponseRequest(b *testing.B) {
	body := `{"model":"gpt-5","input":"draw a cat","stream":true}`

	// The body is cached once, the way the distributor leaves it for the
	// relay.
	req := httptest.NewRequestWithContext(
		b.Context(),
		http.MethodPost,
		"/v1/responses",
		strings.NewReader(body),
	)

	if _, err := common.GetRequestBodyReusable(req); err != nil {
		b.Fatal(err)
	}

	m := &meta.Meta{OriginModel: "gpt-5", ActualModel: "gpt-5"}

	b.Run("passthrough", func(b *testing.B) {
		b.ReportAllocs()

		for range b.N {
			result, err := ConvertResponseRequest(m, req)
			if err != nil {
				b.Fatal(err)
			}

			if _, err := io.Copy(io.Discard, result.Body); err != nil {
				b.Fatal(err)
			}
		}
	})

	// The model of the request doesn't match the upstream one, so the
	// request has to be parsed and rewritten.
	b.Run("parsed", func(b *testing.B) {
		mapped := &meta.Meta{OriginModel: "gpt-5", ActualModel: "gpt-5.1"}

		b.ReportAllocs()

		for range b.N {
			result, err := ConvertResponseRequest(mapped, req)
			if err != nil {
				b.Fatal(err)
			}

			if _, err := io.Copy(io.Discard, result.Body); err != nil {
				b.Fatal(err)
			}
		}
	})
}
