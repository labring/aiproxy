package gemini_test

import (
	"io"
	"testing"

	"github.com/labring/aiproxy/core/internal/testutil"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/require"
)

func TestConvertOpenAIRequestJSONStability(t *testing.T) {
	first := testutil.RequireStableRequestJSON(t, func() ([]byte, error) {
		result, err := gemini.ConvertRequest(
			&meta.Meta{ActualModel: "example"},
			testutil.NewJSONRequest(t, "/v1/chat/completions", testutil.OpenAIToolRequestJSON),
		)
		if err != nil {
			return nil, err
		}

		return io.ReadAll(result.Body)
	})

	require.Contains(t, first, `"args":{"area":{"east":1,"west":2},"zone":"north"}`)
	require.Contains(
		t,
		first,
		`"parameters":{`+testutil.StableToolSchema+`,"required":["zone"],"type":"object"}`,
	)
}
