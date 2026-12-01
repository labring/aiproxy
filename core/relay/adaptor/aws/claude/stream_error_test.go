package aws_test

import (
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
	target := reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())) //nolint:gosec // G103: test-only SDK field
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

func runOpenaiStreamResult(
	t *testing.T,
	streamErr error,
	payloads ...string,
) (string, error) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	m := meta.NewMeta(nil, mode.ChatCompletions, "claude", coremodel.ModelConfig{})
	m.Set(awsa.ResponseOutput, claudeStream(streamErr, payloads...))

	_, err := awsa.OpenaiStreamHandler(m, ctx)

	return recorder.Body.String(), err
}

func TestOpenaiStreamHandler_StreamErrAfterOutput(t *testing.T) {
	msg := "Overloaded"
	output, err := runOpenaiStreamResult(
		t,
		&types.ModelStreamErrorException{Message: &msg},
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}`,
	)

	require.Nil(t, err)
	assert.Contains(t, output, `"content":"Hel"`)
	assert.NotContains(t, output, `"error"`)
	assert.Contains(t, output, "[DONE]")
}

func TestOpenaiStreamHandler_StreamErrBeforeOutput(t *testing.T) {
	msg := "throttled"
	output, err := runOpenaiStreamResult(
		t,
		&types.ThrottlingException{Message: &msg},
	)

	require.NotNil(t, err)

	var adaptorErr adaptor.Error

	require.ErrorAs(t, err, &adaptorErr)
	assert.Equal(t, http.StatusTooManyRequests, adaptorErr.StatusCode())
	assert.Contains(t, err.Error(), "throttled")
	assert.NotContains(t, output, "[DONE]")
	assert.Empty(t, output)
}

func TestClaudeStreamHandler_StreamErrBeforeOutputUsesAnthropicError(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		nil,
	)

	msg := "throttled"
	m := meta.NewMeta(nil, mode.Anthropic, "claude", coremodel.ModelConfig{})
	m.Set(awsa.ResponseOutput, claudeStream(&types.ThrottlingException{Message: &msg}))

	_, err := awsa.StreamHandler(m, ctx)

	require.NotNil(t, err)
	assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())

	body, mErr := err.MarshalJSON()
	require.NoError(t, mErr)
	assert.Contains(t, string(body), `"type":"error"`)
	assert.Contains(t, string(body), "throttled")
	assert.Empty(t, recorder.Body.String())
}
