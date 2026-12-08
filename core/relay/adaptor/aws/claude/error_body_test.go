package aws_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/gin-gonic/gin"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	awsa "github.com/labring/aiproxy/core/relay/adaptor/aws/claude"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An error of the API that the upstream sends in the body of a response it
// answered with HTTP 200 is reported with the status its type calls for, to a
// Claude client and to an OpenAI client alike.
func TestHandlersReportErrorBodyWithTheStatusOfItsType(t *testing.T) {
	t.Parallel()

	bodies := map[string]struct {
		body   string
		status int
	}{
		"overloaded": {
			body:   `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
			status: http.StatusTooManyRequests,
		},
		"api error": {
			body:   `{"type":"error","error":{"type":"api_error","message":"Internal"}}`,
			status: http.StatusInternalServerError,
		},
		"gateway": {
			body:   `{"error":{"message":"bad gateway"}}`,
			status: http.StatusBadGateway,
		},
	}

	handlers := map[string]struct {
		path   string
		handle func(*meta.Meta, *gin.Context) (adaptor.DoResponseResult, adaptor.Error)
	}{
		"claude client": {"/v1/messages", awsa.Handler},
		"openai client": {"/v1/chat/completions", awsa.OpenaiHandler},
	}

	for name, tc := range bodies {
		for client, h := range handlers {
			t.Run(name+" "+client, func(t *testing.T) {
				t.Parallel()

				m := meta.NewMeta(nil, mode.Anthropic, "claude", coremodel.ModelConfig{})
				m.Set(awsa.ResponseOutput, &bedrockruntime.InvokeModelOutput{Body: []byte(tc.body)})

				recorder := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(recorder)
				ctx.Request = httptest.NewRequestWithContext(
					t.Context(),
					http.MethodPost,
					h.path,
					nil,
				)

				result, err := h.handle(m, ctx)

				require.NotNil(t, err)
				assert.Equal(t, tc.status, err.StatusCode())
				assert.Empty(t, recorder.Body.String())
				assert.Zero(t, result.Usage.TotalTokens)
			})
		}
	}
}
