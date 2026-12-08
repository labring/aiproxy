package aws_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/gin-gonic/gin"
	coremodel "github.com/labring/aiproxy/core/model"
	awsa "github.com/labring/aiproxy/core/relay/adaptor/aws/claude"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func geminiRequest(t *testing.T, output any) *meta.Meta {
	t.Helper()

	m := meta.NewMeta(nil, mode.Gemini, "claude", coremodel.ModelConfig{})
	if output != nil {
		m.Set(awsa.ResponseOutput, output)
	}

	return m
}

func geminiContext(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1beta/models/claude:generateContent",
		nil,
	)

	return ctx, recorder
}

// A failure of the proxy while it answers a Gemini client is reported in the
// format of the Gemini API.
func TestGeminiHandlers_ReportFailureInTheClientFormat(t *testing.T) {
	t.Parallel()

	for _, handler := range []struct {
		name    string
		handler streamHandler
		// The output the other handler of the model reads.
		otherOutput any
	}{
		{
			name:        "response",
			handler:     awsa.GeminiHandler,
			otherOutput: &bedrockruntime.InvokeModelWithResponseStreamOutput{},
		},
		{
			name:        "stream",
			handler:     awsa.GeminiStreamHandler,
			otherOutput: &bedrockruntime.InvokeModelOutput{},
		},
	} {
		for _, tc := range []struct {
			name    string
			output  any
			message string
		}{
			{name: "no response output", message: "response output not found in meta"},
			{name: "a response output of another type", output: handler.otherOutput, message: "unknown response type"},
		} {
			t.Run(handler.name+" with "+tc.name, func(t *testing.T) {
				t.Parallel()

				ctx, recorder := geminiContext(t)

				_, err := handler.handler(geminiRequest(t, tc.output), ctx)
				require.Error(t, err)
				assert.Equal(t, http.StatusInternalServerError, err.StatusCode())

				reported, marshalErr := err.MarshalJSON()
				require.NoError(t, marshalErr)
				assert.JSONEq(
					t,
					`{"error":{"code":500,"message":"`+tc.message+`","status":"aiproxy_error"}}`,
					string(reported),
				)

				assert.Empty(t, recorder.Body.String())
			})
		}
	}
}

func TestGeminiHandler_ReportsUnparseableResponseInTheClientFormat(t *testing.T) {
	t.Parallel()

	ctx, recorder := geminiContext(t)

	_, err := awsa.GeminiHandler(
		geminiRequest(t, &bedrockruntime.InvokeModelOutput{Body: []byte(`{"type":"message"`)}),
		ctx,
	)
	require.Error(t, err)
	assert.Equal(t, http.StatusInternalServerError, err.StatusCode())

	reported, marshalErr := err.MarshalJSON()
	require.NoError(t, marshalErr)
	assert.Contains(t, string(reported), `"status":"aiproxy_error"`)
	assert.Contains(t, string(reported), `"code":500`)
	assert.False(t, strings.Contains(string(reported), `"type":"error"`))

	assert.Empty(t, recorder.Body.String())
}

// An error the upstream sends in the body of a response with HTTP 200 is
// reported as one, so that the relay retries the request.
func TestGeminiHandlerReportsErrorBody(t *testing.T) {
	t.Parallel()

	m := geminiRequest(t, &bedrockruntime.InvokeModelOutput{Body: []byte(
		`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
	)})

	ctx, recorder := geminiContext(t)

	result, err := awsa.GeminiHandler(m, ctx)

	require.NotNil(t, err)
	assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())
	assert.Empty(t, recorder.Body.String())
	assert.Zero(t, result.Usage.TotalTokens)
}
