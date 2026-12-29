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

// K3.2 defaults to max when effort is omitted, and distinguishes max from xhigh.
func kimi32Effort(raw string) string {
	effort := strings.ToLower(strings.TrimSpace(raw))
	switch effort {
	case "minimal":
		return "low"
	case "low", "medium", "high", "xhigh", "max":
		return effort
	default:
		return ""
	}
}

func patchKimi32Chat(ctx context.Context, node *ast.Node) (bool, error) {
	ttl, _ := node.Get("prompt_cache_options").Get("ttl").String()
	if strings.EqualFold(ttl, "1h") {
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

	if effort := node.Get("reasoning_effort"); effort.Exists() {
		raw, _ := effort.String()
		if normalized := kimi32Effort(raw); normalized == "" {
			_, _ = node.Unset("reasoning_effort")
			changed = true
		} else if normalized != raw {
			*effort = ast.NewString(normalized)
			changed = true
		}
	}

	limit := node.Get("max_completion_tokens")
	if limit.Exists() && limit.TypeSafe() == ast.V_NULL {
		_, _ = node.Unset("max_completion_tokens")
		changed = true
	}

	if legacy := node.Get("max_tokens"); legacy.Exists() {
		if legacy.TypeSafe() != ast.V_NULL && !node.Get("max_completion_tokens").Exists() {
			if _, err := node.Set("max_completion_tokens", *legacy); err != nil {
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

		if effort := chat.ReasoningEffort; effort != nil {
			*effort = kimi32Effort(*effort)
			if *effort == "" {
				chat.ReasoningEffort = nil
			}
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
	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	if hasHourCache(&node) {
		return adaptor.ConvertResult{}, utils.ConvertRequestError(mt, errCacheTTL.Error())
	}

	return opts.ConvertClaudeRequest(mt, req, patch)
}

// Follow Messages block arrays, including tool_result.content, but never tool inputs or schemas.
func hasHourCache(node *ast.Node) bool {
	if ttl, _ := node.Get("cache_control").Get("ttl").String(); strings.EqualFold(ttl, "1h") {
		return true
	}

	for _, key := range []string{"system", "messages", "tools", "content"} {
		child := node.Get(key)
		if !child.Exists() || child.TypeSafe() != ast.V_ARRAY {
			continue
		}

		blocks, _ := child.ArrayUseNode()
		for i := range blocks {
			if hasHourCache(&blocks[i]) {
				return true
			}
		}
	}

	return false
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
	if name == "" {
		return false, errToolChoice
	}

	found := keepNamedTool(node.Get("tools"), name)
	if !found {
		_, _ = node.Unset("tools")
	}

	// Dynamic tools become visible at their original position in the conversation.
	messages := node.Get("messages")
	list, _ := messages.ArrayUseNode()
	kept := list[:0]

	for i := range list {
		msg := &list[i]
		role, _ := msg.Get("role").String()

		if role == "system" && msg.Get("tools").Exists() {
			switch {
			case !found && keepNamedTool(msg.Get("tools"), name):
				found = true
			case msg.Get("content").Exists():
				_, _ = msg.Unset("tools")
			default:
				continue
			}
		}

		kept = append(kept, *msg)
	}

	if !found {
		return false, errToolChoice
	}

	if len(list) > 0 {
		*messages = ast.NewArray(kept)
	}

	*node.Get("tool_choice") = ast.NewString(relaymodel.ToolChoiceRequired)

	return true, nil
}

func keepNamedTool(tools *ast.Node, name string) bool {
	list, _ := tools.ArrayUseNode()
	for i := range list {
		kind, _ := list[i].Get("type").String()
		declared, _ := list[i].Get("function").Get("name").String()

		if kind == relaymodel.ToolChoiceTypeFunction && declared == name {
			*tools = ast.NewArray([]ast.Node{list[i]})

			return true
		}
	}

	return false
}
