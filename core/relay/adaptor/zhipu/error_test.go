//nolint:testpackage
package zhipu

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorHandlerNoBalanceError(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Body: io.NopCloser(strings.NewReader(
			`{"error":{"code":"1113","message":"余额不足或无可用资源包,请充值。"}}`,
		)),
	}

	err := ErrorHandler(&meta.Meta{Mode: mode.ChatCompletions}, resp)
	require.Equal(t, http.StatusPaymentRequired, err.StatusCode())

	data, marshalErr := err.MarshalJSON()
	require.NoError(t, marshalErr)

	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}

	require.NoError(t, json.Unmarshal(data, &body))
	require.Equal(t, "1113", body.Error.Code)
	require.Equal(t, "余额不足或无可用资源包,请充值。", body.Error.Message)
	require.Equal(t, "upstream_error", body.Error.Type)
}

func TestNormalizeErrorStatusCodeByBusinessCode(t *testing.T) {
	tests := []struct {
		name       string
		code       any
		statusCode int
		want       int
	}{
		{
			name:       "auth error",
			code:       "1002",
			statusCode: http.StatusBadRequest,
			want:       http.StatusUnauthorized,
		},
		{
			name:       "no api permission",
			code:       "1220",
			statusCode: http.StatusBadRequest,
			want:       http.StatusForbidden,
		},
		{
			name:       "plan no model permission",
			code:       "1311",
			statusCode: http.StatusBadRequest,
			want:       http.StatusForbidden,
		},
		{
			name:       "quota exceeded",
			code:       "1308",
			statusCode: http.StatusTooManyRequests,
			want:       http.StatusPaymentRequired,
		},
		{
			name:       "rate limited",
			code:       "1303",
			statusCode: http.StatusBadRequest,
			want:       http.StatusTooManyRequests,
		},
		{
			name:       "prompt too long",
			code:       "1261",
			statusCode: http.StatusBadRequest,
			want:       http.StatusRequestEntityTooLarge,
		},
		{
			name:       "http permission status",
			code:       "unknown",
			statusCode: 434,
			want:       http.StatusForbidden,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			statusCode, openAIError := normalizeError(tt.statusCode, relaymodel.OpenAIError{
				Code:    tt.code,
				Message: "test message",
			})

			require.Equal(t, tt.want, statusCode)
			require.Equal(t, "upstream_error", openAIError.Type)
		})
	}
}

// A response of the upstream that failed is reported in the format of the
// request. The codes of the upstream name the status in every format.
func TestAdaptorReportsErrorInTheFormatOfTheRequest(t *testing.T) {
	for format, tc := range map[string]struct {
		mode mode.Mode
		want string
	}{
		"openai": {
			mode: mode.ChatCompletions,
			want: `{"error":{"code":"1303","message":"too fast","type":"upstream_error"}}`,
		},
		"claude": {
			mode: mode.Anthropic,
			want: `{"type":"error","error":{"type":"upstream_error","message":"too fast"}}`,
		},
		"gemini": {
			mode: mode.Gemini,
			want: `{"error":{"code":429,"message":"too fast","status":"upstream_error"}}`,
		},
	} {
		t.Run(format, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

			m := meta.NewMeta(nil, tc.mode, "glm-4", coremodel.ModelConfig{})

			_, err := (&Adaptor{}).DoResponse(m, nil, c, &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     http.Header{},
				Body: io.NopCloser(
					strings.NewReader(`{"error":{"code":"1303","message":"too fast"}}`),
				),
			})
			require.NotNil(t, err)
			assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())

			reported, marshalErr := err.MarshalJSON()
			require.NoError(t, marshalErr)
			assert.JSONEq(t, tc.want, string(reported))

			assert.Empty(t, recorder.Body.String())
		})
	}
}

// An error the upstream sends with HTTP 200 in place of the embeddings is
// reported as one, so that the relay retries the request.
func TestEmbeddingsHandlerReportsErrorWithHTTP200(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	m := meta.NewMeta(nil, mode.Embeddings, "embedding-3", coremodel.ModelConfig{})
	m.RequestUsage.InputTokens = 7

	result, err := (&Adaptor{}).DoResponse(m, nil, c, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body: io.NopCloser(
			strings.NewReader(`{"error":{"code":"1211","message":"model not found"}}`),
		),
	})
	require.NotNil(t, err)
	assert.Equal(t, http.StatusNotFound, err.StatusCode())

	reported, marshalErr := err.MarshalJSON()
	require.NoError(t, marshalErr)
	assert.JSONEq(
		t,
		`{"error":{"code":"1211","message":"model not found","type":"upstream_error"}}`,
		string(reported),
	)

	assert.Zero(t, result.Usage.TotalTokens)
	assert.Empty(t, recorder.Body.String())
}
