package openai_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errorBodies holds the shapes in which a channel reports a failure with HTTP 200.
var errorBodies = map[string]string{
	"error object": `{"error":{"message":"rate limited","type":"rate_limit_error","code":"1302"}}`,
	"flat code":    `{"code":1302,"message":"rate limited"}`,
}

type nonStreamHandler struct {
	name string
	path string
	// request builds the meta of a request the handler answers.
	request func() *meta.Meta
	handle  func(*meta.Meta, *gin.Context, *http.Response) (adaptor.DoResponseResult, adaptor.Error)
}

var nonStreamHandlers = []nonStreamHandler{
	{
		name: "embeddings",
		path: "/v1/embeddings",
		request: func() *meta.Meta {
			return &meta.Meta{
				OriginModel:  "m",
				ActualModel:  "m",
				RequestUsage: model.Usage{InputTokens: 7},
			}
		},
		handle: func(mt *meta.Meta, c *gin.Context, resp *http.Response) (adaptor.DoResponseResult, adaptor.Error) {
			return openai.EmbeddingsHandler(mt, c, resp, nil)
		},
	},
	{
		name: "moderations",
		path: "/v1/moderations",
		request: func() *meta.Meta {
			return &meta.Meta{
				OriginModel:  "m",
				ActualModel:  "m",
				RequestUsage: model.Usage{InputTokens: 7},
			}
		},
		handle: openai.ModerationsHandler,
	},
	{
		name: "rerank",
		path: "/v1/rerank",
		request: func() *meta.Meta {
			return &meta.Meta{
				OriginModel:  "m",
				ActualModel:  "m",
				RequestUsage: model.Usage{InputTokens: 7},
			}
		},
		handle: openai.RerankHandler,
	},
	{
		name: "responses",
		path: "/v1/responses",
		request: func() *meta.Meta {
			return &meta.Meta{OriginModel: "m", ActualModel: "m"}
		},
		handle: func(mt *meta.Meta, c *gin.Context, resp *http.Response) (adaptor.DoResponseResult, adaptor.Error) {
			return openai.ResponseHandler(mt, nonStreamStore{}, c, resp)
		},
	},
	{
		name: "transcription",
		path: "/v1/audio/transcriptions",
		request: func() *meta.Meta {
			mt := meta.NewMeta(nil, mode.AudioTranscription, "m", model.ModelConfig{})
			mt.ActualModel = "m"
			mt.RequestUsage = model.Usage{InputTokens: 7}

			return mt
		},
		handle: openai.STTHandler,
	},
	{
		name: "speech",
		path: "/v1/audio/speech",
		request: func() *meta.Meta {
			mt := meta.NewMeta(nil, mode.AudioSpeech, "m", model.ModelConfig{})
			mt.ActualModel = "m"
			mt.RequestUsage = model.Usage{InputTokens: 7}

			return mt
		},
		handle: openai.TTSHandler,
	},
	{
		name: "images",
		path: "/v1/images/generations",
		request: func() *meta.Meta {
			mt := meta.NewMeta(nil, mode.ImagesGenerations, "m", model.ModelConfig{})
			mt.ActualModel = "m"
			mt.RequestUsage = model.Usage{InputTokens: 7}

			return mt
		},
		handle: openai.ImagesHandler,
	},
}

type nonStreamStore struct{}

func (nonStreamStore) GetStoreByScope(
	string,
	int,
	string,
	model.ChannelScope,
) (adaptor.StoreCache, error) {
	return adaptor.StoreCache{}, nil
}

func (nonStreamStore) SaveStore(adaptor.StoreCache, model.ChannelScope) error { return nil }

func (nonStreamStore) SaveStoreWithOption(
	adaptor.StoreCache,
	model.ChannelScope,
	adaptor.SaveStoreOption,
) error {
	return nil
}

func (nonStreamStore) SaveIfNotExistStore(
	adaptor.StoreCache,
	model.ChannelScope,
) error {
	return nil
}

// nonStreamHandlerNamed returns the handler of the given name.
func nonStreamHandlerNamed(t *testing.T, name string) nonStreamHandler {
	t.Helper()

	for _, h := range nonStreamHandlers {
		if h.name == name {
			return h
		}
	}

	t.Fatalf("no handler named %q", name)

	return nonStreamHandler{}
}

// forwardNonStream answers a request with the body of a JSON response.
func forwardNonStream(
	t *testing.T,
	h nonStreamHandler,
	body string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult, adaptor.Error) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, h.path, nil)

	result, err := h.handle(h.request(), c, resp)

	return w, result, err
}

func TestNonStreamHandlersReportErrorBody(t *testing.T) {
	t.Parallel()

	for _, h := range nonStreamHandlers {
		for name, body := range errorBodies {
			t.Run(h.name+" "+name, func(t *testing.T) {
				t.Parallel()

				w, result, err := forwardNonStream(t, h, body)
				require.NotNil(t, err)
				assert.Equal(t, http.StatusBadGateway, err.StatusCode())
				assert.Contains(t, string(must(err.MarshalJSON())), "rate limited")
				assert.Empty(t, w.Body.String())
				assert.Zero(t, result.Usage.TotalTokens)
			})
		}
	}
}

