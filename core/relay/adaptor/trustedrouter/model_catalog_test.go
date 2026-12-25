package trustedrouter_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/trustedrouter"
	"github.com/stretchr/testify/require"
)

// Two entries trimmed from GET https://api.trustedrouter.com/v1/models.
const modelsResponse = `{"object":"list","data":[
	{
		"id": "deepseek/deepseek-v4-flash",
		"name": "DeepSeek: DeepSeek V4 Flash 0423",
		"created": 0,
		"context_length": 1048576,
		"architecture": {
			"modality": "text->text",
			"input_modalities": ["text"],
			"output_modalities": ["text"],
			"tokenizer": "unknown",
			"instruct_type": null
		},
		"pricing": {
			"prompt": "0.00000009495",
			"completion": "0.0000001899",
			"input_cache_read": "0.00000001899"
		},
		"top_provider": {
			"context_length": 1048576,
			"max_completion_tokens": 393216,
			"is_moderated": false
		},
		"per_request_limits": null,
		"supported_parameters": ["tools", "tool_choice", "max_tokens"],
		"trustedrouter": {"provider": "deepseek", "supports_chat": true}
	},
	{
		"id": "openai/gpt-image-2.6-flare",
		"name": "GPT Image 2.6 Flare",
		"created": 0,
		"context_length": null,
		"architecture": {
			"modality": "text->image",
			"input_modalities": ["text"],
			"output_modalities": ["image"]
		},
		"trustedrouter": {"provider": "openai", "supports_chat": false}
	}
]}`

func TestListModelsKeepsCatalogMetadata(t *testing.T) {
	const apiKey = "trustedrouter-test-key"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" || r.URL.RawQuery != "" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}

		if r.Header.Get("Authorization") != "Bearer "+apiKey {
			t.Errorf("unexpected authorization header")
		}

		w.Header().Set("Content-Type", "application/json")

		if _, err := w.Write([]byte(modelsResponse)); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	defer server.Close()

	channel := &model.Channel{Key: apiKey, BaseURL: server.URL + "/v1"}
	models, err := (&trustedrouter.Adaptor{}).ListModels(context.Background(), channel, "")
	require.NoError(t, err)
	require.Len(t, models, 2)

	require.Equal(t, "deepseek/deepseek-v4-flash", models[0]["id"])
	require.Equal(t, "DeepSeek: DeepSeek V4 Flash 0423", models[0]["name"])
	require.Equal(t, int64(1048576), models[0]["context_length"])
	require.Equal(t, map[string]any{
		"prompt":           "0.00000009495",
		"completion":       "0.0000001899",
		"input_cache_read": "0.00000001899",
	}, models[0]["pricing"])
	require.NotContains(t, models[0], "trustedrouter")

	require.Equal(t, "openai/gpt-image-2.6-flare", models[1]["id"])
	require.NotContains(t, models[1], "context_length")
}
