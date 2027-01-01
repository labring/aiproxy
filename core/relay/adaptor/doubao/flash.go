package doubao

import (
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

const kimiCacheError = "1h cache writes unsupported for " + kimi32Flash + ", use 5m"

type flashModel string

// Prefer the upstream model. Ark endpoint IDs carry no model information.
func arkFlashModel(mt *meta.Meta) flashModel {
	name := strings.ToLower(mt.ActualModel)
	if name == "" || strings.HasPrefix(name, "ep-") {
		name = strings.ToLower(mt.OriginModel)
	}

	name = name[strings.LastIndexByte(name, '/')+1:]
	switch name {
	case kimi32Flash, deepSeek41Flash, deepSeek41FlashEconomy:
		return flashModel(name)
	default:
		return ""
	}
}

// Ark accepts effort alone as the thinking switch. Keep an omitted effort
// absent so Ark applies the model default (Kimi max, DeepSeek high).
func (model flashModel) effort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "max", "maximum", "ultra":
		return "max"
	}

	level := relaymodel.NormalizeReasoningEffort(raw)
	switch level {
	case relaymodel.ReasoningEffortNone:
		if model == kimi32Flash {
			return "low"
		}
	case relaymodel.ReasoningEffortMinimal:
		return "low"
	case relaymodel.ReasoningEffortMedium, relaymodel.ReasoningEffortXHigh:
		if model != kimi32Flash {
			return "high"
		}
	}

	return level
}

func (model flashModel) patch(mt *meta.Meta) func(*ast.Node) (bool, error) {
	return func(node *ast.Node) (bool, error) {
		changed := false
		if model == kimi32Flash {
			cache := node.Get("prompt_cache_options")
			cacheMode, _ := cache.Get("mode").String()
			ttl, _ := cache.Get("ttl").String()
			// Explicit caches have their own lifetime. Ark ignores the request TTL.
			if cacheMode != "explicit" && strings.EqualFold(ttl, "1h") {
				return false, utils.ConvertRequestError(mt, kimiCacheError)
			}

			changed, _ = node.Unset("temperature")
		}

		for _, key := range []string{"frequency_penalty", "presence_penalty"} {
			removed, _ := node.Unset(key)
			changed = changed || removed
		}

		updated, err := model.patchEffort(node, mt.Mode)

		return changed || updated, err
	}
}

func (model flashModel) patchEffort(node *ast.Node, m mode.Mode) (bool, error) {
	target, key := node, "reasoning_effort"
	if m == mode.Responses {
		target, key = node.Get("reasoning"), "effort"
	}

	raw, _ := target.Get(key).String()
	kind, _ := node.Get("thinking").Get("type").String()

	effort := model.effort(raw)
	switch {
	case model == kimi32Flash:
		if effort == "" && kind == "disabled" {
			effort = "low"
		}
	case kind == "disabled":
		// A conflicting effort (even minimal) would turn DeepSeek thinking back on.
		effort = relaymodel.ReasoningEffortNone
	case effort == "":
		return false, nil
	}

	// Write the effort first. Unsetting a sibling can invalidate a child node.
	changed := effort != "" && raw != effort
	if changed {
		if m == mode.Responses && (!target.Exists() || target.TypeSafe() == ast.V_NULL) {
			if _, err := node.Set("reasoning", ast.NewObject(nil)); err != nil {
				return false, err
			}

			target = node.Get("reasoning")
		}

		if _, err := target.Set(key, ast.NewString(effort)); err != nil {
			return false, err
		}
	}

	removed, err := node.Unset("thinking")

	return changed || removed, err
}

func (model flashModel) convertToChat(
	mt *meta.Meta,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	opts := openai.ChatConversionOptions{MapEffort: model.effort, PreserveThinking: true}
	patch := func(chat *relaymodel.GeneralOpenAIRequest) error {
		if model == kimi32Flash {
			chat.Temperature = nil
		}

		chat.FrequencyPenalty = nil
		chat.PresencePenalty = nil

		return nil
	}

	if mt.Mode == mode.Gemini {
		return opts.ConvertGeminiRequest(mt, req, patch)
	}

	if model == kimi32Flash {
		node, err := common.UnmarshalRequest2ValidatedNode(req)
		if err != nil {
			return adaptor.ConvertResult{}, err
		}

		if openai.HasClaudeHourCache(&node) {
			return adaptor.ConvertResult{}, utils.ConvertRequestError(mt, kimiCacheError)
		}
	}

	return opts.ConvertClaudeRequest(mt, req, patch)
}
