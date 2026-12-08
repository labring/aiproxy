//nolint:testpackage
package model

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

func TestWrapperErrorWithMessageUsesGeminiErrorForNativeVideo(t *testing.T) {
	t.Parallel()

	err := WrapperErrorWithMessage(mode.GeminiVideo, http.StatusBadRequest, "bad resolution")

	var body GeminiErrorResponse
	require.NoError(t, json.Unmarshal(mustMarshalError(t, err), &body))
	require.Equal(t, "bad resolution", body.Error.Message)
	require.Equal(t, ErrorTypeAIPROXY, body.Error.Status)
	require.Equal(t, http.StatusBadRequest, body.Error.Code)
}

func TestWrapperErrorWithMessageKeepsOpenAIVideoError(t *testing.T) {
	t.Parallel()

	err := WrapperErrorWithMessage(mode.Videos, http.StatusBadRequest, "bad size")

	var body OpenAIVideoError
	require.NoError(t, json.Unmarshal(mustMarshalError(t, err), &body))
	require.Equal(t, "bad size", body.Detail)
}

func TestEmptyStreamErrorUsesTheFormatOfTheRequest(t *testing.T) {
	t.Parallel()

	openAI := EmptyStreamError(mode.ChatCompletions)

	var openAIBody OpenAIErrorResponse
	require.NoError(t, json.Unmarshal(mustMarshalError(t, openAI), &openAIBody))
	require.Equal(t, "upstream returned an empty stream", openAIBody.Error.Message)
	require.Equal(t, ErrorTypeUpstream, openAIBody.Error.Type)
	require.Equal(t, http.StatusBadGateway, openAI.StatusCode())

	anthropic := EmptyStreamError(mode.Anthropic)

	var anthropicBody AnthropicErrorResponse
	require.NoError(t, json.Unmarshal(mustMarshalError(t, anthropic), &anthropicBody))
	require.Equal(t, "error", anthropicBody.Type)
	require.Equal(t, "upstream returned an empty stream", anthropicBody.Error.Message)
	require.Equal(t, ErrorTypeUpstream, anthropicBody.Error.Type)
	require.Equal(t, http.StatusBadGateway, anthropic.StatusCode())

	gemini := EmptyStreamError(mode.Gemini)

	var geminiBody GeminiErrorResponse
	require.NoError(t, json.Unmarshal(mustMarshalError(t, gemini), &geminiBody))
	require.Equal(t, "upstream returned an empty stream", geminiBody.Error.Message)
	require.Equal(t, ErrorTypeUpstream, geminiBody.Error.Status)
	require.Equal(t, http.StatusBadGateway, geminiBody.Error.Code)
	require.Equal(t, http.StatusBadGateway, gemini.StatusCode())
}

func TestUnwrittenStreamErrorReportsTheReadFailure(t *testing.T) {
	t.Parallel()

	err := UnwrittenStreamError(mode.Anthropic, io.ErrUnexpectedEOF)

	var body AnthropicErrorResponse
	require.NoError(t, json.Unmarshal(mustMarshalError(t, err), &body))
	require.Equal(t, io.ErrUnexpectedEOF.Error(), body.Error.Message)
	require.Equal(t, ErrorTypeUpstream, body.Error.Type)

	withoutReadFailure := UnwrittenStreamError(mode.Anthropic, nil)
	require.Equal(
		t,
		string(mustMarshalError(t, EmptyStreamError(mode.Anthropic))),
		string(mustMarshalError(t, withoutReadFailure)),
	)
}

func mustMarshalError(t *testing.T, err interface {
	MarshalJSON() ([]byte, error)
},
) []byte {
	t.Helper()

	data, marshalErr := err.MarshalJSON()
	require.NoError(t, marshalErr)

	return data
}
