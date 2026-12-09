package xai

import (
	"net/http"
	"strings"

	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/adaptor/registry"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

type Adaptor struct {
	openai.Adaptor
}

func init() {
	registry.Register(model.ChannelTypeXAI, &Adaptor{})
}

const baseURL = "https://api.x.ai/v1"

func (a *Adaptor) DefaultBaseURL() string {
	return baseURL
}

func (a *Adaptor) ConvertRequest(
	meta *meta.Meta,
	store adaptor.Store,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	switch meta.Mode {
	case mode.ChatCompletions:
		useResponses, err := openai.ShouldUseResponsesAPI(meta)
		if err != nil {
			return adaptor.ConvertResult{}, err
		}

		// The Responses API accepts these parameters and ignores them.
		if useResponses {
			return a.Adaptor.ConvertRequest(meta, store, req)
		}

		return openai.ConvertChatCompletionsRequest(
			meta,
			req,
			false,
			openai.PatchOpenAIReasoningEffort(meta),
			removeUnsupportedParamsFromNode(meta),
		)
	case mode.Anthropic:
		if openai.IsResponsesOnlyModelAny(&meta.ModelConfig, meta.OriginModel, meta.ActualModel) {
			return a.Adaptor.ConvertRequest(meta, store, req)
		}

		return openai.ConvertClaudeRequest(meta, req, removeUnsupportedParams(meta))
	case mode.Gemini:
		if openai.IsResponsesOnlyModelAny(&meta.ModelConfig, meta.OriginModel, meta.ActualModel) {
			return a.Adaptor.ConvertRequest(meta, store, req)
		}

		return openai.ConvertGeminiRequest(meta, req, removeUnsupportedParams(meta))
	default:
		return a.Adaptor.ConvertRequest(meta, store, req)
	}
}

// On the Chat Completions API, current Grok models reject presence_penalty and
// frequency_penalty with a 400 error, and reasoning models reject stop as well.
// https://docs.x.ai/docs/guides/reasoning
var unsupportedPenaltyParams = []string{"presence_penalty", "frequency_penalty"}

func removeUnsupportedParamsFromNode(mt *meta.Meta) func(node *ast.Node) (bool, error) {
	return func(node *ast.Node) (bool, error) {
		changed := false

		for _, key := range unsupportedPenaltyParams {
			if !node.Get(key).Exists() {
				continue
			}

			if _, err := node.Unset(key); err != nil {
				return false, err
			}

			changed = true
		}

		var effort string
		if effortNode := node.Get("reasoning_effort"); effortNode.Exists() {
			effort, _ = effortNode.String()
		}

		if isReasoningModel(mt.ActualModel, effort) {
			if node.Get("stop").Exists() {
				if _, err := node.Unset("stop"); err != nil {
					return false, err
				}

				changed = true
			}
		}

		return changed, nil
	}
}

func removeUnsupportedParams(mt *meta.Meta) openai.OpenAIRequestHook {
	return func(req *relaymodel.GeneralOpenAIRequest) error {
		req.PresencePenalty = nil
		req.FrequencyPenalty = nil

		if isReasoningModel(mt.ActualModel, reasoningEffortOf(req.ReasoningEffort)) {
			req.Stop = nil
		}

		return nil
	}
}

// isReasoningModel reports whether the request runs a Grok model with reasoning
// on, which is the only case where stop is rejected. Retired slugs are served
// by grok-4.3, so they follow its rules. Models that are not known keep stop,
// as removing it changes what the model may generate.
func isReasoningModel(modelName, effort string) bool {
	modelName = strings.ToLower(modelName)

	reasoningOff := relaymodel.NormalizeReasoningEffort(effort) == relaymodel.ReasoningEffortNone

	switch {
	case strings.Contains(modelName, "non-reasoning"):
		return false
	case strings.HasPrefix(modelName, "grok-4.3"):
		return !reasoningOff
	case strings.HasPrefix(modelName, "grok-4"), strings.HasPrefix(modelName, "grok-3"):
		// Reasoning cannot be turned off on grok-4.5 and later. grok-3
		// redirects to grok-4.3 with reasoning on.
		return true
	default:
		return false
	}
}

func reasoningEffortOf(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func (a *Adaptor) DoResponse(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if !adaptor.IsSuccessfulResponseStatus(meta.Mode, resp.StatusCode) {
		return adaptor.DoResponseResult{}, ErrorHandler(meta, resp)
	}

	return a.Adaptor.DoResponse(meta, store, c, resp)
}

func (a *Adaptor) Metadata() adaptor.Metadata {
	return adaptor.Metadata{
		Readme:       "xAI API\nOpenAI-compatible endpoint",
		ConfigSchema: openai.ConfigSchema(),
		Models:       ModelList,
	}
}
