//nolint:testpackage
package openai

import (
	"testing"

	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
)

// The request estimates 7 prompt tokens and the response counts 5 completion
// tokens, so a number filled in by the handler can be told apart from one the
// upstream reported.
func TestCompleteUsage(t *testing.T) {
	t.Parallel()

	details := &relaymodel.PromptTokensDetails{CachedTokens: 4}

	for name, tt := range map[string]struct {
		usage *relaymodel.ChatUsage
		want  relaymodel.ChatUsage
	}{
		"nothing reported": {
			want: relaymodel.ChatUsage{PromptTokens: 7, CompletionTokens: 5, TotalTokens: 12},
		},
		"zeros reported": {
			usage: &relaymodel.ChatUsage{},
			want:  relaymodel.ChatUsage{PromptTokens: 7, CompletionTokens: 5, TotalTokens: 12},
		},
		"total missing": {
			usage: &relaymodel.ChatUsage{PromptTokens: 10, CompletionTokens: 5},
			want:  relaymodel.ChatUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
		},
		"completion missing": {
			usage: &relaymodel.ChatUsage{PromptTokens: 10, TotalTokens: 15},
			want:  relaymodel.ChatUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
		},
		"prompt missing": {
			usage: &relaymodel.ChatUsage{CompletionTokens: 5, TotalTokens: 15},
			want:  relaymodel.ChatUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
		},
		"only total reported": {
			usage: &relaymodel.ChatUsage{TotalTokens: 15},
			want:  relaymodel.ChatUsage{PromptTokens: 7, CompletionTokens: 8, TotalTokens: 15},
		},
		"only prompt reported": {
			usage: &relaymodel.ChatUsage{PromptTokens: 10},
			want:  relaymodel.ChatUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
		},
		"only completion reported": {
			usage: &relaymodel.ChatUsage{CompletionTokens: 5},
			want:  relaymodel.ChatUsage{PromptTokens: 7, CompletionTokens: 5, TotalTokens: 12},
		},
		"complete": {
			usage: &relaymodel.ChatUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 16},
			want:  relaymodel.ChatUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 16},
		},
		"reported details are kept": {
			usage: &relaymodel.ChatUsage{
				PromptTokens:        10,
				CompletionTokens:    5,
				PromptTokensDetails: details,
			},
			want: relaymodel.ChatUsage{
				PromptTokens:        10,
				CompletionTokens:    5,
				TotalTokens:         15,
				PromptTokensDetails: details,
			},
		},
		"completion above total": {
			usage: &relaymodel.ChatUsage{CompletionTokens: 20, TotalTokens: 15},
			want:  relaymodel.ChatUsage{CompletionTokens: 20, TotalTokens: 15},
		},
		"total below request estimate": {
			usage: &relaymodel.ChatUsage{TotalTokens: 3},
			want:  relaymodel.ChatUsage{PromptTokens: 7, TotalTokens: 3},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var reported relaymodel.ChatUsage
			if tt.usage != nil {
				reported = *tt.usage
			}

			got := completeUsage(tt.usage, 7, 5)

			assert.Equal(t, tt.want, *got)

			if tt.usage != nil {
				assert.Equal(t, reported, *tt.usage, "the reported usage must be left untouched")
			}
		})
	}
}
