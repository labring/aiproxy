package anthropic

import (
	"fmt"
	"strings"

	relaymodel "github.com/labring/aiproxy/core/relay/model"
	relayutils "github.com/labring/aiproxy/core/relay/utils"
)

func ResolveModelName(originModel, actualModel string) string {
	if modelName := relayutils.FirstMatchingModelName(
		func(modelName string) bool {
			modelName = strings.ToLower(modelName)
			return strings.Contains(modelName, "claude") || strings.Contains(modelName, "mythos")
		},
		originModel,
		actualModel,
	); modelName != "" {
		// A public alias does not describe the destination, so a recognized
		// destination model wins over it.
		if modelName == originModel && !isClaudeModelID(originModel) &&
			isClaudeModelID(actualModel) {
			return actualModel
		}

		return modelName
	}

	return relayutils.PreferredModelName(originModel, actualModel)
}

func isClaudeModelID(model string) bool {
	_, _, _, ok := relayutils.ParseClaudeFamilyVersion(model)

	return ok
}

func isForcedToolChoice(choiceType string) bool {
	return choiceType == relaymodel.ToolChoiceAny || choiceType == relaymodel.ToolChoiceTypeTool
}

func validateToolChoice(model string, caps relayutils.ClaudeCapabilities, choiceType string) error {
	if isForcedToolChoice(choiceType) && !caps.SupportsForcedToolChoice {
		return fmt.Errorf(
			"invalid tool_choice: %s does not support forced tool choice (use auto or none)",
			model,
		)
	}

	return nil
}

// applyThinkingConstraints drops manual thinking when the tool choice forces
// tool use, restoring the output limit that the thinking budget may have
// raised, and clears the sampling parameters that Claude rejects while
// thinking is on.
func applyThinkingConstraints(
	request *relaymodel.ClaudeRequest,
	toolChoiceType string,
	maxTokensWithoutThinking int,
) {
	if request.Thinking == nil || request.Thinking.Type == relaymodel.ClaudeThinkingTypeDisabled {
		return
	}

	if isForcedToolChoice(toolChoiceType) &&
		request.Thinking.Type == relaymodel.ClaudeThinkingTypeEnabled {
		request.Thinking = nil
		request.MaxTokens = maxTokensWithoutThinking

		return
	}

	request.Temperature = nil
	request.TopK = 0

	if request.TopP != nil && *request.TopP < 0.95 {
		request.TopP = nil
	}
}

// applySamplingConstraints clears sampling parameters that Claude rejects on
// models where custom sampling is unsupported and drops top_p when
// both temperature and top_p are set.
func applySamplingConstraints(
	caps relayutils.ClaudeCapabilities,
	request *relaymodel.ClaudeRequest,
) {
	if caps.AdaptiveOnly {
		request.Temperature = nil
		request.TopP = nil
		request.TopK = 0

		return
	}

	if request.Temperature != nil && request.TopP != nil {
		// Claude does not allow both temperature and top_p to be specified
		request.TopP = nil
	}
}
