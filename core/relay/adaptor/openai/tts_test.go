package openai_test

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTTSHandlerUsage(t *testing.T) {
	t.Parallel()

	t.Run(
		"non-stream upstream wrapped as sse emits input tokens with zero output",
		func(t *testing.T) {
			t.Parallel()

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				nil,
			)

			mt := meta.NewMeta(nil, mode.AudioSpeech, "tts-1", model.ModelConfig{})
			mt.Set("stream_format", "sse")
			mt.RequestUsage.InputTokens = 11

			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"audio/mpeg"}},
				Body:       io.NopCloser(bytes.NewBufferString("raw-mp3")),
			}

			result, err := openai.TTSHandler(mt, c, resp)
			require.Nil(t, err)
			assert.EqualValues(t, 11, result.Usage.InputTokens)
			assert.EqualValues(t, 0, result.Usage.OutputTokens)
			assert.EqualValues(t, 0, result.Usage.AudioOutputTokens)
			assert.EqualValues(t, 11, result.Usage.TotalTokens)

			body := recorder.Body.String()
			assert.Contains(t, body, base64.StdEncoding.EncodeToString([]byte("raw-mp3")))
			assert.Contains(
				t,
				body,
				`"usage":{"input_tokens":11,"output_tokens":0,"total_tokens":11}`,
			)
		},
	)

	t.Run(
		"upstream sse token usage preserved and computes audio output tokens",
		func(t *testing.T) {
			t.Parallel()

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				nil,
			)

			mt := meta.NewMeta(nil, mode.AudioSpeech, "gpt-4o-mini-tts", model.ModelConfig{})
			mt.RequestUsage.InputTokens = 11

			sseBody := strings.Join([]string{
				`data: {"type":"speech.audio.delta","audio":"AQID"}`,
				"",
				`data: {"type":"speech.audio.done","usage":{"input_tokens":12,"output_tokens":52,"total_tokens":64}}`,
				"",
				`data: [DONE]`,
				"",
			}, "\n")
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sseBody)),
			}

			result, err := openai.TTSHandler(mt, c, resp)
			require.Nil(t, err)
			assert.EqualValues(t, 12, result.Usage.InputTokens)
			assert.EqualValues(t, 52, result.Usage.OutputTokens)
			assert.EqualValues(t, 52, result.Usage.AudioOutputTokens)
			assert.EqualValues(t, 64, result.Usage.TotalTokens)

			body := recorder.Body.String()
			assert.Contains(
				t,
				body,
				`"usage":{"input_tokens":12,"output_tokens":52,"total_tokens":64}`,
			)
		},
	)

	t.Run("upstream sse total below input plus output is normalized", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			nil,
		)

		mt := meta.NewMeta(nil, mode.AudioSpeech, "gpt-4o-mini-tts", model.ModelConfig{})

		sseBody := strings.Join([]string{
			`data: {"type":"speech.audio.delta","audio":"AQID"}`,
			"",
			`data: {"type":"speech.audio.done","usage":{"input_tokens":12,"output_tokens":52,"total_tokens":20}}`,
			"",
			`data: [DONE]`,
			"",
		}, "\n")
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(sseBody)),
		}

		result, err := openai.TTSHandler(mt, c, resp)
		require.Nil(t, err)
		assert.EqualValues(t, 64, result.Usage.TotalTokens)

		assert.Contains(
			t,
			recorder.Body.String(),
			`"usage":{"input_tokens":12,"output_tokens":52,"total_tokens":64}`,
		)
	})

	t.Run("upstream sse without done usage emits fallback before DONE", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/audio/speech",
			nil,
		)

		mt := meta.NewMeta(nil, mode.AudioSpeech, "tts-1", model.ModelConfig{})
		mt.RequestUsage.InputTokens = 7

		sseBody := "data: {\"type\":\"speech.audio.delta\",\"audio\":\"AQID\"}\n\ndata: [DONE]\n\n"
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(sseBody)),
		}

		result, err := openai.TTSHandler(mt, c, resp)
		require.Nil(t, err)
		assert.EqualValues(t, 7, result.Usage.InputTokens)
		assert.EqualValues(t, 0, result.Usage.OutputTokens)
		assert.EqualValues(t, 7, result.Usage.TotalTokens)

		body := recorder.Body.String()
		audioDoneIdx := strings.Index(
			body,
			`"usage":{"input_tokens":7,"output_tokens":0,"total_tokens":7}`,
		)
		streamDoneIdx := strings.Index(body, "data: [DONE]")

		assert.Greater(t, audioDoneIdx, -1)
		assert.Greater(t, streamDoneIdx, audioDoneIdx)
	})
}

