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
		root     = "https://api.ant-ling.com"
		chat     = root + "/v1/chat/completions"
		messages = root + "/anthropic/v1/messages?beta=code"
		legacy   = "https://api.tbox.cn/api"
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
		{legacy, legacy + "/llm/v1/chat/completions", legacy + "/anthropic/v1/messages?beta=code"},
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

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/",
		strings.NewReader(body),
	)
	result, err := (&antling.Adaptor{}).ConvertRequest(
		&meta.Meta{Mode: m, ActualModel: modelName},
		nil,
		req,
	)
	require.NoError(t, err)

	data, err := io.ReadAll(result.Body)
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, json.Unmarshal(data, &got))
	assert.Equal(t, modelName, got["model"])

	return got
}

func TestLing33FlashThinking(t *testing.T) {
	for _, tc := range []struct {
		mode       mode.Mode
		body, want string
	}{
		{mode.ChatCompletions, `{"model":"Ling-3.3-flash","reasoning_effort":"none"}`, "disabled"},
		{mode.ChatCompletions, `{"reasoning_effort":"high"}`, "enabled"},
		{mode.ChatCompletions, `{"messages":[{"role":"user","content":"hello"}]}`, ""},
		{mode.ChatCompletions, `{"thinking":{"type":"disabled"}}`, "disabled"},
		{mode.Gemini, `{"generationConfig":{"thinkingConfig":{"thinkingBudget":0}}}`, "disabled"},
		{mode.Gemini, `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH"}}}`, "enabled"},
	} {
		got := convert(t, tc.mode, flash, tc.body)
		assert.NotContains(t, got, "reasoning_effort", tc.body)

		if tc.want == "" {
			assert.NotContains(t, got, "thinking")
		} else {
			assert.Equal(t, map[string]any{"type": tc.want}, got["thinking"], tc.body)
		}
	}
}

func TestAntLingMessagesMaxTokens(t *testing.T) {
	for _, tc := range []struct {
		model, body string
		want        float64
	}{
		{flash, `{"messages":[]}`, 32000},
		{flash, `{"max_tokens":1024}`, 1024},
		{flash, `{"max_tokens":4096}`, 4096},
		{"Ling-1T", `{"messages":[]}`, 4096},
	} {
		got := convert(t, mode.Anthropic, tc.model, tc.body)
		assert.Equal(t, tc.want, got["max_tokens"])
	}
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

	for m, body := range map[mode.Mode]string{
		mode.ChatCompletions: `{"model":"Ling-3.3-flash","messages":[{"role":"user","content":[
            {"type":"text","text":"hello"},
            {"type":"image_url","image_url":{"url":"` + server.URL + `/image"}},
            {"type":"image_url","image_url":{"url":"data:image/jpeg;base64,YQ==","detail":"high"}}
        ]}]}`,
		mode.Gemini: `{"contents":[{"role":"user","parts":[
            {"text":"hello"},
            {"fileData":{"mimeType":"image/png","fileUri":"` + server.URL + `/image"}},
            {"inlineData":{"mimeType":"image/jpeg","data":"YQ=="}}
        ]}]}`,
	} {
		got := convert(t, m, flash, body)
		messages, err := json.Marshal(got["messages"])
		require.NoError(t, err)
		assert.JSONEq(t, `[{"role":"user","content":[
            {"type":"text","text":"hello"},
            {"type":"image_url","image_url":{"url":"data:image/png;base64,cG5n"}},
            {"type":"image_url","image_url":{"url":"data:image/jpeg;base64,YQ=="}}
        ]}]`, string(messages))

		bad := strings.Replace(body, "/image", "/missing", 1)
		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/",
			strings.NewReader(bad),
		)
		_, err = (&antling.Adaptor{}).ConvertRequest(
			&meta.Meta{Mode: m, ActualModel: flash},
			nil,
			req,
		)
		require.ErrorContains(t, err, "404")
	}
}
