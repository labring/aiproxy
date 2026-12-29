package antling_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/adaptor/antling"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAntLingChannelTypeNameToType(t *testing.T) {
	assert.Equal(t, int(model.ChannelTypeAntLing), model.ChannelTypeNameToType("antling"))
	assert.Equal(t, int(model.ChannelTypeAntLing), model.ChannelTypeNameToType("ant ling"))
	assert.Equal(t, int(model.ChannelTypeAntLing), model.ChannelTypeNameToType("蚂蚁百灵"))
}

func TestAntLingAdaptorMetadata(t *testing.T) {
	a := &antling.Adaptor{}
	meta := a.Metadata()

	assert.Equal(t, "https://api.ant-ling.com", a.DefaultBaseURL())
	assert.NotEmpty(t, meta.Readme)
	assert.NotEmpty(t, meta.Models)
}

func TestAntLingAdaptorSupportMode(t *testing.T) {
	a := &antling.Adaptor{}

	assert.True(t, a.SupportMode(&meta.Meta{Mode: mode.ChatCompletions}))
	assert.True(t, a.SupportMode(&meta.Meta{Mode: mode.Anthropic}))
	assert.True(t, a.SupportMode(&meta.Meta{Mode: mode.Gemini}))
	assert.False(t, a.SupportMode(&meta.Meta{Mode: mode.Completions}))
	assert.False(t, a.SupportMode(&meta.Meta{Mode: mode.Embeddings}))
	assert.False(t, a.SupportMode(&meta.Meta{Mode: mode.Responses}))
}

const flash = "Ling-3.3-flash"

func TestLing33FlashPreset(t *testing.T) {
	require.NotEmpty(t, antling.ModelList)
	cfg := antling.ModelList[0]
	assert.Equal(t, flash, cfg.Model)
	assert.Equal(t, mode.ChatCompletions, cfg.Type)
	assert.Equal(t, model.ModelOwnerAntGroup, cfg.Owner)
	assert.InDelta(t, 0.0022, float64(cfg.Price.InputPrice), 1e-9)
	assert.InDelta(t, 0.0088, float64(cfg.Price.OutputPrice), 1e-9)
	assert.InDelta(t, 0.00022, float64(cfg.Price.CachedPrice), 1e-9)

	contextTokens, ok := cfg.MaxContextTokens()
	require.True(t, ok)
	assert.Equal(t, 1_000_000, contextTokens)

	outputTokens, ok := cfg.MaxOutputTokens()
	require.True(t, ok)
	assert.Equal(t, 32_000, outputTokens)

	vision, ok := cfg.SupportVision()
	require.True(t, ok)
	assert.True(t, vision)

	tools, ok := cfg.SupportToolChoice()
	require.True(t, ok)
	assert.True(t, tools)
}

func TestAntLingGetRequestURL(t *testing.T) {
	const (
		root           = "https://api.ant-ling.com"
		chat           = root + "/v1/chat/completions"
		messages       = root + "/anthropic/v1/messages?beta=code"
		legacy         = "https://api.tbox.cn/api"
		legacyChat     = legacy + "/llm/v1/chat/completions"
		legacyMessages = legacy + "/anthropic/v1/messages?beta=code"
	)

	a := &antling.Adaptor{}
	ctx := &gin.Context{
		Request: httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/?beta=code", nil),
	}

	for _, tc := range []struct{ base, chat, messages string }{
		{"", chat, messages},
		{root, chat, messages},
		{root + "/v1", chat, messages},
		{root + "/anthropic", chat, messages},
		{root + "/anthropic/v1/", chat, messages},
		{legacy, legacyChat, legacyMessages},
		{legacy + "/llm", legacyChat, legacyMessages},
		{legacy + "/llm/v1", legacyChat, legacyMessages},
		{
			"https://proxy.example/api/llm/v1",
			"https://proxy.example/api/llm/v1/chat/completions",
			"https://proxy.example/api/llm/anthropic/v1/messages?beta=code",
		},
		{
			"https://proxy.example/p/v1?x=1",
			"https://proxy.example/p/v1/chat/completions?x=1",
			"https://proxy.example/p/anthropic/v1/messages?beta=code&x=1",
		},
	} {
		for m, want := range map[mode.Mode]string{
			mode.ChatCompletions: tc.chat,
			mode.Gemini:          tc.chat,
			mode.Anthropic:       tc.messages,
		} {
			got, err := a.GetRequestURL(&meta.Meta{
				Mode:    m,
				Channel: meta.ChannelMeta{BaseURL: tc.base},
			}, nil, ctx)
			require.NoError(t, err)
			assert.Equal(t, http.MethodPost, got.Method)
			assert.Equal(t, want, got.URL, "mode=%s base=%q", m, tc.base)
		}
	}
}

