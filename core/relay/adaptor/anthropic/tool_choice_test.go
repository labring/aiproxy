package anthropic_test

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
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
