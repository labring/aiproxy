//nolint:testpackage
package xai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
)

func convertPayload(t *testing.T, m *meta.Meta, path, body string) map[string]any {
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

	result, err := (&Adaptor{}).ConvertRequest(m, nil, req)
	if err != nil {
		t.Fatalf("ConvertRequest failed: %v", err)
	}

	data, err := io.ReadAll(result.Body)
	if err != nil {
		t.Fatalf("failed to read body: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("failed to decode body: %v", err)
	}

	return payload
}

func TestConvertRequestRemovesUnsupportedParamsForReasoningModels(t *testing.T) {
	tests := []struct {
		name  string
		mode  mode.Mode
		path  string
		model string
		body  string
	}{
		{
			name:  "chat grok-4",
			mode:  mode.ChatCompletions,
			path:  "/v1/chat/completions",
			model: "grok-4",
			body: `{"model":"grok-4","messages":[{"role":"user","content":"hi"}],
				"stop":["END"],"presence_penalty":0.5,"frequency_penalty":0.5}`,
		},
		{
			name:  "chat grok-3-mini",
			mode:  mode.ChatCompletions,
			path:  "/v1/chat/completions",
			model: "grok-3-mini",
			body: `{"model":"grok-3-mini","messages":[{"role":"user","content":"hi"}],
				"stop":"END","presence_penalty":0.5,"frequency_penalty":0.5}`,
		},
		{
			name:  "anthropic grok-4-fast-reasoning",
			mode:  mode.Anthropic,
			path:  "/v1/messages",
			model: "grok-4-fast-reasoning",
			body: `{"model":"grok-4-fast-reasoning","max_tokens":16,
				"messages":[{"role":"user","content":"hi"}],"stop_sequences":["END"]}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &meta.Meta{Mode: tt.mode, OriginModel: tt.model, ActualModel: tt.model}
			payload := convertPayload(t, m, tt.path, tt.body)

			for _, key := range []string{"stop", "presence_penalty", "frequency_penalty"} {
				if _, ok := payload[key]; ok {
					t.Fatalf("expected %s to be removed, got %v", key, payload[key])
				}
			}
		})
	}
}

func TestConvertRequestKeepsParamsForNonReasoningModels(t *testing.T) {
	for _, model := range []string{"grok-3", "grok-4-fast-non-reasoning"} {
		t.Run(model, func(t *testing.T) {
			m := &meta.Meta{Mode: mode.ChatCompletions, OriginModel: model, ActualModel: model}
			payload := convertPayload(t, m, "/v1/chat/completions", `{"model":"`+model+`",
				"messages":[{"role":"user","content":"hi"}],
				"stop":["END"],"presence_penalty":0.5,"frequency_penalty":0.5}`)

			for _, key := range []string{"stop", "presence_penalty", "frequency_penalty"} {
				if _, ok := payload[key]; !ok {
					t.Fatalf("expected %s to be kept", key)
				}
			}
		})
	}
}

func TestConvertRequestKeepsReasoningEffortNormalization(t *testing.T) {
	m := &meta.Meta{
		Mode:        mode.ChatCompletions,
		OriginModel: "grok-3-mini",
		ActualModel: "grok-3-mini",
	}
	payload := convertPayload(t, m, "/v1/chat/completions", `{"model":"grok-3-mini",
		"messages":[{"role":"user","content":"hi"}],"reasoning_effort":"med","stop":["END"]}`)

	if got := payload["reasoning_effort"]; got != "medium" {
		t.Fatalf("expected reasoning_effort to be normalized to medium, got %v", got)
	}

	if _, ok := payload["stop"]; ok {
		t.Fatalf("expected stop to be removed, got %v", payload["stop"])
	}
}
