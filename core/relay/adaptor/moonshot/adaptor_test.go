//nolint:testpackage
package moonshot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdaptorSupportMode(t *testing.T) {
	adaptor := &Adaptor{}

	supportedModes := []mode.Mode{
		mode.ChatCompletions,
		mode.Completions,
		mode.Embeddings,
		mode.Moderations,
		mode.ImagesGenerations,
		mode.ImagesEdits,
		mode.AudioSpeech,
		mode.AudioTranscription,
		mode.AudioTranslation,
		mode.Rerank,
		mode.ParsePdf,
		mode.VideoGenerationsJobs,
		mode.VideoGenerationsGetJobs,
		mode.VideoGenerationsContent,
		mode.Anthropic,
		mode.Gemini,
	}
	for _, m := range supportedModes {
		if !adaptor.SupportMode(&meta.Meta{Mode: m}) {
			t.Fatalf("expected mode %s to be supported", m)
		}
	}

	unsupportedModes := []mode.Mode{
		mode.Responses,
		mode.ResponsesGet,
		mode.ResponsesDelete,
		mode.ResponsesCancel,
		mode.ResponsesInputItems,
	}
	for _, m := range unsupportedModes {
		if adaptor.SupportMode(&meta.Meta{Mode: m}) {
			t.Fatalf("expected mode %s to be unsupported", m)
		}
	}
}

func TestAdaptorRejectsResponsesMode(t *testing.T) {
	adaptor := &Adaptor{}
	m := meta.NewMeta(
		&coremodel.Channel{BaseURL: "https://api.moonshot.cn/v1"},
		mode.Responses,
		"moonshot-v1-8k",
		coremodel.ModelConfig{},
	)

	if _, err := adaptor.GetRequestURL(m, nil, nil); err == nil {
		t.Fatal("expected responses mode GetRequestURL to fail")
	}

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1/responses",
		nil,
	)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	if _, err := adaptor.ConvertRequest(m, nil, req); err == nil {
		t.Fatal("expected responses mode ConvertRequest to fail")
	}
}

func TestConvertChatCompletionsRequestMapsReasoningToKimiThinking(t *testing.T) {
	adaptor := &Adaptor{}
	m := &meta.Meta{
		OriginModel: "moonshot-v1-8k",
		Mode:        mode.ChatCompletions,
		ActualModel: "kimi-k2.6",
	}
	req := newJSONRequest(t, "/v1/chat/completions", `{
		"model":"moonshot-v1-8k",
		"messages":[{"role":"user","content":"hello"}],
		"reasoning_effort":"high"
	}`)

	payload := convertAndDecodePayload(t, adaptor, m, req)

	if _, exists := payload["reasoning_effort"]; exists {
		t.Fatal("expected reasoning_effort to be removed")
	}

	assertThinkingType(t, payload, "enabled")
}

func TestConvertGeminiRequestMapsThinkingToKimiThinking(t *testing.T) {
	adaptor := &Adaptor{}
	m := &meta.Meta{
		Mode:        mode.Gemini,
		ActualModel: "kimi-k2.6",
	}
	req := newJSONRequest(t, "/v1beta/models/gemini-2.5-pro:generateContent", `{
		"generationConfig": {
			"thinkingConfig": {
				"thinkingBudget": 2048,
				"includeThoughts": true
			}
		},
		"contents": [{"role":"user","parts":[{"text":"hello"}]}]
	}`)

	payload := convertAndDecodePayload(t, adaptor, m, req)

	if _, exists := payload["reasoning_effort"]; exists {
		t.Fatal("expected reasoning_effort to be removed")
	}

	assertThinkingType(t, payload, "enabled")
}

func TestConvertAnthropicRequestMapsThinkingToKimiThinking(t *testing.T) {
	adaptor := &Adaptor{}
	m := &meta.Meta{
		Mode:        mode.Anthropic,
		ActualModel: "kimi-k2.6",
	}
	req := newJSONRequest(t, "/v1/messages", `{
		"model":"claude-sonnet-4-5",
		"max_tokens":4096,
		"thinking":{"type":"disabled"},
		"messages":[{"role":"user","content":"hello"}]
	}`)

	payload := convertAndDecodePayload(t, adaptor, m, req)

	if _, exists := payload["reasoning_effort"]; exists {
		t.Fatal("expected reasoning_effort to be removed")
	}

	assertThinkingType(t, payload, "disabled")
}