func TestAntLingSetupRequestHeaderAnthropic(t *testing.T) {
	a := &antling.Adaptor{}
	m := &meta.Meta{Mode: mode.Anthropic, Channel: meta.ChannelMeta{Key: "test-key"}}
	incoming := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	incoming.Header.Set("Anthropic-Version", "custom-version")
	incoming.Header.Set("Anthropic-Beta", "computer-use-2025-01-24")

	for _, tc := range []struct {
		ctx           *gin.Context
		version, beta string
	}{
		{nil, anthropic.AnthropicVersion, ""},
		{&gin.Context{}, anthropic.AnthropicVersion, ""},
		{&gin.Context{Request: incoming}, "custom-version", "computer-use-2025-01-24"},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		req.Header.Set("Authorization", "Bearer old")
		require.NoError(t, a.SetupRequestHeader(m, nil, tc.ctx, req))
		assert.NotContains(t, req.Header, "Authorization")
		assert.Equal(t, "test-key", req.Header.Get("X-Api-Key"))
		assert.Equal(t, tc.version, req.Header.Get("Anthropic-Version"))
		assert.Equal(t, tc.beta, req.Header.Get("Anthropic-Beta"))
	}
}

func convert(t *testing.T, m mode.Mode, modelName, body string) map[string]any {
	t.Helper()

	return convertWithMeta(t, &meta.Meta{Mode: m, ActualModel: modelName}, body)
}

func convertWithMeta(t *testing.T, mt *meta.Meta, body string) map[string]any {
	t.Helper()

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/",
		strings.NewReader(body),
	)
	result, err := (&antling.Adaptor{}).ConvertRequest(mt, nil, req)
	require.NoError(t, err)

	data, err := io.ReadAll(result.Body)
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, json.Unmarshal(data, &got))
	assert.Equal(t, mt.ActualModel, got["model"])

	return got
}

func TestLing33FlashThinking(t *testing.T) {
	for _, tc := range []struct {
		mode       mode.Mode
		body, want string
	}{
		{mode.Anthropic, `{"output_config":{"effort":"none"}}`, "disabled"},
		{mode.Anthropic, `{"output_config":{"effort":"high"}}`, "enabled"},
		{mode.ChatCompletions, `{"model":"Ling-3.3-flash","reasoning_effort":"none"}`, "disabled"},
		{mode.ChatCompletions, `{"reasoning_effort":"high"}`, "enabled"},
		{mode.ChatCompletions, `{"messages":[{"role":"user","content":"hello"}]}`, ""},
		{mode.ChatCompletions, `{"thinking":{"type":"disabled"}}`, "disabled"},
		{mode.Gemini, `{"generationConfig":{"thinkingConfig":{"thinkingBudget":0}}}`, "disabled"},
		{mode.Gemini, `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH"}}}`, "enabled"},
	} {
		got := convert(t, tc.mode, flash, tc.body)
		assert.NotContains(t, got, "reasoning_effort", tc.body)
		assert.NotContains(t, got, "output_config", tc.body)

		if tc.want == "" {
			assert.NotContains(t, got, "thinking")
		} else {
			assert.Equal(t, map[string]any{"type": tc.want}, got["thinking"], tc.body)
		}
	}
}

func TestLing33FlashGeminiHistory(t *testing.T) {
	got := convert(t, mode.Gemini, flash, `{"contents":[{"role":"model",
		"parts":[{"thought":true,"text":"plan"},{"text":"ok"}]}]}`)
	assert.JSONEq(t, `[{"role":"assistant","reasoning_content":"plan","content":"ok"}]`,
		mustMarshalMessages(t, got))
}

func TestLing33FlashNativeThinking(t *testing.T) {
	got := convert(t, mode.Anthropic, flash, `{"thinking":{"type":"disabled"},
		"output_config":{"effort":"high","format":{"type":"json_schema"}},
		"temperature":0.4,"top_p":0.8}`)
	assert.Equal(t, map[string]any{"type": "disabled"}, got["thinking"])
	assert.Equal(
		t,
		map[string]any{"format": map[string]any{"type": "json_schema"}},
		got["output_config"],
	)
	assert.EqualValues(t, 32000, got["max_tokens"])
	assert.Equal(t, 0.4, got["temperature"])
	assert.Equal(t, 0.8, got["top_p"])
}

func TestAntLingMessagesMaxTokens(t *testing.T) {
	for _, tc := range []struct {
		model, body string
		want        float64
	}{
		{flash, `{"messages":[]}`, 32000},
		{flash, `{"max_tokens":null}`, 32000},
		{flash, `{"max_tokens":1024}`, 1024},
		{flash, `{"max_tokens":4096}`, 4096},
		{"Ling-1T", `{"messages":[]}`, 4096},
		{"proxy/" + flash + "-other", `{"messages":[]}`, 4096},
	} {
		got := convert(t, mode.Anthropic, tc.model, tc.body)
		assert.Equal(t, tc.want, got["max_tokens"])
	}
}

func mustMarshalMessages(t *testing.T, got map[string]any) string {
	t.Helper()

	messages, err := json.Marshal(got["messages"])
	require.NoError(t, err)

	return string(messages)
}