func TestNonStreamHandlersKeepBodyWithoutOutputOrError(t *testing.T) {
	t.Parallel()

	// None of these bodies carries an error: they are answered the way they
	// were, whatever a client makes of them.
	bodies := map[string]string{
		"empty object": `{}`,
		"zero code":    `{"code":0,"message":"ok"}`,
		"message only": `{"message":"no error object"}`,
		"empty error":  `{"error":{}}`,
		"null error":   `{"error":null}`,
		"string error": `{"error":"not an object"}`,
	}

	// A Responses answer is decoded before it is checked, so a body that does
	// not fit its shape is rejected there regardless of this change.
	bodiesWithoutStringError := map[string]string{}
	for name, body := range bodies {
		if name != "string error" {
			bodiesWithoutStringError[name] = body
		}
	}

	for _, h := range nonStreamHandlers {
		kept := bodies
		if h.name == "responses" {
			kept = bodiesWithoutStringError
		}

		for name, body := range kept {
			t.Run(h.name+" "+name, func(t *testing.T) {
				t.Parallel()

				_, _, err := forwardNonStream(t, h, body)
				assert.Nil(t, err)
			})
		}
	}
}

func TestEmbeddingsHandlerKeepsResponseWithBusinessCode(t *testing.T) {
	t.Parallel()

	// A channel that wraps its answer in a business code is a success.
	body := `{"code":200,"message":"success","data":[{"object":"embedding","index":0,"embedding":[0.1]}]}`

	w, result, err := forwardNonStream(t, nonStreamHandlerNamed(t, "embeddings"), body)
	require.Nil(t, err)
	assert.Contains(t, w.Body.String(), `"data":[{"object":"embedding"`)
	assert.EqualValues(t, 7, result.Usage.InputTokens)
}

// outputKey is the key under which the answer of a handler holds its output.
var outputKey = map[string]string{
	"embeddings":  "data",
	"moderations": "results",
	"rerank":      "results",
}

// A failure that arrives with HTTP 200 carries none of the output of an
// answer, and is reported the same when it comes beside an empty one.
func TestNonStreamHandlersReportErrorBesideEmptyOutput(t *testing.T) {
	t.Parallel()

	outputs := map[string]string{
		"empty array":         `[]`,
		"empty array in text": `[ ]`,
		"null":                `null`,
	}

	for name, key := range outputKey {
		h := nonStreamHandlerNamed(t, name)

		for outputName, output := range outputs {
			for errName, errorBody := range errorBodies {
				t.Run(name+" "+outputName+" "+errName, func(t *testing.T) {
					t.Parallel()

					body := `{"` + key + `":` + output + `,` + errorBody[1:]

					w, result, err := forwardNonStream(t, h, body)
					require.NotNil(t, err)
					assert.Equal(t, http.StatusBadGateway, err.StatusCode())
					assert.Contains(t, string(must(err.MarshalJSON())), "rate limited")
					assert.Empty(t, w.Body.String())
					assert.Zero(t, result.Usage.TotalTokens)
				})
			}
		}
	}
}

// An empty output that carries no error is the answer the upstream sent.
func TestNonStreamHandlersKeepEmptyOutputWithoutError(t *testing.T) {
	t.Parallel()

	for name, key := range outputKey {
		h := nonStreamHandlerNamed(t, name)

		bodies := map[string]string{
			"empty array":         `{"` + key + `":[]}`,
			"empty array in text": "{ \"" + key + "\" : [ \t] }",
		}

		for bodyName, body := range bodies {
			t.Run(name+" "+bodyName, func(t *testing.T) {
				t.Parallel()

				_, _, err := forwardNonStream(t, h, body)
				assert.Nil(t, err)
			})
		}
	}
}

func TestTranscriptionHandlerReportsErrorBodyOnlyForJSON(t *testing.T) {
	t.Parallel()

	h := nonStreamHandlerNamed(t, "transcription")
	mt := h.request()

	gin.SetMode(gin.TestMode)

	// A transcript in plain text is never parsed as JSON, even when it carries
	// a line that looks like an error.
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/plain"}},
		Body:       io.NopCloser(strings.NewReader(errorBodies["flat code"])),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, h.path, nil)

	result, err := h.handle(mt, c, resp)
	require.Nil(t, err)
	assert.Equal(t, errorBodies["flat code"], w.Body.String())
	assert.EqualValues(t, 7, result.Usage.InputTokens)
}

func TestSpeechHandlerForwardsAudioAsIs(t *testing.T) {
	t.Parallel()

	h := nonStreamHandlerNamed(t, "speech")
	mt := h.request()

	gin.SetMode(gin.TestMode)

	// Audio is never parsed as JSON, even when its bytes look like an error.
	audio := "ID3\x04\x00" + errorBodies["flat code"]

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"audio/mpeg"}},
		Body:       io.NopCloser(strings.NewReader(audio)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, h.path, nil)

	result, err := h.handle(mt, c, resp)
	require.Nil(t, err)
	assert.Equal(t, "audio/mpeg", w.Header().Get("Content-Type"))
	assert.Equal(t, audio, w.Body.String())
	assert.EqualValues(t, 7, result.Usage.InputTokens)
}

func TestImagesHandlerKeepsEmptyAnswer(t *testing.T) {
	t.Parallel()

	// An answer without an image carries no failure to report.
	_, _, err := forwardNonStream(t, nonStreamHandlerNamed(t, "images"), `{"created":1,"data":[]}`)
	assert.Nil(t, err)
}