func TestConvertChatCompletionsRequestDropsReasoningForNonToggleKimiModel(t *testing.T) {
	adaptor := &Adaptor{}
	m := &meta.Meta{
		Mode:        mode.ChatCompletions,
		ActualModel: "kimi-k2-thinking",
	}
	req := newJSONRequest(t, "/v1/chat/completions", `{
		"model":"kimi-k2-thinking",
		"messages":[{"role":"user","content":"hello"}],
		"reasoning_effort":"none"
	}`)

	payload := convertAndDecodePayload(t, adaptor, m, req)

	if _, exists := payload["reasoning_effort"]; exists {
		t.Fatal("expected reasoning_effort to be removed")
	}

	if _, exists := payload["thinking"]; exists {
		t.Fatal("expected thinking to be omitted for non-toggle Kimi model")
	}
}

func TestConvertRequestOmitsFixedSamplingParams(t *testing.T) {
	samplingKeys := []string{"temperature", "top_p", "presence_penalty", "frequency_penalty"}

	tests := []struct {
		model string
		keep  bool
	}{
		{model: "kimi-k2.6"},
		{model: "kimi-k2.7-code"},
		{model: "kimi-k2.7-code-highspeed"},
		{model: "kimi-k3"},
		{model: kimi32Flash},
		{model: "moonshotai/" + kimi32Flash},
		{model: "kimi-k3.1-pro"},
		{model: "kimi-k3.1-pro-highspeed"},
		{model: "kimi-k2-0905-preview", keep: true},
		{model: "moonshot-v1-8k", keep: true},
	}

	requests := []struct {
		mode mode.Mode
		path string
		body string
	}{
		{
			mode: mode.ChatCompletions,
			path: "/v1/chat/completions",
			body: `{
				"model":"m",
				"messages":[{"role":"user","content":"hello"}],
				"temperature":0.2,
				"top_p":0.9,
				"presence_penalty":0.1,
				"frequency_penalty":0.1
			}`,
		},
		{
			mode: mode.Gemini,
			path: "/",
			body: `{"generationConfig":{"temperature":0.2,"topP":0.9,"presencePenalty":0.1,"frequencyPenalty":0.1}}`,
		},
		{
			mode: mode.Anthropic,
			path: "/v1/messages",
			body: `{
				"model":"m",
				"max_tokens":16,
				"messages":[{"role":"user","content":"hello"}],
				"temperature":0.2,
				"top_p":0.9
			}`,
		},
	}

	for _, tt := range tests {
		for _, r := range requests {
			t.Run(tt.model+"/"+r.mode.String(), func(t *testing.T) {
				adaptor := &Adaptor{}
				m := &meta.Meta{
					Mode:        r.mode,
					ActualModel: tt.model,
				}

				payload := convertAndDecodePayload(t, adaptor, m, newJSONRequest(t, r.path, r.body))

				for _, key := range samplingKeys {
					if r.mode == mode.Anthropic &&
						(key == "presence_penalty" || key == "frequency_penalty") {
						continue
					}

					_, exists := payload[key]
					if tt.keep && !exists {
						t.Fatalf("expected %s to be forwarded for %s", key, tt.model)
					}

					if !tt.keep && exists {
						t.Fatalf(
							"expected %s to be omitted for %s, got %#v",
							key,
							tt.model,
							payload[key],
						)
					}
				}
			})
		}
	}
}

func newJSONRequest(t *testing.T, path, body string) *http.Request {
	t.Helper()

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		path,
		strings.NewReader(body),
	)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	req.Header.Set("Content-Type", "application/json")

	return req
}

