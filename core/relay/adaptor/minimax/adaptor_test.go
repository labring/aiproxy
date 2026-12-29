//nolint:testpackage
package minimax

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetAPIKeyAndGroupID(t *testing.T) {
	t.Run("api key only", func(t *testing.T) {
		apiKey, groupID, err := GetAPIKeyAndGroupID("test-key")
		require.NoError(t, err)
		assert.Equal(t, "test-key", apiKey)
		assert.Empty(t, groupID)
	})

	t.Run("api key and group id", func(t *testing.T) {
		apiKey, groupID, err := GetAPIKeyAndGroupID("test-key|test-group")
		require.NoError(t, err)
		assert.Equal(t, "test-key", apiKey)
		assert.Equal(t, "test-group", groupID)
	})

	t.Run("empty api key rejected", func(t *testing.T) {
		_, _, err := GetAPIKeyAndGroupID("|test-group")
		require.Error(t, err)
	})
}

func TestMinimaxAdaptorSupportMode(t *testing.T) {
	a := &Adaptor{}

	assert.True(t, a.SupportMode(&meta.Meta{Mode: mode.ChatCompletions}))
	assert.True(t, a.SupportMode(&meta.Meta{Mode: mode.Embeddings}))
	assert.True(t, a.SupportMode(&meta.Meta{Mode: mode.AudioSpeech}))
	assert.True(t, a.SupportMode(&meta.Meta{Mode: mode.Anthropic}))
	assert.True(t, a.SupportMode(&meta.Meta{Mode: mode.Gemini}))
	assert.False(t, a.SupportMode(&meta.Meta{Mode: mode.Completions}))
	assert.False(t, a.SupportMode(&meta.Meta{Mode: mode.Responses}))
}

func TestMinimaxGetRequestURLAnthropic(t *testing.T) {
	gin.SetMode(gin.TestMode)

	a := &Adaptor{}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1/messages?beta=true",
		nil,
	)

	testCases := []struct {
		name    string
		baseURL string
		wantURL string
	}{
		{
			name:    "new openai compatible base",
			baseURL: baseURL,
			wantURL: "https://api.minimaxi.com/anthropic/v1/messages?beta=true",
		},
		{
			name:    "legacy openai compatible base",
			baseURL: legacyBaseURL,
			wantURL: "https://api.minimaxi.com/anthropic/v1/messages?beta=true",
		},
		{
			name:    "anthropic base kept as is",
			baseURL: anthropicBaseURL,
			wantURL: "https://api.minimaxi.com/anthropic/v1/messages?beta=true",
		},
		{
			name:    "proxy base preserves host",
			baseURL: "https://xxx.proxyxxx.com/v1",
			wantURL: "https://xxx.proxyxxx.com/anthropic/v1/messages?beta=true",
		},
		{
			name:    "proxy base preserves prefix",
			baseURL: "https://xxx.proxyxxx.com/minimax/v1",
			wantURL: "https://xxx.proxyxxx.com/minimax/anthropic/v1/messages?beta=true",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			reqURL, err := a.GetRequestURL(&meta.Meta{
				Mode: mode.Anthropic,
				Channel: meta.ChannelMeta{
					BaseURL: tc.baseURL,
				},
			}, nil, ctx)

			require.NoError(t, err)
			assert.Equal(t, http.MethodPost, reqURL.Method)
			assert.Equal(t, tc.wantURL, reqURL.URL)
		})
	}
}

func TestMinimaxGetRequestURLChat(t *testing.T) {
	a := &Adaptor{}

	testCases := []struct {
		name           string
		baseURL        string
		channelConfigs map[string]any
		wantURL        string
	}{
		{
			name:    "default base",
			baseURL: baseURL,
			wantURL: baseURL + "/text/chatcompletion_v2",
		},
		{
			name:    "legacy base",
			baseURL: legacyBaseURL,
			wantURL: "https://api.minimax.chat/v1/text/chatcompletion_v2",
		},
		{
			name:    "proxy base preserves host",
			baseURL: "https://xxx.proxyxxx.com/v1",
			wantURL: "https://xxx.proxyxxx.com/v1/text/chatcompletion_v2",
		},
		{
			name:    "proxy base preserves prefix",
			baseURL: "https://xxx.proxyxxx.com/minimax/v1",
			wantURL: "https://xxx.proxyxxx.com/minimax/v1/text/chatcompletion_v2",
		},
		{
			name:    "config switches to chat completions path",
			baseURL: "https://xxx.proxyxxx.com/minimax/v1",
			channelConfigs: map[string]any{
				"use_chat_completions_path": true,
			},
			wantURL: "https://xxx.proxyxxx.com/minimax/v1/chat/completions",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			reqURL, err := a.GetRequestURL(&meta.Meta{
				Mode: mode.ChatCompletions,
				Channel: meta.ChannelMeta{
					BaseURL: tc.baseURL,
				},
				ChannelConfigs: tc.channelConfigs,
			}, nil, nil)

			require.NoError(t, err)
			assert.Equal(t, http.MethodPost, reqURL.Method)
			assert.Equal(t, tc.wantURL, reqURL.URL)
		})
	}
}

