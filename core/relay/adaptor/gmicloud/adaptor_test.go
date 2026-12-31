package gmicloud_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/gmicloud"
	"github.com/labring/aiproxy/core/relay/adaptors"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

func TestRegistered(t *testing.T) {
	a, ok := adaptors.GetAdaptor(model.ChannelTypeGMICloud)
	require.True(t, ok)
	require.IsType(t, &gmicloud.Adaptor{}, a)
	require.Equal(t, "gmi cloud", model.ChannelTypeGMICloud.String())
}

func TestSupportMode(t *testing.T) {
	a := &gmicloud.Adaptor{}

	for _, m := range []mode.Mode{mode.ChatCompletions, mode.Anthropic} {
		require.True(t, a.SupportMode(meta.NewMeta(nil, m, "m", model.ModelConfig{})))
	}

	for _, m := range []mode.Mode{
		mode.Completions,
		mode.Embeddings,
		mode.Rerank,
		mode.ImagesGenerations,
		mode.AudioSpeech,
	} {
		require.False(t, a.SupportMode(meta.NewMeta(nil, m, "m", model.ModelConfig{})))
	}
}

func TestDefaultBaseURL(t *testing.T) {
	require.Equal(t, "https://api.gmi-serving.com/v1", (&gmicloud.Adaptor{}).DefaultBaseURL())
}

func TestChatCompletions(t *testing.T) {
	const toolCall = `{"id":"call_1","type":"function","function":{"name":"query_weather","arguments":"{\"city\":\"Qingdao\"}"}}`

	for _, tc := range []struct {
		name, contentType, response string
		stream                      bool
	}{
		{
			name:        "non-streaming",
			contentType: "application/json",
			response: `{"id":"1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[` +
				toolCall + `]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":9,"completion_tokens":12,"total_tokens":21}}`,
		},
		{
			name:        "streaming",
			contentType: "text/event-stream",
			stream:      true,
			response: `data: {"id":"1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"tool_calls":[` +
				`{"index":0,` + toolCall[1:] + `]},"finish_reason":"tool_calls"}]}` + "\n\n" +
				`data: {"id":"1","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":9,"completion_tokens":12,"total_tokens":21}}` +
				"\n\ndata: [DONE]\n\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					if err != nil || r.URL.Path != "/v1/chat/completions" ||
						r.Header.Get("Authorization") != "Bearer test-key" ||
						!strings.Contains(string(body), `"query_weather"`) {
						w.WriteHeader(http.StatusBadRequest)
						return
					}

					w.Header().Set("Content-Type", tc.contentType)
					_, _ = io.WriteString(w, tc.response)
				}),
			)
			defer server.Close()

			a := &gmicloud.Adaptor{}
			m := meta.NewMeta(
				&model.Channel{BaseURL: server.URL + "/v1", Key: "test-key"},
				mode.ChatCompletions,
				"deepseek-ai/DeepSeek-V4-Pro",
				model.ModelConfig{},
			)

			body := `{"model":"deepseek-ai/DeepSeek-V4-Pro","messages":[{"role":"user","content":"weather?"}],` +
				`"tools":[{"type":"function","function":{"name":"query_weather","parameters":{"type":"object"}}}]`
			if tc.stream {
				body += `,"stream":true`
			}

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequestWithContext(
				context.Background(),
				http.MethodPost,
				"/v1/chat/completions",
				strings.NewReader(body+"}"),
			)

			converted, err := a.ConvertRequest(m, nil, c.Request)
			require.NoError(t, err)

			requestURL, err := a.GetRequestURL(m, nil, c)
			require.NoError(t, err)

			req, err := http.NewRequestWithContext(
				context.Background(),
				requestURL.Method,
				requestURL.URL,
				converted.Body,
			)
			require.NoError(t, err)
			require.NoError(t, a.SetupRequestHeader(m, nil, c, req))

			resp, err := a.DoRequest(m, nil, c, req)
			require.NoError(t, err)

			defer resp.Body.Close()

			require.Equal(t, http.StatusOK, resp.StatusCode)

			result, relayErr := a.DoResponse(m, nil, c, resp)
			require.Nil(t, relayErr)
			require.Equal(t, model.ZeroNullInt64(21), result.Usage.TotalTokens)
			require.Contains(t, recorder.Body.String(), "query_weather")
		})
	}
}

func TestListModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		_, _ = io.WriteString(
			w,
			`{"object":"list","data":[{"id":"deepseek-ai/DeepSeek-V4-Pro","object":"model"}]}`,
		)
	}))
	defer server.Close()

	var lister adaptor.ModelCatalogLister = &gmicloud.Adaptor{}

	models, err := lister.ListModels(
		context.Background(),
		&model.Channel{Key: "test-key"},
		server.URL+"/v1",
	)
	require.NoError(t, err)
	require.Equal(t, []adaptor.ModelCatalogItem{{"id": "deepseek-ai/DeepSeek-V4-Pro"}}, models)
}