func convertAndDecodePayload(
	t *testing.T,
	adaptor *Adaptor,
	m *meta.Meta,
	req *http.Request,
) map[string]any {
	t.Helper()

	result, err := adaptor.ConvertRequest(m, nil, req)
	if err != nil {
		t.Fatalf("ConvertRequest failed: %v", err)
	}

	bodyBytes, err := io.ReadAll(result.Body)
	if err != nil {
		t.Fatalf("failed to read converted body: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		t.Fatalf("failed to unmarshal converted body: %v", err)
	}

	return payload
}

func assertThinkingType(t *testing.T, payload map[string]any, expected string) {
	t.Helper()

	thinking, ok := payload["thinking"].(map[string]any)
	if !ok {
		t.Fatalf("expected thinking object, got %#v", payload["thinking"])
	}

	if thinking["type"] != expected {
		t.Fatalf("expected thinking.type=%s, got %#v", expected, thinking["type"])
	}
}

func TestKimi32FlashPreset(t *testing.T) {
	cfg := ModelList[0]
	assert.Equal(t, "kimi-k3.2-flash", cfg.Model)
	assert.Equal(t, coremodel.NewModelConfig(
		coremodel.WithModelConfigMaxContextTokens(1_048_576),
		coremodel.WithModelConfigMaxOutputTokens(1_048_576),
		coremodel.WithModelConfigVision(true),
		coremodel.WithModelConfigToolChoice(true),
	), cfg.Config)
	assert.Equal(t, coremodel.Price{
		InputPrice: 0.002, OutputPrice: 0.008, CachedPrice: 0.00004, CacheCreationPrice: 0.002,
	}, cfg.Price)
	assert.Equal(t, "moonshot-v1-8k", ModelList[1].Model)
}

func TestKimi32FlashEffortAndLimit(t *testing.T) {
	for m, body := range map[mode.Mode]string{
		mode.ChatCompletions: `{"max_tokens":33,"reasoning_effort":"%s","thinking":{"type":"enabled"}}`,
		mode.Anthropic:       `{"max_tokens":33,"output_config":{"effort":"%s"}}`,
		mode.Gemini:          `{"generationConfig":{"maxOutputTokens":33,"thinkingConfig":{"thinkingLevel":"%s"}}}`,
	} {
		mt := &meta.Meta{Mode: m, OriginModel: "gpt-5", ActualModel: "moonshotai/" + kimi32Flash}
		for _, effort := range []string{"low", "medium", "high", "xhigh", "max", "none"} {
			req := newJSONRequest(t, "/", fmt.Sprintf(body, effort))
			got := convertAndDecodePayload(t, &Adaptor{}, mt, req)
			assert.NotContains(t, got, "thinking")
			assert.NotContains(t, got, "max_tokens")
			assert.Equal(t, float64(33), got["max_completion_tokens"])

			if effort == "none" {
				assert.NotContains(t, got, "reasoning_effort")
			} else {
				assert.Equal(t, effort, got["reasoning_effort"], m)
			}
		}
	}
}

func TestKimi32EffortNormalization(t *testing.T) {
	for _, tc := range []struct {
		mode       mode.Mode
		body, want string
	}{
		{mode.ChatCompletions, `{"model":"kimi-k3.2-flash","reasoning_effort":"minimal"}`, "low"},
		{mode.ChatCompletions, `{"reasoning_effort":"High"}`, "high"},
		{mode.ChatCompletions, `{"reasoning_effort":" medium "}`, "medium"},
		{mode.ChatCompletions, `{"reasoning_effort":"MAX"}`, "max"},
		{mode.Anthropic, `{"output_config":{"effort":"minimal"}}`, "low"},
		{mode.Anthropic, `{"thinking":{"type":"enabled","budget_tokens":1024}}`, "low"},
		{mode.Gemini, `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"MINIMAL"}}}`, "low"},
		{mode.Gemini, `{"generationConfig":{"thinkingConfig":{"thinkingBudget":512}}}`, "low"},
		{mode.Gemini, `{"generationConfig":{"thinkingConfig":{"thinkingBudget":1024}}}`, "low"},
	} {
		mt := &meta.Meta{Mode: tc.mode, ActualModel: kimi32Flash}
		got := convertAndDecodePayload(t, &Adaptor{}, mt, newJSONRequest(t, "/", tc.body))
		assert.Equal(t, tc.want, got["reasoning_effort"], tc.body)
	}
}

func TestKimi32ChatLimits(t *testing.T) {
	mt := &meta.Meta{Mode: mode.ChatCompletions, ActualModel: kimi32Flash}
	for body, want := range map[string]int{
		`{"max_tokens":1024,"max_completion_tokens":null}`: 1024,
		`{"max_tokens":null}`:                              0,
		`{"max_completion_tokens":null}`:                   0,
		`{"max_tokens":1024,"max_completion_tokens":2048}`: 2048,
	} {
		got := convertAndDecodePayload(t, &Adaptor{}, mt, newJSONRequest(t, "/", body))
		assert.NotContains(t, got, "max_tokens")

		if want == 0 {
			assert.NotContains(t, got, "max_completion_tokens", body)
		} else {
			assert.EqualValues(t, want, got["max_completion_tokens"], body)
		}
	}
}

func TestKimi32FlashDeploymentAlias(t *testing.T) {
	for m, body := range map[mode.Mode]string{
		mode.ChatCompletions: `{"n":2,"max_tokens":44,"max_completion_tokens":88,"thinking":{"type":"disabled"}}`,
		mode.Anthropic:       `{"thinking":{"type":"disabled"}}`,
		mode.Gemini:          `{"generationConfig":{"thinkingConfig":{"thinkingBudget":0}}}`,
	} {
		mt := &meta.Meta{Mode: m, ActualModel: "deployment", OriginModel: kimi32Flash}
		got := convertAndDecodePayload(t, &Adaptor{}, mt, newJSONRequest(t, "/", body))
		assert.NotContains(t, got, "thinking")
		assert.NotContains(t, got, "reasoning_effort")
		assert.NotContains(t, got, "max_tokens")
		assert.Equal(t, "deployment", got["model"])

		if m == mode.ChatCompletions {
			assert.NotContains(t, got, "n")
			assert.Equal(t, float64(88), got["max_completion_tokens"])
		}
	}
}

func TestKimi32FlashPreservesThinkingWithTools(t *testing.T) {
	const body = `{"output_config":{"effort":"max"},"messages":[
        {"role":"assistant","content":[{"type":"thinking","thinking":" plan "},
        {"type":"text","text":"answer"},{"type":"tool_use","id":"a","name":"lookup","input":{}}]},
        {"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"result"}]}]}`

	mt := &meta.Meta{Mode: mode.Anthropic, ActualModel: kimi32Flash}
	got := convertAndDecodePayload(t, &Adaptor{}, mt, newJSONRequest(t, "/", body))
	assert.Equal(t, "max", got["reasoning_effort"])
	data, err := json.Marshal(got["messages"])
	require.NoError(t, err)
	assert.JSONEq(t, `[{"role":"assistant","reasoning_content":" plan ",
            "content":[{"type":"text","text":"answer"}],
            "tool_calls":[{"type":"function","index":0,"id":"a","function":{"name":"lookup","arguments":"{}"}}]},
            {"role":"tool","tool_call_id":"a","content":"result"}]`, string(data))
}

func TestKimi32FlashImages(t *testing.T) {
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
		mode.ChatCompletions: `{"model":"kimi-k3.2-flash","messages":[{"role":"user","content":[
            {"type":"image_url","image_url":{"url":"%s/image","detail":"high"}},
            {"type":"image_url","image_url":{"url":"ms://file","detail":"low"}},
            {"type":"image_url","image_url":{"url":"data:image/png;base64,YQ=="}}]}]}`,
		mode.Anthropic: `{"messages":[{"role":"user","content":[
            {"type":"image","source":{"type":"url","url":"%s/image"}},
            {"type":"image","source":{"type":"url","url":"ms://file"}},
            {"type":"image","source":{"type":"base64","media_type":"image/png","data":"YQ=="}}]}]}`,
		mode.Gemini: `{"contents":[{"role":"user","parts":[
            {"fileData":{"mimeType":"image/png","fileUri":"%s/image"}},
            {"fileData":{"mimeType":"image/png","fileUri":"ms://file"}},
            {"inlineData":{"mimeType":"image/png","data":"YQ=="}}]}]}`,
	} {
		mt := &meta.Meta{Mode: m, ActualModel: kimi32Flash}
		payload := fmt.Sprintf(body, server.URL)
		got := convertAndDecodePayload(t, &Adaptor{}, mt, newJSONRequest(t, "/", payload))
		data, err := json.Marshal(got["messages"])
		require.NoError(t, err)
		assert.JSONEq(t, `[{"role":"user","content":[
            {"type":"image_url","image_url":{"url":"data:image/png;base64,cG5n"}},
            {"type":"image_url","image_url":{"url":"ms://file"}},
            {"type":"image_url","image_url":{"url":"data:image/png;base64,YQ=="}}]}]`, string(data), m)
		bad := newJSONRequest(t, "/", strings.Replace(payload, "/image", "/missing", 1))
		_, err = (&Adaptor{}).ConvertRequest(mt, nil, bad)
		require.ErrorContains(t, err, "404")
	}
}

