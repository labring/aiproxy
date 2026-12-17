package aws_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"unsafe"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"github.com/gin-gonic/gin"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	awsa "github.com/labring/aiproxy/core/relay/adaptor/aws/claude"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeResponseStream is a Bedrock ResponseStreamReader for unit tests.
type fakeResponseStream struct {
	events chan types.ResponseStream
	err    error
}

func (f *fakeResponseStream) Events() <-chan types.ResponseStream { return f.events }

func (f *fakeResponseStream) Close() error { return nil }

func (f *fakeResponseStream) Err() error { return f.err }

// attachStream sets the unexported stream on an InvokeModel output.
// The SDK exposes the reader for tests but not a setter on the output.
func attachStream(
	output *bedrockruntime.InvokeModelWithResponseStreamOutput,
	stream *bedrockruntime.InvokeModelWithResponseStreamEventStream,
) {
	field := reflect.ValueOf(output).Elem().FieldByName("eventStream")
	target := reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr()))
	target.Elem().Set(reflect.ValueOf(stream))
}

func claudeStream(
	streamErr error,
	payloads ...string,
) *bedrockruntime.InvokeModelWithResponseStreamOutput {
	events := make(chan types.ResponseStream, len(payloads))
	for _, payload := range payloads {
		events <- &types.ResponseStreamMemberChunk{
			Value: types.PayloadPart{Bytes: []byte(payload)},
		}
	}

	close(events)

	stream := bedrockruntime.NewInvokeModelWithResponseStreamEventStream()
	stream.Reader = &fakeResponseStream{events: events, err: streamErr}

	output := &bedrockruntime.InvokeModelWithResponseStreamOutput{}
	attachStream(output, stream)

	return output
}

type streamHandler func(*meta.Meta, *gin.Context) (adaptor.DoResponseResult, adaptor.Error)

var streamHandlers = []struct {
	name    string
	handler streamHandler
	mode    mode.Mode
	path    string
}{
	{
		name:    "openai",
		handler: awsa.OpenaiStreamHandler,
		mode:    mode.ChatCompletions,
		path:    "/v1/chat/completions",
	},
	{name: "claude", handler: awsa.StreamHandler, mode: mode.Anthropic, path: "/v1/messages"},
	{
		name:    "gemini",
		handler: awsa.GeminiStreamHandler,
		mode:    mode.Gemini,
		path:    "/v1beta/models/claude:streamGenerateContent",
	},
}

const textDeltaChunk = `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}`

func runStreamResult(
	t *testing.T,
	handler streamHandler,
	requestMode mode.Mode,
	path string,
	streamErr error,
	payloads ...string,
) (string, adaptor.DoResponseResult, adaptor.Error) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, nil)

	m := meta.NewMeta(nil, requestMode, "claude", coremodel.ModelConfig{})
	m.Set(awsa.ResponseOutput, claudeStream(streamErr, payloads...))

	result, err := handler(m, ctx)

	return recorder.Body.String(), result, err
}

func TestStreamHandlers_StreamErrBeforeOutput(t *testing.T) {
	msg := "throttled"

	for _, h := range streamHandlers {
		t.Run(h.name, func(t *testing.T) {
			output, result, err := runStreamResult(
				t, h.handler, h.mode, h.path, &types.ThrottlingException{Message: &msg},
			)

			require.Error(t, err)
			assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())
			assert.Contains(t, err.Error(), "throttled")
			assert.Empty(t, output)
			assert.Zero(t, result.Usage.TotalTokens)
		})
	}
}

func TestStreamHandlers_StreamErrAfterOutput(t *testing.T) {
	msg := "Overloaded"

	for _, h := range streamHandlers {
		t.Run(h.name, func(t *testing.T) {
			output, _, err := runStreamResult(
				t, h.handler, h.mode, h.path, &types.ModelStreamErrorException{Message: &msg},
				textDeltaChunk,
			)

			require.Nil(t, err)
			assert.Contains(t, output, "Hel")
			assert.Contains(t, output, "Overloaded")
			assert.Contains(t, output, `"error"`)
			assert.NotContains(t, output, "[DONE]")
			assert.NotContains(t, output, "message_stop")
		})
	}
}

func TestStreamHandlers_StreamErrAfterOutputUsesTheClientFormat(t *testing.T) {
	msg := "throttled"

	openaiOutput, _, err := runStreamResult(
		t, awsa.OpenaiStreamHandler, mode.ChatCompletions, "/v1/chat/completions",
		&types.ThrottlingException{Message: &msg}, textDeltaChunk,
	)
	require.Nil(t, err)
	assert.Contains(t, openaiOutput, `data: {"error":{`)
	assert.NotContains(t, openaiOutput, `"usage"`)

	claudeOutput, _, err := runStreamResult(
		t, awsa.StreamHandler, mode.Anthropic, "/v1/messages",
		&types.ThrottlingException{Message: &msg}, textDeltaChunk,
	)
	require.Nil(t, err)
	assert.Contains(t, claudeOutput, "event: error\ndata: {\"type\":\"error\",\"error\":{")
	assert.Contains(t, claudeOutput, `"upstream_error"`)

	geminiOutput, _, err := runStreamResult(
		t, awsa.GeminiStreamHandler, mode.Gemini, "/v1beta/models/claude:streamGenerateContent",
		&types.ThrottlingException{Message: &msg}, textDeltaChunk,
	)
	require.Nil(t, err)
	assert.Contains(
		t,
		geminiOutput,
		`data: {"error":{"message":"ThrottlingException: throttled","status":"upstream_error","code":429}}`,
	)
}

