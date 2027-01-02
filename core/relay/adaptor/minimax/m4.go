package minimax

import (
	"net/url"
	"strings"

	"github.com/bytedance/sonic/ast"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/utils"
)

func isM4(mt *meta.Meta) bool {
	for _, modelName := range []string{mt.ActualModel, mt.OriginModel} {
		name := strings.ToLower(modelName[strings.LastIndexByte(modelName, '/')+1:])
		if strings.HasPrefix(name, "minimax-") || strings.HasPrefix(name, "abab") {
			return strings.EqualFold(name, miniMaxM4)
		}
	}

	return false
}

const usCapabilityError = "api-us.minimax.io supports only text, auto tool choice and no parallel tool control"

func isUSHosting(mt *meta.Meta) bool {
	u, err := url.Parse(mt.Channel.BaseURL)

	return err == nil && strings.EqualFold(u.Hostname(), "api-us.minimax.io")
}

func patchM4GeminiRequest(mt *meta.Meta, chat *relaymodel.GeneralOpenAIRequest) error {
	chat.Temperature = nil
	chat.TopP = nil

	if effort := chat.ReasoningEffort; effort != nil {
		switch *effort {
		case relaymodel.ReasoningEffortNone:
			chat.ReasoningEffort = nil
		case relaymodel.ReasoningEffortMinimal:
			*effort = relaymodel.ReasoningEffortLow
		}
	}

	if isUSHosting(mt) &&
		((chat.ResponseFormat != nil && chat.ResponseFormat.Type != "text") ||
			(chat.ToolChoice != nil && chat.ToolChoice != "auto")) {
		return utils.ConvertRequestError(mt, usCapabilityError)
	}

	return nil
}

func hasValue(node *ast.Node) bool {
	return node.Exists() && node.TypeSafe() != ast.V_NULL
}

func patchM4Node(mt *meta.Meta, node *ast.Node) (bool, error) {
	if isUSHosting(mt) {
		format, _ := node.Get("response_format").Get("type").String()
		choice := node.Get("tool_choice")

		kind, _ := choice.String()
		if choice.Exists() && choice.TypeSafe() == ast.V_OBJECT {
			kind, _ = choice.Get("type").String()
		}

		if (format != "" && format != "text") || (hasValue(choice) && kind != "auto") ||
			hasValue(node.Get("parallel_tool_calls")) ||
			hasValue(choice.Get("disable_parallel_tool_use")) ||
			hasValue(node.Get("output_config").Get("format")) {
			return false, utils.ConvertRequestError(mt, usCapabilityError)
		}
	}

	// M4 always uses adaptive thinking. Omitting thinking also allows forced tools.
	changed := false
	for _, key := range []string{"temperature", "top_p", "thinking"} {
		removed, _ := node.Unset(key)
		changed = changed || removed
	}

	effortChanged := patchM4Effort(node, "reasoning_effort")
	outputChanged := patchM4Effort(node.Get("output_config"), "effort")

	return changed || effortChanged || outputChanged, nil
}

func patchM4Effort(node *ast.Node, key string) bool {
	effort, _ := node.Get(key).String()
	switch relaymodel.NormalizeReasoningEffort(effort) {
	case relaymodel.ReasoningEffortNone:
		_, _ = node.Unset(key)
	case relaymodel.ReasoningEffortMinimal:
		*node.Get(key) = ast.NewString(relaymodel.ReasoningEffortLow)
	default:
		return false
	}

	return true
}
