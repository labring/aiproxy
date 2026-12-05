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

func TestConvertRequestChatCompletionsUnsupportedParams(t *testing.T) {
	tests := []struct {
		name     string
		model    string
		effort   string
		keepStop bool
	}{
		{name: "grok-4.7 cannot turn reasoning off", model: "grok-4.7"},
		{name: "grok-4.3 defaults to reasoning on", model: "grok-4.3"},
		{name: "grok-4.3 with effort none", model: "grok-4.3", effort: `"none"`, keepStop: true},
		{name: "grok-4.3 with effort low", model: "grok-4.3", effort: `"low"`},
		{name: "non-reasoning variant", model: "grok-4.20-0309-non-reasoning", keepStop: true},
		{name: "retired grok-3 redirects to grok-4.3 with reasoning", model: "grok-3"},
		{
			name:     "retired non-reasoning slug redirects to grok-4.3 without reasoning",
			model:    "grok-4-fast-non-reasoning",
			keepStop: true,
		},
		{name: "unknown model keeps stop", model: "some-model", keepStop: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &meta.Meta{
				Mode:        mode.ChatCompletions,
				OriginModel: tt.model,
				ActualModel: tt.model,
			}

			body := `{"model":"` + tt.model + `","messages":[{"role":"user","content":"hi"}],` +
				`"stop":["END"],"presence_penalty":0.5,"frequency_penalty":0.5`
			if tt.effort != "" {
				body += `,"reasoning_effort":` + tt.effort
			}

			payload := convertPayload(t, m, "/v1/chat/completions", body+"}")

			// Current Grok models reject both penalties on the Chat Completions API.
			for _, key := range []string{"presence_penalty", "frequency_penalty"} {
				if _, ok := payload[key]; ok {
					t.Fatalf("expected %s to be removed, got %v", key, payload[key])
				}
			}

			_, hasStop := payload["stop"]
			if hasStop != tt.keepStop {
				t.Fatalf("expected stop kept=%v, got %v", tt.keepStop, payload["stop"])
			}
		})
	}
}

func TestConvertRequestOtherProtocolsUnsupportedParams(t *testing.T) {
	tests := []struct {
		name     string
		mode     mode.Mode
		path     string
		model    string
		body     string
		effort   string
		keepStop bool
	}{
		{
			name:  "anthropic grok-4.7",
			mode:  mode.Anthropic,
			path:  "/v1/messages",
			model: "grok-4.7",
			body: `{"model":"grok-4.7","max_tokens":16,"messages":[{"role":"user","content":"hi"}],` +
				`"stop_sequences":["END"]}`,
		},
		{
			// grok-4.3 reasons by default, so stop is rejected unless the client turns it off.
			name:  "anthropic grok-4.3 with thinking off",
			mode:  mode.Anthropic,
			path:  "/v1/messages",
			model: "grok-4.3",
			body: `{"model":"grok-4.3","max_tokens":16,"messages":[{"role":"user","content":"hi"}],` +
				`"stop_sequences":["END"],"thinking":{"type":"disabled"}}`,
			effort:   "none",
			keepStop: true,
		},
		{
			name:  "gemini grok-4.7",
			mode:  mode.Gemini,
			path:  "/v1beta/models/grok-4.7:generateContent",
			model: "grok-4.7",
			body: `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],` +
				`"generationConfig":{"stopSequences":["END"],"presencePenalty":0.5,"frequencyPenalty":0.5}}`,
		},
		{
			name:  "gemini grok-4.3 with thinking off",
			mode:  mode.Gemini,
			path:  "/v1beta/models/grok-4.3:generateContent",
			model: "grok-4.3",
			body: `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],` +
				`"generationConfig":{"stopSequences":["END"],"thinkingConfig":{"thinkingBudget":0}}}`,
			effort:   "none",
			keepStop: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &meta.Meta{Mode: tt.mode, OriginModel: tt.model, ActualModel: tt.model}
			payload := convertPayload(t, m, tt.path, tt.body)

			for _, key := range []string{"presence_penalty", "frequency_penalty"} {
				if _, ok := payload[key]; ok {
					t.Fatalf("expected %s to be removed, got %v", key, payload[key])
				}
			}

			if tt.effort != "" {
				if got := payload["reasoning_effort"]; got != tt.effort {
					t.Fatalf("expected reasoning_effort %q, got %v", tt.effort, got)
				}
			}

			if _, hasStop := payload["stop"]; hasStop != tt.keepStop {
				t.Fatalf("expected stop kept=%v, got %v", tt.keepStop, payload["stop"])
			}
		})
	}
}

func TestConvertRequestCompletionsKeepsParams(t *testing.T) {
	m := &meta.Meta{
		Mode:        mode.Completions,
		OriginModel: "grok-4.7",
		ActualModel: "grok-4.7",
	}
	payload := convertPayload(t, m, "/v1/completions",
		`{"model":"grok-4.7","prompt":"hi","stop":["END"],"frequency_penalty":0.5}`)

	for _, key := range []string{"stop", "frequency_penalty"} {
		if _, ok := payload[key]; !ok {
			t.Fatalf("expected %s to be kept", key)
		}
	}
}

func TestConvertRequestKeepsReasoningEffortNormalization(t *testing.T) {
	m := &meta.Meta{
		Mode:        mode.ChatCompletions,
		OriginModel: "grok-4.3",
		ActualModel: "grok-4.3",
	}
	payload := convertPayload(t, m, "/v1/chat/completions", `{"model":"grok-4.3",
		"messages":[{"role":"user","content":"hi"}],"reasoning_effort":"med","stop":["END"]}`)

	if got := payload["reasoning_effort"]; got != "medium" {
		t.Fatalf("expected reasoning_effort to be normalized to medium, got %v", got)
	}

	if _, ok := payload["stop"]; ok {
		t.Fatalf("expected stop to be removed, got %v", payload["stop"])
	}
}