func TestOpenaiStreamHandler_StreamErrStatus(t *testing.T) {
	msg := "failed"

	for _, tt := range []struct {
		name   string
		err    error
		status int
	}{
		{name: "model stream", err: &types.ModelStreamErrorException{Message: &msg}, status: http.StatusFailedDependency},
		{name: "throttling", err: &types.ThrottlingException{Message: &msg}, status: http.StatusTooManyRequests},
		{name: "unavailable", err: &types.ServiceUnavailableException{Message: &msg}, status: http.StatusServiceUnavailable},
		{name: "internal", err: &types.InternalServerException{Message: &msg}, status: http.StatusInternalServerError},
		{name: "timeout", err: &types.ModelTimeoutException{Message: &msg}, status: http.StatusRequestTimeout},
		{name: "validation", err: &types.ValidationException{Message: &msg}, status: http.StatusBadRequest},
		{name: "other", err: errors.New("connection reset"), status: http.StatusBadGateway},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := runStreamResult(
				t, awsa.OpenaiStreamHandler, mode.ChatCompletions, "/v1/chat/completions", tt.err,
			)

			require.Error(t, err)
			assert.Equal(t, tt.status, err.StatusCode())
		})
	}
}

const errorEventChunk = `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`

func TestGeminiStreamHandler_ErrorChunkBeforeOutput(t *testing.T) {
	output, _, err := runStreamResult(
		t,
		awsa.GeminiStreamHandler,
		mode.Gemini,
		"/v1beta/models/claude:streamGenerateContent",
		nil,
		errorEventChunk,
	)

	require.Error(t, err)
	assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())
	assert.Contains(t, err.Error(), "Overloaded")
	assert.Empty(t, output)
}

func TestGeminiStreamHandler_ErrorChunkAfterOutput(t *testing.T) {
	output, _, err := runStreamResult(
		t,
		awsa.GeminiStreamHandler,
		mode.Gemini,
		"/v1beta/models/claude:streamGenerateContent",
		nil,
		textDeltaChunk,
		errorEventChunk,
	)

	require.Nil(t, err)
	assert.Contains(t, output, `"text":"Hel"`)
	assert.Contains(t, output, `"message":"Overloaded"`)
	assert.Contains(t, output, `"status":"UNAVAILABLE"`)
}

func TestOpenaiStreamHandler_ErrorChunkAfterOutput(t *testing.T) {
	output, _, err := runStreamResult(
		t,
		awsa.OpenaiStreamHandler,
		mode.ChatCompletions,
		"/v1/chat/completions",
		nil,
		textDeltaChunk,
		errorEventChunk,
	)

	require.Nil(t, err)
	assert.Contains(t, output, `"content":"Hel"`)
	assert.Contains(t, output, `"message":"Overloaded"`)
	assert.NotContains(t, output, "[DONE]")
}

const bedrockMessageStopChunk = `{"type":"message_stop","amazon-bedrock-invocationMetrics":{"inputTokenCount":10,"outputTokenCount":2,"invocationLatency":120,"firstByteLatency":40}}`

func TestStreamHandlers_CleanEOFBeforeMessageStop(t *testing.T) {
	for _, h := range streamHandlers {
		t.Run(h.name, func(t *testing.T) {
			output, _, err := runStreamResult(
				t, h.handler, h.mode, h.path, nil, textDeltaChunk,
			)

			require.Nil(t, err)
			assert.Contains(t, output, "Hel")
			assert.Contains(t, output, `"error"`)
			assert.Contains(t, output, "stream ended before message_stop")
			assert.NotContains(t, output, "[DONE]")
			assert.NotContains(t, output, `"usage"`)
		})
	}
}

func TestStreamHandlers_CompleteWithMessageStop(t *testing.T) {
	for _, h := range streamHandlers {
		t.Run(h.name, func(t *testing.T) {
			output, _, err := runStreamResult(
				t, h.handler, h.mode, h.path, nil, textDeltaChunk, bedrockMessageStopChunk,
			)

			require.Nil(t, err)
			assert.Contains(t, output, "Hel")
			assert.NotContains(t, output, `"error"`)

			if h.name == "openai" {
				assert.Contains(t, output, "[DONE]")
			}
		})
	}
}

func TestClaudeStreamHandler_ErrorChunkAfterOutput(t *testing.T) {
	output, _, err := runStreamResult(
		t,
		awsa.StreamHandler,
		mode.Anthropic,
		"/v1/messages",
		nil,
		textDeltaChunk,
		errorEventChunk,
	)

	require.Nil(t, err)
	assert.Contains(t, output, "Hel")
	assert.Contains(t, output, "Overloaded")
	assert.NotContains(t, output, "stream ended before message_stop")
}
