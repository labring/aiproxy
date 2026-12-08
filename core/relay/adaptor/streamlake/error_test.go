//nolint:testpackage,bodyclose // synthetic in-memory responses; the handlers under test close the body
package streamlake

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func failedResponse(statusCode int, body string) *http.Response {
	return &http.Response{
		StatusCode: statusCode,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestErrorHandlerSystemUnsafe(t *testing.T) {
	resp := failedResponse(
		http.StatusForbidden,
		`{"error":{"code":"system_unsafe","message":"the content of system field is invalid","type":"Forbidden"}}`,
	)

	err := ErrorHandler(&meta.Meta{Mode: mode.ChatCompletions}, resp)
	if err.StatusCode() != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, err.StatusCode())
	}
}

func TestAdaptorDoResponseUsesStreamlakeErrorHandler(t *testing.T) {
	adaptor := &Adaptor{}
	m := meta.NewMeta(
		&coremodel.Channel{BaseURL: "https://wanqing.streamlakeapi.com/api/gateway/v1/endpoints"},
		mode.ChatCompletions,
		"deepseek-v3.1",
		coremodel.ModelConfig{},
	)
	resp := failedResponse(
		http.StatusForbidden,
		`{"error":{"code":"system_unsafe","message":"the content of system field is invalid","type":"Forbidden"}}`,
	)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	_, err := adaptor.DoResponse(m, nil, c, resp)
	if err == nil {
		t.Fatal("expected streamlake error")
	}

	if err.StatusCode() != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, err.StatusCode())
	}
}

// The upstream answers a request that comes too soon with HTTP 400. It is
// reported as the rate limit it is, in the format of the request.
func TestAdaptorReportsRateLimitInTheFormatOfTheRequest(t *testing.T) {
	for format, tc := range map[string]struct {
		mode mode.Mode
		want string
	}{
		"openai": {
			mode: mode.ChatCompletions,
			want: `{"error":{"message":"Request rate increased too quickly.","type":"rate_limit_error"}}`,
		},
		"claude": {
			mode: mode.Anthropic,
			want: `{"type":"error","error":{"type":"rate_limit_error","message":"Request rate increased too quickly."}}`,
		},
		"gemini": {
			mode: mode.Gemini,
			want: `{"error":{"code":429,"message":"Request rate increased too quickly.","status":"RESOURCE_EXHAUSTED"}}`,
		},
	} {
		t.Run(format, func(t *testing.T) {
			m := meta.NewMeta(
				&coremodel.Channel{
					BaseURL: "https://wanqing.streamlakeapi.com/api/gateway/v1/endpoints",
				},
				tc.mode,
				"deepseek-v3.1",
				coremodel.ModelConfig{},
			)

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

			_, err := (&Adaptor{}).DoResponse(
				m,
				nil,
				c,
				failedResponse(
					http.StatusBadRequest,
					`{"error":{"message":"Request rate increased too quickly."}}`,
				),
			)
			require.NotNil(t, err)
			assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())

			reported, marshalErr := err.MarshalJSON()
			require.NoError(t, marshalErr)
			assert.JSONEq(t, tc.want, string(reported))

			assert.Empty(t, recorder.Body.String())
		})
	}
}