func TestKimi32FlashUsesChatProtocol(t *testing.T) {
	a := &Adaptor{}
	mt := meta.NewMeta(&coremodel.Channel{
		BaseURL: baseURL, Configs: coremodel.ChannelConfigs{"chat_upstream_protocol": "responses"},
	}, mode.ChatCompletions, kimi32Flash, coremodel.ModelConfig{})
	target, err := a.GetRequestURL(mt, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, baseURL+"/chat/completions", target.URL)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = newJSONRequest(t, "/", "{}")

	const body = `{"id":"chat1","model":"kimi-k3.2-flash","choices":[{"message":{"role":"assistant","content":"ok"}}],
        "usage":{"prompt_tokens":20,"completion_tokens":3,"total_tokens":23,"prompt_tokens_details":{"cache_write_tokens":8}}}`

	res, respErr := a.DoResponse(mt, nil, ctx, &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	})
	require.Nil(t, respErr)
	assert.JSONEq(t, body, rec.Body.String())
	assert.EqualValues(t, 8, res.Usage.CacheCreationTokens)
}

func TestKimi32NamedToolChoice(t *testing.T) {
	for m, body := range map[mode.Mode]string{
		mode.ChatCompletions: `{"tools":[{"type":"function","function":{"name":"other"}},{"type":"function","function":{"name":"lookup","description":"keep"}}],
    "tool_choice":{"type":"function","function":{"name":"lookup"}}}`,
		mode.Anthropic: `{"tools":[{"name":"other"},{"name":"lookup","description":"keep"}],"tool_choice":{"type":"tool","name":"lookup"}}`,
		mode.Gemini: `{"tools":[{"functionDeclarations":[{"name":"other"},{"name":"lookup","description":"keep"}]}],
    "toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["lookup"]}}}`,
	} {
		mt := &meta.Meta{Mode: m, ActualModel: kimi32Flash}
		got := convertAndDecodePayload(t, &Adaptor{}, mt, newJSONRequest(t, "/", body))
		assert.Equal(t, "required", got["tool_choice"], m)
		tools, ok := got["tools"].([]any)
		require.True(t, ok)
		require.Len(t, tools, 1)
		tool, ok := tools[0].(map[string]any)
		require.True(t, ok)
		assert.Subset(t, tool["function"], map[string]any{"name": "lookup", "description": "keep"})

		bad := strings.Replace(
			body,
			`"name":"lookup","description"`,
			`"name":"other2","description"`,
			1,
		)
		_, err := (&Adaptor{}).ConvertRequest(mt, nil, newJSONRequest(t, "/", bad))
		require.ErrorContains(t, err, "tool_choice")
	}
}