func TestMinimaxMetadataConfigSchema(t *testing.T) {
	a := &Adaptor{}
	metaInfo := a.Metadata()

	properties, ok := metaInfo.ConfigSchema["properties"].(map[string]any)
	require.True(t, ok)

	field, ok := properties["use_chat_completions_path"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "boolean", field["type"])
}

func TestMinimaxGetRequestURLEmbeddingsGroupIDOptional(t *testing.T) {
	a := &Adaptor{}

	t.Run("without group id", func(t *testing.T) {
		reqURL, err := a.GetRequestURL(&meta.Meta{
			Mode: mode.Embeddings,
			Channel: meta.ChannelMeta{
				BaseURL: baseURL,
				Key:     "test-key",
			},
		}, nil, nil)

		require.NoError(t, err)
		assert.Equal(t, baseURL+"/embeddings", reqURL.URL)
	})

	t.Run("with group id", func(t *testing.T) {
		reqURL, err := a.GetRequestURL(&meta.Meta{
			Mode: mode.Embeddings,
			Channel: meta.ChannelMeta{
				BaseURL: baseURL,
				Key:     "test-key|test-group",
			},
		}, nil, nil)

		require.NoError(t, err)
		assert.Equal(t, baseURL+"/embeddings?GroupId=test-group", reqURL.URL)
	})
}

func TestMinimaxSetupRequestHeaderAnthropic(t *testing.T) {
	gin.SetMode(gin.TestMode)

	a := &Adaptor{}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1/messages",
		nil,
	)
	ctx.Request.Header.Set("Anthropic-Version", "2023-06-01")
	ctx.Request.Header.Add("Anthropic-Beta", "token-efficient-tools-2025-02-19")
	ctx.Request.Header.Add("Anthropic-Beta", "context-management-2025-06-27")

	req := httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"https://api.minimaxi.com/anthropic/v1/messages",
		nil,
	)

	err := a.SetupRequestHeader(&meta.Meta{
		Mode:        mode.Anthropic,
		ActualModel: "MiniMax-M2.1",
		Channel: meta.ChannelMeta{
			Key: "test-key|test-group",
		},
	}, nil, ctx, req)

	require.NoError(t, err)
	assert.Empty(t, req.Header.Get("Authorization"))
	assert.Equal(t, "test-key", req.Header.Get(anthropic.AnthropicTokenHeader))
	assert.Equal(t, "2023-06-01", req.Header.Get("Anthropic-Version"))
	assert.Equal(
		t,
		"token-efficient-tools-2025-02-19,context-management-2025-06-27",
		req.Header.Get("Anthropic-Beta"),
	)
}

func TestM4Preset(t *testing.T) {
	cfg := ModelList[0]
	assert.Equal(t, "MiniMax-M4", cfg.Model)
	assert.Equal(t, model.NewModelConfig(
		model.WithModelConfigMaxContextTokens(1_000_000),
		model.WithModelConfigMaxOutputTokens(256_000),
		model.WithModelConfigVision(true),
		model.WithModelConfigToolChoice(true),
	), cfg.Config)
	assert.Equal(t, model.Price{
		InputPrice: 0.005, OutputPrice: 0.02, CachedPrice: 0.0003,
	}, cfg.Price)
	assert.Equal(t, "MiniMax-M1", ModelList[1].Model)
}

