package mistral_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/labring/aiproxy/core/relay/adaptor/mistral"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/require"
)

func TestConvertRequestNormalizesChatParams(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		body      map[string]any
		want      map[string]any
		wantUnset []string
	}{
		{
			name: "renames max_completion_tokens and seed",
			body: map[string]any{
				"model":                 "mistral-large-latest",
				"messages":              []map[string]any{{"role": "user", "content": "hi"}},
				"max_completion_tokens": 256,
				"seed":                  42,
			},
			want: map[string]any{
				"max_tokens":  float64(256),
				"random_seed": float64(42),
			},
			wantUnset: []string{"max_completion_tokens", "seed"},
		},
		{
			name: "preserves existing max_tokens and random_seed",
			body: map[string]any{
				"model":                 "mistral-large-latest",
				"messages":              []map[string]any{{"role": "user", "content": "hi"}},
				"max_tokens":            128,
				"max_completion_tokens": 256,
				"random_seed":           7,
				"seed":                  42,
			},
			want: map[string]any{
				"max_tokens":  float64(128),
				"random_seed": float64(7),
			},
			wantUnset: []string{"max_completion_tokens", "seed"},
		},
		{
			name: "drops null max_completion_tokens and seed without adding target keys",
			body: map[string]any{
				"model":                 "mistral-large-latest",
				"messages":              []map[string]any{{"role": "user", "content": "hi"}},
				"max_completion_tokens": nil,
				"seed":                  nil,
			},
			wantUnset: []string{"max_completion_tokens", "max_tokens", "seed", "random_seed"},
		},
		{
			name: "leaves request unchanged when neither param is present",
			body: map[string]any{
				"model":       "mistral-large-latest",
				"messages":    []map[string]any{{"role": "user", "content": "hi"}},
				"max_tokens":  64,
				"random_seed": 9,
			},
			want: map[string]any{
				"max_tokens":  float64(64),
				"random_seed": float64(9),
			},
			wantUnset: []string{"max_completion_tokens", "seed"},
		},
	}

	a := &mistral.Adaptor{}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rawBody, err := json.Marshal(tc.body)
			require.NoError(t, err)

			req := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/chat/completions",
				bytes.NewReader(rawBody),
			)
			req.Header.Set("Content-Type", "application/json")

			m := &meta.Meta{
				Mode:        mode.ChatCompletions,
				OriginModel: "mistral-large-latest",
				ActualModel: "mistral-large-latest",
			}

			res, err := a.ConvertRequest(m, nil, req)
			require.NoError(t, err)

			outBytes, err := io.ReadAll(res.Body)
			require.NoError(t, err)

			var got map[string]any
			require.NoError(t, json.Unmarshal(outBytes, &got))

			for k, v := range tc.want {
				require.Equal(t, v, got[k], "key %s", k)
			}

			for _, k := range tc.wantUnset {
				_, exists := got[k]
				require.False(t, exists, "key %s should be unset", k)
			}
		})
	}
}

func TestConvertRequestGeminiMapsSeed(t *testing.T) {
	t.Parallel()

	body := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],` +
		`"generationConfig":{"seed":42,"maxOutputTokens":64}}`
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1beta/models/mistral-large-latest:generateContent",
		bytes.NewReader([]byte(body)),
	)
	req.Header.Set("Content-Type", "application/json")

	m := &meta.Meta{
		Mode:        mode.Gemini,
		OriginModel: "mistral-large-latest",
		ActualModel: "mistral-large-latest",
	}

	res, err := (&mistral.Adaptor{}).ConvertRequest(m, nil, req)
	require.NoError(t, err)

	outBytes, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, json.Unmarshal(outBytes, &got))

	require.Equal(t, float64(42), got["random_seed"])
	require.NotContains(t, got, "seed")
	require.Equal(t, float64(64), got["max_tokens"])
	require.Equal(t, strconv.Itoa(len(outBytes)), res.Header.Get("Content-Length"))
}
