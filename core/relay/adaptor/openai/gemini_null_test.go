package openai_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/require"
)

// A null content or part carries nothing to convert, so the Gemini request
// converters skip it instead of dereferencing it.
func TestConvertGeminiRequestsSkipNullElements(t *testing.T) {
	t.Parallel()

	const body = `{"systemInstruction":{"parts":[{"text":"system"},null]},` +
		`"contents":[null,{"role":"user","parts":[{"text":"hi"}]},` +
		`{"role":"model","parts":[null,{"text":"hello"}]}]}`

	newRequest := func(t *testing.T) *http.Request {
		t.Helper()

		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1beta/models/gemini-pro:generateContent",
			strings.NewReader(body),
		)
		req.Header.Set("Content-Type", "application/json")

		return req
	}

	m := &meta.Meta{ActualModel: "gpt-5"}

	result, err := openai.ConvertGeminiRequest(m, newRequest(t))
	require.NoError(t, err)

	var chatReq relaymodel.GeneralOpenAIRequest

	require.NoError(t, json.NewDecoder(result.Body).Decode(&chatReq))
	require.Len(t, chatReq.Messages, 3)

	result, err = openai.ConvertGeminiToResponsesRequest(m, newRequest(t))
	require.NoError(t, err)

	var responsesReq relaymodel.CreateResponseRequest

	require.NoError(t, json.NewDecoder(result.Body).Decode(&responsesReq))

	input, ok := responsesReq.Input.([]any)
	require.True(t, ok, "input should be an array")
	require.Len(t, input, 3)
}