func TestM4DefaultChatPath(t *testing.T) {
	const (
		legacy = "/text/chatcompletion_v2"
		chat   = "/chat/completions"
	)

	for _, tc := range []struct {
		actual    string
		config    model.ChannelConfigs
		path      string
		wantUsage bool
	}{
		{miniMaxM4, nil, chat, true},
		{"provider/MiniMax-M4", nil, chat, true},
		{"deployment", nil, chat, true},
		{miniMaxM4, model.ChannelConfigs{"use_chat_completions_path": false}, legacy, false},
		{miniMaxM4, model.ChannelConfigs{"use_chat_completions_path": true}, chat, true},
		{"MiniMax-M4-Highspeed", nil, legacy, false},
		{"MiniMax-M3", model.ChannelConfigs{"use_chat_completions_path": true}, chat, false},
		{"MiniMax-M1", nil, legacy, false},
		{"abab6.5-chat", nil, legacy, false},
	} {
		for _, m := range []mode.Mode{mode.ChatCompletions, mode.Gemini} {
			mt := &meta.Meta{
				Mode: m, OriginModel: miniMaxM4, ActualModel: tc.actual,
				Channel: meta.ChannelMeta{BaseURL: baseURL}, ChannelConfigs: tc.config,
			}
			target, err := (&Adaptor{}).GetRequestURL(mt, nil, nil)
			require.NoError(t, err)
			assert.Equal(t, baseURL+tc.path, target.URL, tc.actual)

			if m == mode.ChatCompletions {
				got := convertWithMeta(t, mt, `{"stream":true}`)
				if tc.wantUsage {
					assert.Equal(
						t,
						map[string]any{"include_usage": true},
						got["stream_options"],
						tc.actual,
					)
				} else {
					assert.NotContains(t, got, "stream_options", tc.actual)
				}
			}
		}
	}
}

func convertM4(t *testing.T, m mode.Mode, body string) map[string]any {
	t.Helper()

	mt := &meta.Meta{Mode: m, ActualModel: miniMaxM4, Channel: meta.ChannelMeta{BaseURL: baseURL}}

	return convertWithMeta(t, mt, body)
}

func convertWithMeta(t *testing.T, mt *meta.Meta, body string) map[string]any {
	t.Helper()

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/",
		strings.NewReader(body),
	)
	res, err := (&Adaptor{}).ConvertRequest(mt, nil, req)
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&got))

	return got
}

func TestM4NullStreamOptions(t *testing.T) {
	got := convertM4(t, mode.ChatCompletions, `{"stream":true,"stream_options":null}`)
	assert.Equal(t, map[string]any{"include_usage": true}, got["stream_options"])
}

func TestM4JSONAndTools(t *testing.T) {
	for _, choice := range []string{`"required"`, `{"type":"function","function":{"name":"lookup"}}`} {
		got := convertM4(
			t,
			mode.ChatCompletions,
			`{"temperature":0.2,"top_p":0.4,"reasoning_effort":"max",
            "response_format":{"type":"json_object"},"parallel_tool_calls":false,"tool_choice":`+choice+`}`,
		)
		assert.Equal(t, map[string]any{"type": "json_object"}, got["response_format"])
		assert.Equal(t, "max", got["reasoning_effort"])
		assert.Equal(t, false, got["parallel_tool_calls"])
		assert.NotContains(t, got, "temperature")
		assert.NotContains(t, got, "top_p")
		data, err := json.Marshal(got["tool_choice"])
		require.NoError(t, err)
		assert.JSONEq(t, choice, string(data))
	}

	got := convertM4(t, mode.Gemini, `{"generationConfig":{"responseMimeType":"application/json",
        "temperature":0.4,"topP":0.7,"thinkingConfig":{"thinkingLevel":"MAX"}},
        "toolConfig":{"functionCallingConfig":{"mode":"ANY"}}}`)
	assert.Equal(t, map[string]any{"type": "json_object"}, got["response_format"])
	assert.Equal(t, "required", got["tool_choice"])
	assert.Equal(t, "max", got["reasoning_effort"])
	assert.NotContains(t, got, "temperature")
	assert.NotContains(t, got, "top_p")
}

