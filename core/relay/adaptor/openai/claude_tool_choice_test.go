package openai_test

import (
	"bytes"
	"io"
	"net/http"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertClaudeRequestModel_DisableParallelToolUse(t *testing.T) {
	tests := []struct {
		name string
		body string
		want *bool
	}{
		{
			name: "disable_parallel_tool_use true sets parallel_tool_calls false",
			body: `{"model":"gpt-4o","max_tokens":100,"messages":[{"role":"user","content":"hi"}],` +
				`"tools":[{"name":"f","input_schema":{"type":"object"}}],` +
				`"tool_choice":{"type":"auto","disable_parallel_tool_use":true}}`,
			want: new(false),
		},
		{
			name: "disable_parallel_tool_use false sets parallel_tool_calls true",
			body: `{"model":"gpt-4o","max_tokens":100,"messages":[{"role":"user","content":"hi"}],` +
				`"tools":[{"name":"f","input_schema":{"type":"object"}}],` +
				`"tool_choice":{"type":"any","disable_parallel_tool_use":false}}`,
			want: new(true),
		},
		{
			name: "omitted disable_parallel_tool_use leaves parallel_tool_calls nil",
			body: `{"model":"gpt-4o","max_tokens":100,"messages":[{"role":"user","content":"hi"}],` +
				`"tools":[{"name":"f","input_schema":{"type":"object"}}],` +
				`"tool_choice":{"type":"auto"}}`,
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"http://localhost/v1/messages",
				bytes.NewBufferString(tt.body),
			)
			require.NoError(t, err)

			openAIReq, err := openai.ConvertClaudeRequestModel(&meta.Meta{
				ActualModel: "gpt-4o",
				OriginModel: "gpt-4o",
				Mode:        mode.Anthropic,
			}, req)
			require.NoError(t, err)

			if tt.want == nil {
				assert.Nil(t, openAIReq.ParallelToolCalls)
			} else {
				require.NotNil(t, openAIReq.ParallelToolCalls)
				assert.Equal(t, *tt.want, *openAIReq.ParallelToolCalls)
			}
		})
	}
}

func TestConvertClaudeToResponsesRequest_DisableParallelToolUse(t *testing.T) {
	body := `{"model":"gpt-4o","max_tokens":100,"messages":[{"role":"user","content":"hi"}],` +
		`"tools":[{"name":"f","input_schema":{"type":"object"}}],` +
		`"tool_choice":{"type":"auto","disable_parallel_tool_use":true}}`
	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/messages",
		bytes.NewBufferString(body),
	)
	require.NoError(t, err)

	res, err := openai.ConvertClaudeToResponsesRequest(&meta.Meta{
		ActualModel: "gpt-4o",
		OriginModel: "gpt-4o",
		Mode:        mode.Anthropic,
	}, req)
	require.NoError(t, err)

	raw, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	var responsesReq relaymodel.CreateResponseRequest
	require.NoError(t, sonic.Unmarshal(raw, &responsesReq))
	require.NotNil(t, responsesReq.ParallelToolCalls)
	assert.False(t, *responsesReq.ParallelToolCalls)
}
