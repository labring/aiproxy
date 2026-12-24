package anthropic_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIConvertRequest_ToolChoiceString(t *testing.T) {
	for choice, want := range map[string]string{
		"auto":     "auto",
		"none":     "none",
		"required": "any",
		"any":      "any",
	} {
		t.Run(choice, func(t *testing.T) {
			body := `{"model":"claude-sonnet-4-20250514","messages":[{"role":"user","content":"hi"}],` +
				`"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],` +
				`"tool_choice":"` + choice + `"}`
			req, err := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"http://localhost/v1/chat/completions",
				bytes.NewBufferString(body),
			)
			require.NoError(t, err)

			claudeReq, err := anthropic.OpenAIConvertRequest(&meta.Meta{
				ActualModel: "claude-sonnet-4-20250514",
				OriginModel: "claude-sonnet-4-20250514",
				Mode:        mode.ChatCompletions,
			}, req)
			require.NoError(t, err)

			data, err := sonic.Marshal(claudeReq.ToolChoice)
			require.NoError(t, err)
			assert.JSONEq(t, `{"type":"`+want+`"}`, string(data))
		})
	}
}

func TestConvertGeminiRequestToStruct_ToolChoiceNone(t *testing.T) {
	body := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],` +
		`"tools":[{"functionDeclarations":[{"name":"f","parameters":{"type":"object"}}]}],` +
		`"toolConfig":{"functionCallingConfig":{"mode":"NONE"}}}`
	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1beta/models/claude-sonnet-4-20250514:generateContent",
		bytes.NewBufferString(body),
	)
	require.NoError(t, err)

	claudeReq, err := anthropic.ConvertGeminiRequestToStruct(&meta.Meta{
		ActualModel: "claude-sonnet-4-20250514",
		OriginModel: "claude-sonnet-4-20250514",
		Mode:        mode.Gemini,
	}, req)
	require.NoError(t, err)

	data, err := sonic.Marshal(claudeReq.ToolChoice)
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"none"}`, string(data))
}