func TestM4AdaptiveThinking(t *testing.T) {
	for m, body := range map[mode.Mode]string{
		mode.ChatCompletions: `{"model":"MiniMax-M4","reasoning_effort":"none","thinking":{"type":"disabled"}}`,
		mode.Gemini:          `{"generationConfig":{"thinkingConfig":{"thinkingBudget":0}}}`,
		mode.Anthropic:       `{"max_tokens":4096,"thinking":{"type":"disabled"},"output_config":{"effort":"none"}}`,
	} {
		got := convertM4(t, m, body)
		assert.NotContains(t, got, "reasoning_effort")
		assert.NotContains(t, got, "thinking")

		if m == mode.Anthropic {
			assert.NotContains(t, got["output_config"], "effort")
			assert.Equal(t, float64(4096), got["max_tokens"])
		}
	}

	for _, choice := range []string{`{"type":"any"}`, `{"type":"tool","name":"lookup"}`} {
		got := convertM4(t, mode.Anthropic, `{"thinking":{"type":"enabled","budget_tokens":8000},
            "output_config":{"effort":"max"},"temperature":0.3,"top_p":0.6,"tool_choice":`+choice+`}`)
		assert.Equal(t, float64(128000), got["max_tokens"])
		assert.Equal(t, map[string]any{"effort": "max"}, got["output_config"])
		assert.NotContains(t, got, "temperature")
		assert.NotContains(t, got, "top_p")
		assert.NotContains(t, got, "thinking")
		data, err := json.Marshal(got["tool_choice"])
		require.NoError(t, err)
		assert.JSONEq(t, choice, string(data))
	}
}

func TestM4USHosting(t *testing.T) {
	for _, tc := range []struct {
		mode  mode.Mode
		body  string
		valid bool
	}{
		{mode.ChatCompletions, `{"messages":[]}`, true},
		{mode.ChatCompletions, `{"tool_choice":null}`, true},
		{mode.ChatCompletions, `{"parallel_tool_calls":null}`, true},
		{mode.Anthropic, `{"tool_choice":null}`, true},
		{mode.Anthropic, `{"tool_choice":{"type":"auto","disable_parallel_tool_use":null}}`, true},
		{mode.Anthropic, `{"output_config":{"format":null}}`, true},
		{mode.Anthropic, `{"output_config":{"format":{"type":"json_schema"}}}`, false},
		{mode.Anthropic, `{"tool_choice":{"type":"auto","disable_parallel_tool_use":false}}`, false},
		{mode.ChatCompletions, `{"parallel_tool_calls":true}`, false},
		{mode.ChatCompletions, `{"tool_choice":"auto","response_format":{"type":"text"}}`, true},
		{mode.ChatCompletions, `{"response_format":{"type":"json_object"}}`, false},
		{mode.ChatCompletions, `{"tool_choice":"required"}`, false},
		{mode.ChatCompletions, `{"parallel_tool_calls":false}`, false},
		{mode.Anthropic, `{"tool_choice":{"type":"any"}}`, false},
		{mode.Gemini, `{"generationConfig":{"responseMimeType":"application/json"}}`, false},
	} {
		mt := &meta.Meta{
			Mode:        tc.mode,
			ActualModel: miniMaxM4,
			Channel:     meta.ChannelMeta{BaseURL: "https://api-us.minimax.io/v1"},
		}
		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/",
			strings.NewReader(tc.body),
		)

		_, err := (&Adaptor{}).ConvertRequest(mt, nil, req)
		if tc.valid {
			assert.NoError(t, err, tc.body)
		} else {
			require.ErrorContains(t, err, "api-us.minimax.io")

			var requestErr interface{ StatusCode() int }
			require.ErrorAs(t, err, &requestErr)
			assert.Equal(t, http.StatusBadRequest, requestErr.StatusCode())
		}
	}
}

func TestM4MinimumEffort(t *testing.T) {
	for _, budget := range []string{"1", "1024", "1025"} {
		got := convertM4(
			t,
			mode.Gemini,
			`{"generationConfig":{"thinkingConfig":{"thinkingBudget":`+budget+`}}}`,
		)
		assert.Equal(t, "low", got["reasoning_effort"], budget)
	}

	got := convertM4(t, mode.ChatCompletions, `{"reasoning_effort":"minimal"}`)
	assert.Equal(t, "low", got["reasoning_effort"])
	got = convertM4(t, mode.Anthropic, `{"output_config":{"effort":"minimal"}}`)
	assert.Equal(t, map[string]any{"effort": "low"}, got["output_config"])
}
