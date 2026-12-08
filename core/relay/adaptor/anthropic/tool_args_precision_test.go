package anthropic_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIConvertRequestKeepsLargeIntegersInToolArguments(t *testing.T) {
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{"model":"claude-sonnet-4-20250514","messages":[`+
			`{"role":"user","content":"hi"},{"role":"assistant","tool_calls":[{"id":"call_1",`+
			`"type":"function","function":{"name":"get","arguments":"{\"id\":1234567890123456789}"}}]},`+
			`{"role":"tool","tool_call_id":"call_1","content":"ok"}]}`),
	)

	claudeReq, err := anthropic.OpenAIConvertRequest(&meta.Meta{
		ActualModel: "claude-sonnet-4-20250514",
		OriginModel: "claude-sonnet-4-20250514",
		Mode:        mode.ChatCompletions,
	}, req)
	require.NoError(t, err)

	data, err := sonic.Marshal(claudeReq)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"input":{"id":1234567890123456789}`)
}