func TestOpenAIConvertRequest_ParallelToolCalls(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "false with default tool_choice",
			body: `{"model":"claude-sonnet-4-20250514","messages":[{"role":"user","content":"hi"}],` +
				`"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],` +
				`"parallel_tool_calls":false}`,
			want: `{"type":"auto","disable_parallel_tool_use":true}`,
		},
		{
			name: "false with required tool_choice",
			body: `{"model":"claude-sonnet-4-20250514","messages":[{"role":"user","content":"hi"}],` +
				`"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],` +
				`"tool_choice":"required","parallel_tool_calls":false}`,
			want: `{"type":"any","disable_parallel_tool_use":true}`,
		},
		{
			name: "false with named function tool_choice",
			body: `{"model":"claude-sonnet-4-20250514","messages":[{"role":"user","content":"hi"}],` +
				`"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],` +
				`"tool_choice":{"type":"function","function":{"name":"f"}},"parallel_tool_calls":false}`,
			want: `{"type":"tool","name":"f","disable_parallel_tool_use":true}`,
		},
		{
			name: "false with none tool_choice omits disable_parallel_tool_use",
			body: `{"model":"claude-sonnet-4-20250514","messages":[{"role":"user","content":"hi"}],` +
				`"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],` +
				`"tool_choice":"none","parallel_tool_calls":false}`,
			want: `{"type":"none"}`,
		},
		{
			name: "true omits disable_parallel_tool_use",
			body: `{"model":"claude-sonnet-4-20250514","messages":[{"role":"user","content":"hi"}],` +
				`"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],` +
				`"tool_choice":"auto","parallel_tool_calls":true}`,
			want: `{"type":"auto"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"http://localhost/v1/chat/completions",
				bytes.NewBufferString(tt.body),
			)
			require.NoError(t, err)

			claudeReq, err := anthropic.OpenAIConvertRequest(&meta.Meta{
				ActualModel: "claude-sonnet-4-20250514",
				OriginModel: "claude-sonnet-4-20250514",
				Mode:        mode.ChatCompletions,
			}, req)
			require.NoError(t, err)

			data, err := sonic.Marshal(claudeReq.ToolChoice)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(data))
		})
	}
}

func TestOpenAIConvertRequest_ThinkingWithToolChoiceAndSampling(t *testing.T) {
	tests := []struct {
		name             string
		model            string
		body             string
		wantThinkingType string
		wantTempNil      bool
		wantTopK         int
		wantTopPNil      bool
		wantMaxTokens    int
	}{
		{
			name:  "max_tokens not raised when manual thinking is omitted",
			model: "claude-sonnet-4-5",
			body: `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hi"}],` +
				`"max_tokens":300,"reasoning_effort":"medium","temperature":0.5,` +
				`"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],` +
				`"tool_choice":"required"}`,
			wantTopPNil:   true,
			wantMaxTokens: 300,
		},
		{
			name:  "manual thinking omitted when tool_choice is required",
			model: "claude-sonnet-4-5",
			body: `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hi"}],` +
				`"reasoning_effort":"medium","temperature":0.5,` +
				`"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],` +
				`"tool_choice":"required"}`,
			wantThinkingType: "",
			wantTempNil:      false,
			wantTopK:         0,
			wantTopPNil:      true,
		},
		{
			name:  "manual thinking omitted when tool_choice forces named tool",
			model: "claude-sonnet-4-5",
			body: `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hi"}],` +
				`"reasoning_effort":"medium","temperature":0.5,` +
				`"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],` +
				`"tool_choice":{"type":"function","function":{"name":"f"}}}`,
			wantThinkingType: "",
			wantTempNil:      false,
			wantTopK:         0,
			wantTopPNil:      true,
		},
		{
			name:  "adaptive thinking preserved when tool_choice is required",
			model: "claude-opus-4-6",
			body: `{"model":"claude-opus-4-6","messages":[{"role":"user","content":"hi"}],` +
				`"reasoning_effort":"medium",` +
				`"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],` +
				`"tool_choice":"required"}`,
			wantThinkingType: relaymodel.ClaudeThinkingTypeAdaptive,
			wantTempNil:      true,
			wantTopK:         0,
			wantTopPNil:      true,
		},
		{
			name:  "manual thinking kept with auto tool_choice and clears top_k and low top_p",
			model: "claude-sonnet-4-5",
			body: `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hi"}],` +
				`"reasoning_effort":"medium","temperature":0.7,"top_k":40,"top_p":0.8,` +
				`"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],` +
				`"tool_choice":"auto"}`,
			wantThinkingType: relaymodel.ClaudeThinkingTypeEnabled,
			wantTempNil:      true,
			wantTopK:         0,
			wantTopPNil:      true,
		},
		{
			name:  "manual thinking preserves top_p >= 0.95",
			model: "claude-sonnet-4-5",
			body: `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hi"}],` +
				`"reasoning_effort":"medium","top_p":0.95,"top_k":40}`,
			wantThinkingType: relaymodel.ClaudeThinkingTypeEnabled,
			wantTempNil:      true,
			wantTopK:         0,
			wantTopPNil:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"http://localhost/v1/chat/completions",
				bytes.NewBufferString(tt.body),
			)
			require.NoError(t, err)

			claudeReq, err := anthropic.OpenAIConvertRequest(&meta.Meta{
				ActualModel: tt.model,
				OriginModel: tt.model,
				Mode:        mode.ChatCompletions,
			}, req)
			require.NoError(t, err)

			if tt.wantMaxTokens != 0 {
				assert.Equal(t, tt.wantMaxTokens, claudeReq.MaxTokens)
			}

			if tt.wantThinkingType == "" {
				assert.Nil(t, claudeReq.Thinking)
			} else {
				require.NotNil(t, claudeReq.Thinking)
				assert.Equal(t, tt.wantThinkingType, claudeReq.Thinking.Type)
			}

			if tt.wantTempNil {
				assert.Nil(t, claudeReq.Temperature)
			} else {
				assert.NotNil(t, claudeReq.Temperature)
			}

			assert.Equal(t, tt.wantTopK, claudeReq.TopK)

			if tt.wantTopPNil {
				assert.Nil(t, claudeReq.TopP)
			} else {
				assert.NotNil(t, claudeReq.TopP)
			}
		})
	}
}