func TestLing33FlashImages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/image" {
			http.NotFound(w, r)
			return
		}

		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, "png")
	}))
	defer server.Close()

	base := server.URL
	bodies := map[mode.Mode]string{
		mode.ChatCompletions: `{"model":"Ling-3.3-flash","reasoning_effort":"high",
            "messages":[{"role":"user","content":[
            {"type":"text","text":"hello"},
            {"type":"image_url","image_url":{"url":"` + base + `/image","detail":"high"}},
            {"type":"image_url","image_url":{"url":"data:image/jpeg;base64,YQ==","detail":"high"}}
        ]}]}`,
		mode.Gemini: `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH"}},
            "contents":[{"role":"user","parts":[
            {"text":"hello"},
            {"fileData":{"mimeType":"image/png","fileUri":"` + base + `/image"}},
            {"inlineData":{"mimeType":"image/jpeg","data":"YQ=="}}
        ]}]}`,
		mode.Anthropic: `{"thinking":{"type":"enabled"},"temperature":0.6,"top_p":0.8,
            "messages":[{"role":"user","content":[
            {"type":"image","source":{"type":"url","url":"` + base + `/image"}},
            {"type":"tool_result","tool_use_id":"id","content":[
                {"type":"image","source":{"type":"url","url":"` + base + `/image"}},
                {"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"YQ=="}}
            ]}
        ]}]}`,
	}

	const chatMessages = `[{"role":"user","content":[
            {"type":"text","text":"hello"},
            {"type":"image_url","image_url":{"url":"data:image/png;base64,cG5n"}},
            {"type":"image_url","image_url":{"url":"data:image/jpeg;base64,YQ=="}}
        ]}]`

	const anthropicMessages = `[{"role":"user","content":[
            {"type":"image","source":{"type":"base64","media_type":"image/png","data":"cG5n"}},
            {"type":"tool_result","tool_use_id":"id","content":[
                {"type":"image","source":{"type":"base64","media_type":"image/png","data":"cG5n"}},
                {"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"YQ=="}}
            ]}
        ]}]`

	for _, models := range []struct{ origin, actual string }{
		{"alias", flash},
		{flash, "inclusionai/" + flash},
		{"alias", "inclusionai/" + flash},
		{flash, "deployment-1"},
	} {
		t.Run(models.origin+"-to-"+models.actual, func(t *testing.T) {
			for m, body := range bodies {
				got := convertWithMeta(t, &meta.Meta{
					Mode:           m,
					OriginModel:    models.origin,
					ActualModel:    models.actual,
					Channel:        meta.ChannelMeta{Type: model.ChannelTypeAntLing},
					ChannelConfigs: model.ChannelConfigs{"disable_auto_image_url_to_base64": true},
				}, body)
				assert.Equal(t, map[string]any{"type": "enabled"}, got["thinking"], m)
				assert.NotContains(t, got, "reasoning_effort", m)

				want := chatMessages
				if m == mode.Anthropic {
					want = anthropicMessages

					assert.Equal(t, float64(32000), got["max_tokens"])
					assert.Equal(t, 0.6, got["temperature"])
					assert.Equal(t, 0.8, got["top_p"])
				}

				assert.JSONEq(t, want, mustMarshalMessages(t, got), m)
			}
		})
	}

	for m, body := range bodies {
		bad := strings.Replace(body, "/image", "/missing", 1)
		requireImageError(t, m, bad, "404")
	}
}

func requireImageError(t *testing.T, m mode.Mode, body, want string) {
	t.Helper()

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/",
		strings.NewReader(body),
	)
	_, err := (&antling.Adaptor{}).ConvertRequest(&meta.Meta{Mode: m, ActualModel: flash}, nil, req)
	require.ErrorContains(t, err, want, m)
}

func TestLing33FlashMessagesInvalidImage(t *testing.T) {
	for _, tc := range []struct{ block, want string }{
		{`{"type":"tool_result","content":[
            {"type":"image","source":{"type":"url","url":"bad-url"}}
        ]}`, "not an image url"},
		{`{"type":"image","source":{"type":"url"}}`, "url"},
		{`{"type":"image","source":{"type":"file","file_id":"id"}}`, "base64"},
	} {
		body := `{"messages":[{"role":"user","content":[` + tc.block + `]}]}`
		requireImageError(t, mode.Anthropic, body, tc.want)
	}
}

func TestOtherAntLingMessagesKeepImageURLOnFailure(t *testing.T) {
	const messages = `[{"role":"user","content":[
		{"type":"image","source":{"type":"url","url":"bad-url"}}
	]}]`

	for _, actual := range []string{
		"inclusionai/Ling-1T", "Ling-3.2-flash", "inclusionai/Ling-3.2-flash",
		"Ling-3.2-air", "Ling-3.1-flash", "Ling-3.0-flash", "Ling-3.0-flash-VL", "Ling-3.0-tiny",
	} {
		got := convertWithMeta(t, &meta.Meta{
			Mode:        mode.Anthropic,
			OriginModel: flash,
			ActualModel: actual,
		}, `{"messages":`+messages+`}`)
		assert.Equal(t, float64(4096), got["max_tokens"], actual)
		assert.JSONEq(t, messages, mustMarshalMessages(t, got), actual)
	}
}
