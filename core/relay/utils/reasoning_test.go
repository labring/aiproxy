package utils_test

import (
	"testing"

	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeFamilyVersionAndCapabilities(t *testing.T) {
	for _, tt := range []struct {
		model, family                  string
		major, minor                   int
		adaptive, adaptiveOnly, forced bool
		maxTokens                      int
	}{
		{"claude-opus-5-6", "opus", 5, 6, true, true, false, 64000},
		{"claude-sonnet-5-6", "sonnet", 5, 6, true, true, false, 64000},
		{"global.anthropic.claude-opus-5-6", "opus", 5, 6, true, true, false, 64000},
		{"us.anthropic.claude-sonnet-5-6-v1:0", "sonnet", 5, 6, true, true, false, 64000},
		{"claude-5-6-opus", "opus", 5, 6, true, true, false, 64000},
		{"CLAUDE-SONNET-5-6@20261201", "sonnet", 5, 6, true, true, false, 64000},
		{"claude-opus-5-5", "opus", 5, 5, true, true, true, 4096},
		{"claude-sonnet-5-5", "sonnet", 5, 5, true, false, true, 4096},
		{"claude-opus-4-7", "opus", 4, 7, true, true, true, 32768},
		{"claude-opus-4-6", "opus", 4, 6, true, false, true, 32768},
		{"claude-sonnet-4-6", "sonnet", 4, 6, true, false, true, 64000},
		{"claude-opus-4-5-20251101", "opus", 4, 5, false, false, true, 64000},
		{"claude-opus-4-1-20250805", "opus", 4, 1, false, false, true, 204800},
		{"claude-opus-4-20250514", "opus", 4, 0, false, false, true, 32768},
		{"claude-sonnet-4-20250514", "sonnet", 4, 0, false, false, true, 64000},
		{"eu.anthropic.claude-opus-4-20250514-v1:0", "opus", 4, 0, false, false, true, 32768},
		{"anthropic.claude-3-7-sonnet-20250219-v1:0", "sonnet", 3, 7, false, false, true, 131072},
		{"claude-3-5-sonnet@20240620", "sonnet", 3, 5, false, false, true, 4096},
		{"claude-3-haiku@20240307", "haiku", 3, 0, false, false, true, 4096},
		{"claude-mythos-preview", "", 0, 0, true, false, true, 4096},
		{"claude-fable-5-2", "", 0, 0, true, false, true, 4096},
		{"deepseek-v4-flash", "", 0, 0, false, false, true, 4096},
	} {
		t.Run(tt.model, func(t *testing.T) {
			family, major, minor, ok := utils.ParseClaudeFamilyVersion(tt.model)
			require.Equal(t, tt.family != "", ok)
			assert.Equal(t, tt.family, family)
			assert.Equal(t, tt.major, major)
			assert.Equal(t, tt.minor, minor)

			caps := utils.ClaudeCapabilitiesFor(tt.model)
			assert.Equal(t, tt.adaptive, utils.ClaudeUsesAdaptiveThinking(tt.model))
			assert.Equal(t, tt.adaptiveOnly, caps.AdaptiveOnly)
			assert.Equal(t, tt.forced, caps.SupportsForcedToolChoice)
			assert.Equal(t, tt.maxTokens, caps.DefaultMaxTokens)
		})
	}
}

func TestClaude46XHighEffort(t *testing.T) {
	for _, model := range []string{"claude-opus-4-6", "claude-sonnet-4-6"} {
		t.Run(model, func(t *testing.T) {
			req := relaymodel.ClaudeRequest{MaxTokens: 1000}
			utils.ApplyReasoningToClaudeRequest(
				model,
				&req.MaxTokens,
				&req.Thinking,
				&req.OutputConfig,
				relaymodel.NormalizedReasoning{
					Specified: true,
					Effort:    relaymodel.ReasoningEffortXHigh,
				},
			)
			require.NotNil(t, req.Thinking)
			assert.Equal(t, relaymodel.ClaudeThinkingTypeAdaptive, req.Thinking.Type)
			require.NotNil(t, req.OutputConfig)
			require.NotNil(t, req.OutputConfig.Effort)
			assert.Equal(t, "max", *req.OutputConfig.Effort)
			assert.Equal(t, 1000, req.MaxTokens)
		})
	}
}