func TestGeminiConvertRequest_ThinkingWithToolChoiceAndSampling(t *testing.T) {
	const tools = `"tools":[{"functionDeclarations":[{"name":"f","parameters":{"type":"object"}}]}],`

	convert := func(t *testing.T, functionMode, sampling string) *relaymodel.ClaudeRequest {
		t.Helper()

		body := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],` + tools +
			`"toolConfig":{"functionCallingConfig":{"mode":"` + functionMode + `"}},` +
			`"generationConfig":{` + sampling +
			`,"maxOutputTokens":300,"thinkingConfig":{"thinkingBudget":2048}}}`

		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1beta/models/claude-sonnet-4-5:generateContent",
			bytes.NewBufferString(body),
		)
		require.NoError(t, err)

		claudeReq, err := anthropic.ConvertGeminiRequestToStruct(&meta.Meta{
			ActualModel: "claude-sonnet-4-5",
			OriginModel: "claude-sonnet-4-5",
		}, req)
		require.NoError(t, err)

		return claudeReq
	}

	t.Run("manual thinking omitted when mode is ANY", func(t *testing.T) {
		claudeReq := convert(t, "ANY", `"topP":0.8`)

		assert.Nil(t, claudeReq.Thinking)
		assert.Equal(t, 300, claudeReq.MaxTokens)
		require.NotNil(t, claudeReq.TopP)
		assert.InDelta(t, 0.8, *claudeReq.TopP, 1e-9)
	})

	t.Run("low top_p cleared when manual thinking is kept", func(t *testing.T) {
		claudeReq := convert(t, "AUTO", `"topP":0.8`)

		require.NotNil(t, claudeReq.Thinking)
		assert.Equal(t, relaymodel.ClaudeThinkingTypeEnabled, claudeReq.Thinking.Type)
		assert.Nil(t, claudeReq.TopP)
	})

	t.Run("temperature cleared when manual thinking is kept", func(t *testing.T) {
		claudeReq := convert(t, "AUTO", `"temperature":0.5`)

		require.NotNil(t, claudeReq.Thinking)
		assert.Nil(t, claudeReq.Temperature)
	})
}

func TestClaudeForcedToolChoice(t *testing.T) {
	const (
		openAI = `{"messages":[{"role":"user","content":"hi"}],` +
			`"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],`
		gemini = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],` +
			`"tools":[{"functionDeclarations":[{"name":"f","parameters":{"type":"object"}}]}],`
	)

	for _, tt := range []struct {
		name, model, body, want string
	}{
		{"required", "claude-opus-5-6", openAI + `"tool_choice":"required"}`, ""},
		{"named", "claude-sonnet-5-6", openAI + `"reasoning_effort":"high",` +
			`"tool_choice":{"type":"function","function":{"name":"f"}}}`, ""},
		{"bedrock", "global.anthropic.claude-opus-5-6", openAI + `"tool_choice":"any"}`, ""},
		{"missing tools", "claude-opus-5-6", `{"tool_choice":"required"}`, ""},
		{"auto", "claude-opus-5-6", openAI + `"tool_choice":"auto"}`, `{"type":"auto"}`},
		{"none", "claude-sonnet-5-6", openAI + `"tool_choice":"none"}`, `{"type":"none"}`},
		{"4.6 named", "claude-opus-4-6", openAI +
			`"tool_choice":{"type":"function","function":{"name":"f"}}}`, `{"type":"tool","name":"f"}`},
	} {
		t.Run("OpenAI/"+tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
				"/v1/chat/completions", bytes.NewBufferString(tt.body))
			got, err := anthropic.OpenAIConvertRequest(&meta.Meta{
				ActualModel: tt.model, Mode: mode.ChatCompletions,
			}, req)
			checkToolChoice(t, got, err, tt.want, tt.model)
		})
	}

	for _, tt := range []struct {
		name, model, config, want string
	}{
		{"any", "claude-sonnet-5-6", `"mode":"ANY"`, ""},
		{"named", "global.anthropic.claude-opus-5-6", `"mode":"ANY","allowedFunctionNames":["f"]`, ""},
		{"auto", "claude-sonnet-5-6", `"mode":"AUTO"`, `{"type":"auto"}`},
		{"none", "claude-opus-5-6", `"mode":"NONE"`, `{"type":"none"}`},
		{"4.6 any", "claude-sonnet-4-6", `"mode":"ANY"`, `{"type":"any"}`},
		{
			"4.6 named", "claude-opus-4-6", `"mode":"ANY","allowedFunctionNames":["f"]`,
			`{"type":"tool","name":"f"}`,
		},
	} {
		t.Run("Gemini/"+tt.name, func(t *testing.T) {
			body := gemini + `"toolConfig":{"functionCallingConfig":{` + tt.config + `}}}`
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
				"/v1beta/models/"+tt.model+":generateContent", bytes.NewBufferString(body))
			got, err := anthropic.ConvertGeminiRequestToStruct(&meta.Meta{
				ActualModel: tt.model, Mode: mode.Gemini,
			}, req)
			checkToolChoice(t, got, err, tt.want, tt.model)
		})
	}
}

func checkToolChoice(t *testing.T, got *relaymodel.ClaudeRequest, err error, want, model string) {
	t.Helper()

	if want == "" {
		require.ErrorContains(t, err, "forced tool choice")
		assert.ErrorContains(t, err, model)
		assert.Nil(t, got)

		return
	}

	require.NoError(t, err)

	data, err := sonic.Marshal(got.ToolChoice)
	require.NoError(t, err)
	assert.JSONEq(t, want, string(data))
}