// Speech is answered as audio. A failure of the upstream is reported as one,
// so that the relay retries the request: an error it sends with HTTP 200,
// whatever the content type names, or a body that cannot be read before any
// of it reached the client.
func TestTTSHandlerReportsUpstreamFailures(t *testing.T) {
	t.Parallel()

	const errorBody = `{"error":{"message":"bad","type":"invalid_request_error"}}`

	cases := []struct {
		name        string
		contentType string
		body        string
		readFails   bool
		sseFormat   bool
	}{
		{
			name:        "an error with HTTP 200, named audio",
			contentType: "audio/mpeg",
			body:        errorBody,
		},
		{
			name:        "an error with HTTP 200, named JSON",
			contentType: "application/json",
			body:        errorBody,
		},
		{
			name: "an error with HTTP 200, no content type",
			body: errorBody,
		},
		{
			name:        "an error with HTTP 200, named audio, in the sse format",
			contentType: "audio/mpeg",
			body:        errorBody,
			sseFormat:   true,
		},
		{
			name:        "a body that cannot be read",
			contentType: "audio/mpeg",
			readFails:   true,
		},
		{
			name:        "a body that cannot be read, in the sse format",
			contentType: "audio/mpeg",
			readFails:   true,
			sseFormat:   true,
		},
		{
			name:        "a JSON body that cannot be read",
			contentType: "application/json",
			body:        errorBody,
			readFails:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				nil,
			)

			mt := meta.NewMeta(nil, mode.AudioSpeech, "tts-1", model.ModelConfig{})
			mt.RequestUsage.InputTokens = 7

			if tc.sseFormat {
				mt.Set("stream_format", "sse")
			}

			var body io.Reader = strings.NewReader(tc.body)
			if tc.readFails {
				body = &failingStreamReader{err: io.ErrUnexpectedEOF}
			}

			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {tc.contentType}},
				Body:       io.NopCloser(body),
			}

			result, err := openai.TTSHandler(mt, c, resp)
			require.NotNil(t, err)
			assert.Equal(t, http.StatusBadGateway, err.StatusCode())

			// An error is not billed, and nothing was sent.
			assert.Zero(t, result.Usage.TotalTokens)
			assert.Empty(t, recorder.Body.String())

			if !tc.readFails {
				reported, marshalErr := err.MarshalJSON()
				require.NoError(t, marshalErr)
				assert.JSONEq(t, errorBody, string(reported))
			}
		})
	}
}

// A body that is speech reaches the client as it is, in one piece or in the
// sse format, with the content type and the length of the upstream.
func TestTTSHandlerForwardsSpeech(t *testing.T) {
	t.Parallel()

	const speech = "ID3\x04\x00\x00\x00\x00\x00\x00audio bytes of a speech answer"

	for _, tc := range []struct {
		name string
		body string
		sse  bool
	}{
		{name: "speech", body: speech},
		{name: "speech that starts with an opening brace", body: "{x" + speech},
		{name: "a body of one byte", body: "{"},
		{name: "speech in the sse format", body: speech, sse: true},
		{name: "an empty body", body: ""},
		{name: "an empty body in the sse format", sse: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				nil,
			)

			mt := meta.NewMeta(nil, mode.AudioSpeech, "tts-1", model.ModelConfig{})
			mt.RequestUsage.InputTokens = 7

			if tc.sse {
				mt.Set("stream_format", "sse")
			}

			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header: http.Header{
					"Content-Type":   {"audio/mpeg"},
					"Content-Length": {strconv.Itoa(len(tc.body))},
				},
				Body: io.NopCloser(strings.NewReader(tc.body)),
			}

			result, err := openai.TTSHandler(mt, c, resp)
			require.Nil(t, err)
			assert.EqualValues(t, 7, result.Usage.TotalTokens)

			if !tc.sse {
				assert.Equal(t, "audio/mpeg", recorder.Header().Get("Content-Type"))
				assert.Equal(t, strconv.Itoa(len(tc.body)), recorder.Header().Get("Content-Length"))
				assert.Equal(t, tc.body, recorder.Body.String())
			} else if tc.body != "" {
				assert.Contains(
					t,
					recorder.Body.String(),
					base64.StdEncoding.EncodeToString([]byte(tc.body)),
				)
			}
		})
	}
}

func TestTTSHandlerSSEMidStreamReadError(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/audio/speech",
		nil,
	)

	mt := meta.NewMeta(nil, mode.AudioSpeech, "tts-1", model.ModelConfig{})
	mt.Set("stream_format", "sse")
	mt.RequestUsage.InputTokens = 11

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"audio/mpeg"}},
		Body: io.NopCloser(
			io.MultiReader(
				strings.NewReader("raw-mp3"),
				&failingStreamReader{err: io.ErrUnexpectedEOF},
			),
		),
	}

	result, err := openai.TTSHandler(mt, c, resp)
	require.Nil(t, err)
	assert.EqualValues(t, 11, result.Usage.TotalTokens)

	body := recorder.Body.String()
	assert.Contains(t, body, base64.StdEncoding.EncodeToString([]byte("raw-mp3")))
	assert.NotContains(t, body, "speech.audio.done")
	assert.Contains(t, body, `"error"`)
}
