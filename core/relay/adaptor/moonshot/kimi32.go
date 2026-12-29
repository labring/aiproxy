package moonshot

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/bytedance/sonic/ast"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/utils"
)

var (
	kimi32OmittedParams = append(fixedSamplingParamKeys, "n", "thinking")
	errCacheTTL         = errors.New("1h cache writes unsupported for kimi-k3.2-flash, use 5m")
	errToolChoice       = errors.New("tool_choice must name a declared function")
)

// An explicit upstream model wins over the public name. A deployment alias
// with no Moonshot model name can still use the public preset.
func isKimi32Flash(mt *meta.Meta) bool {
	for _, model := range []string{mt.ActualModel, mt.OriginModel} {
		name := strings.ToLower(model[strings.LastIndexByte(model, '/')+1:])
		if strings.HasPrefix(name, "kimi-k") || strings.HasPrefix(name, "moonshot-v1-") {
			return name == kimi32Flash
		}
	}

	return false
}

func supportsKimi32Effort(effort string) bool {
	switch effort {
	case "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}

func patchKimi32Chat(ctx context.Context, node *ast.Node) (bool, error) {
	if ttl, _ := node.Get("prompt_cache_options").Get("ttl").String(); ttl == "1h" {
		return false, errCacheTTL
	}

	changed, err := restrictToolChoiceNode(node)
	if err != nil {
		return false, err
	}

	for _, key := range kimi32OmittedParams {
		removed, _ := node.Unset(key)
		changed = changed || removed
	}

	if effort, _ := node.Get("reasoning_effort").String(); !supportsKimi32Effort(effort) {
		dropped, _ := node.Unset("reasoning_effort")
		changed = changed || dropped
	}

	if limit := node.Get("max_tokens"); limit.Exists() {
		if !node.Get("max_completion_tokens").Exists() {
			if _, err := node.Set("max_completion_tokens", *limit); err != nil {
				return false, err
			}
		}

		_, _ = node.Unset("max_tokens")
		changed = true
	}

	imagesChanged, err := openai.InlineChatImages(ctx, node, "ms://")

	return changed || imagesChanged, err
}

func convertKimi32Request(mt *meta.Meta, req *http.Request) (adaptor.ConvertResult, error) {
	opts := openai.ChatConversionOptions{PreserveEffort: true, PreserveThinking: true}
	patch := func(chat *relaymodel.GeneralOpenAIRequest) error {
		chat.Temperature = nil
		chat.TopP = nil
		chat.FrequencyPenalty = nil
		chat.PresencePenalty = nil
		chat.N = 0

		if effort := chat.ReasoningEffort; effort != nil && !supportsKimi32Effort(*effort) {
			chat.ReasoningEffort = nil
		}

		if chat.MaxCompletionTokens == 0 {
			chat.MaxCompletionTokens = chat.MaxTokens
		}

		chat.MaxTokens = 0

		if err := restrictToolChoice(chat); err != nil {
			return utils.ConvertRequestError(mt, err.Error())
		}

		return openai.InlineRequestImages(req.Context(), chat, "ms://")
	}

	if mt.Mode == mode.Gemini {
		return opts.ConvertGeminiRequest(mt, req, patch)
	}

	// Check the requested TTL before Messages conversion drops cache_control.
	body, err := common.GetRequestBodyReusable(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	ttl, _ := common.GetJSONNodeNoCopy(body, "cache_control", "ttl")
	if value, _ := ttl.String(); value == "1h" {
		return adaptor.ConvertResult{}, utils.ConvertRequestError(mt, errCacheTTL.Error())
	}

	return opts.ConvertClaudeRequest(mt, req, patch)
}

// K3.2 Flash always thinks and rejects a named choice. Requiring the selected function
// as the only available tool preserves the caller's constraint.
func restrictToolChoice(chat *relaymodel.GeneralOpenAIRequest) error {
	choice, ok := chat.ToolChoice.(map[string]any)
	if !ok || choice["type"] != relaymodel.ToolChoiceTypeFunction {
		return nil
	}

	fn, _ := choice["function"].(map[string]any)
	name, _ := fn["name"].(string)

	for _, tool := range chat.Tools {
		if name != "" && tool.Type == relaymodel.ToolChoiceTypeFunction &&
			tool.Function.Name == name {
			chat.Tools = []relaymodel.Tool{tool}
			chat.ToolChoice = relaymodel.ToolChoiceRequired

			return nil
		}
	}

	return errToolChoice
}

// Keep the original Chat tool schema, including fields unknown to the typed converter.
func restrictToolChoiceNode(node *ast.Node) (bool, error) {
	choice := node.Get("tool_choice")
	if kind, _ := choice.Get("type").String(); kind != relaymodel.ToolChoiceTypeFunction {
		return false, nil
	}

	name, _ := choice.Get("function").Get("name").String()
	tools := node.Get("tools")
	list, _ := tools.ArrayUseNode()

	for i := range list {
		kind, _ := list[i].Get("type").String()
		declared, _ := list[i].Get("function").Get("name").String()

		if name != "" && kind == relaymodel.ToolChoiceTypeFunction && declared == name {
			*tools = ast.NewArray([]ast.Node{list[i]})
			*choice = ast.NewString(relaymodel.ToolChoiceRequired)

			return true, nil
		}
	}

	return false, errToolChoice
}