func TestKimi32DynamicToolChoice(t *testing.T) {
	const (
		target      = `{"type":"function","function":{"name":"lookup","strict":true}}`
		other       = `{"type":"function","function":{"name":"other"}}`
		user        = `{"role":"user","content":"hello"}`
		choice      = `"tool_choice":{"type":"function","function":{"name":"lookup"}}`
		wantDynamic = `"messages":[` + user + `,{"role":"system","tools":[` + target + `]}]`
	)

	mt := &meta.Meta{Mode: mode.ChatCompletions, ActualModel: kimi32Flash}
	for _, tc := range []struct {
		name, top, dynamic, want string
	}{
		{"dynamic only", "", other + "," + target, wantDynamic},
		{"top-level target", `"tools":[` + target + `],`, other, `"tools":[` + target + `],"messages":[` + user + `]`},
		{"dynamic target", `"tools":[` + other + `],`, target, wantDynamic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{` + tc.top + choice + `,"messages":[` + user +
				`,{"role":"system","tools":[` + tc.dynamic + `]}]}`
			got := convertAndDecodePayload(t, &Adaptor{}, mt, newJSONRequest(t, "/", body))
			data, err := json.Marshal(got)
			require.NoError(t, err)
			assert.JSONEq(
				t,
				`{"model":"kimi-k3.2-flash","tool_choice":"required",`+tc.want+`}`,
				string(data),
			)
		})
	}
}

func TestKimi32CacheTTL(t *testing.T) {
	const cache = `"cache_control":{"type":"ephemeral","ttl":"1h"}`

	for _, tc := range []struct {
		mode mode.Mode
		body string
	}{
		{mode.ChatCompletions, `{"prompt_cache_options":{"mode":"implicit","ttl":"1h"}}`},
		{mode.Anthropic, `{` + cache + `}`},
		{mode.Anthropic, `{"system":[{"type":"text","text":"info",` + cache + `}]}`},
		{mode.Anthropic, `{"tools":[{"name":"lookup",` + cache + `}]}`},
		{mode.Anthropic, `{"messages":[{"role":"user","content":[{"type":"text","text":"hi",` + cache + `}]}]}`},
		{mode.Anthropic, `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"ok",` + cache + `}]}]}`},
		{mode.Anthropic, `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":[{"type":"text","text":"ok",` + cache + `}]}]}]}`},
	} {
		m, body := tc.mode, tc.body
		mt := &meta.Meta{Mode: m, ActualModel: "deployment", OriginModel: kimi32Flash}
		_, err := (&Adaptor{}).ConvertRequest(mt, nil, newJSONRequest(t, "/", body))

		var requestErr interface{ StatusCode() int }
		if !assert.ErrorAs(t, err, &requestErr, body) {
			continue
		}

		assert.Equal(t, http.StatusBadRequest, requestErr.StatusCode())
		assert.ErrorContains(t, err, "1h")

		got := convertAndDecodePayload(
			t,
			&Adaptor{},
			mt,
			newJSONRequest(t, "/", strings.Replace(body, "1h", "5m", 1)),
		)
		if m == mode.ChatCompletions {
			assert.Equal(
				t,
				map[string]any{"mode": "implicit", "ttl": "5m"},
				got["prompt_cache_options"],
			)
		}
	}
}

func TestKimi32MappingToOlderModel(t *testing.T) {
	const body = `{"reasoning_effort":"high","n":2,"max_tokens":33,
    "tools":[{"type":"function","function":{"name":"lookup"}}],
    "tool_choice":{"type":"function","function":{"name":"lookup"}}}`

	a := &Adaptor{}
	mt := meta.NewMeta(&coremodel.Channel{
		BaseURL: baseURL, Configs: coremodel.ChannelConfigs{"chat_upstream_protocol": "responses"},
	}, mode.ChatCompletions, kimi32Flash, coremodel.ModelConfig{})
	mt.ActualModel = "kimi-k3.1-pro"
	target, err := a.GetRequestURL(mt, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, baseURL+"/responses", target.URL)

	mt.ChannelConfigs = nil
	got := convertAndDecodePayload(t, a, mt, newJSONRequest(t, "/", body))
	assert.Equal(t, float64(2), got["n"])
	assert.Equal(t, float64(33), got["max_tokens"])
	assert.NotContains(t, got, "reasoning_effort")
	assert.Equal(
		t,
		map[string]any{"type": "function", "function": map[string]any{"name": "lookup"}},
		got["tool_choice"],
	)
}
