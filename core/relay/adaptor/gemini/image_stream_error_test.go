package gemini_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageStreamHandlerFailureAfterPartialImage(t *testing.T) {
	const (
		partial = `data: {"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"aW1n"}}]}}]}` +
			"\n\n"
		finish        = `data: {"candidates":[{"finishReason":"STOP"}]}` + "\n\n"
		upstreamError = `data: {"error":{"code":429,"message":"quota exhausted","status":"RESOURCE_EXHAUSTED"}}` +
			"\n\n"
	)

	for _, tt := range []struct {
		name      string
		body      io.ReadCloser
		wantError string
	}{
		{
			name:      "read error",
			body:      failingBody{data: strings.NewReader(partial)},
			wantError: `"message":"unexpected EOF"`,
		},
		{
			name:      "clean EOF before finish reason",
			body:      io.NopCloser(strings.NewReader(partial)),
			wantError: `"message":"stream ended before finishReason"`,
		},
		{
			name:      "done without finish reason",
			body:      io.NopCloser(strings.NewReader(partial + "data: [DONE]\n\n")),
			wantError: `"message":"stream ended before finishReason"`,
		},
		{
			name:      "upstream error",
			body:      io.NopCloser(strings.NewReader(partial + upstreamError)),
			wantError: `"code":"RESOURCE_EXHAUSTED","message":"quota exhausted"`,
		},
		{
			name: "read error after finish reason",
			body: failingBody{data: strings.NewReader(partial + finish)},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/images/generations",
				nil,
			)

			_, err := gemini.ImageHandler(
				&meta.Meta{Mode: mode.ImagesGenerations, ActualModel: "gemini-2.5-flash-image"},
				c,
				&http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"text/event-stream"}},
					Body:       tt.body,
				},
			)
			require.Nil(t, err)

			body := recorder.Body.String()
			assert.Contains(t, body, "image_generation.partial_image")

			if tt.wantError == "" {
				assert.Contains(t, body, "image_generation.completed")
				assert.NotContains(t, body, "event: error")
			} else {
				assert.NotContains(t, body, "image_generation.completed")
				assert.Equal(t, 1, strings.Count(body, "event: error"))
				assert.Contains(t, body, tt.wantError)
			}
		})
	}
}
