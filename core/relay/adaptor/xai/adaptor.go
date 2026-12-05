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
	if !isReasoningModel(meta.ActualModel) {
		return a.Adaptor.ConvertRequest(meta, store, req)
	}

	switch meta.Mode {
	case mode.ChatCompletions:
		useResponses, err := openai.ShouldUseResponsesAPI(meta)
		if err != nil {
			return adaptor.ConvertResult{}, err
		}

		if useResponses {
			return a.Adaptor.ConvertRequest(meta, store, req)
		}

		return openai.ConvertChatCompletionsRequest(
			meta,
			req,
			false,
			openai.PatchOpenAIReasoningEffort(meta),
			removeUnsupportedParamsFromNode,
		)
	case mode.Anthropic:
		if openai.IsResponsesOnlyModelAny(&meta.ModelConfig, meta.OriginModel, meta.ActualModel) {
			return a.Adaptor.ConvertRequest(meta, store, req)
		}

		return openai.ConvertClaudeRequest(meta, req, removeUnsupportedParams)
	case mode.Gemini:
		if openai.IsResponsesOnlyModelAny(&meta.ModelConfig, meta.OriginModel, meta.ActualModel) {
			return a.Adaptor.ConvertRequest(meta, store, req)
		}

		return openai.ConvertGeminiRequest(meta, req, removeUnsupportedParams)
	default:
		return a.Adaptor.ConvertRequest(meta, store, req)
	}
}

// isReasoningModel reports whether the model is an xAI reasoning model that
// rejects stop, presence_penalty and frequency_penalty.
// https://docs.x.ai/docs/guides/reasoning
func isReasoningModel(modelName string) bool {
	modelName = strings.ToLower(modelName)

	switch {
	case strings.HasPrefix(modelName, "grok-3-mini"):
		return true
	case strings.HasPrefix(modelName, "grok-4"):
		return !strings.Contains(modelName, "non-reasoning")
	default:
		return false
	}
}

var unsupportedReasoningParams = []string{"stop", "presence_penalty", "frequency_penalty"}

func removeUnsupportedParamsFromNode(node *ast.Node) error {
	for _, key := range unsupportedReasoningParams {
		if _, err := node.Unset(key); err != nil {
			return err
		}
	}

	return nil
}

func removeUnsupportedParams(req *relaymodel.GeneralOpenAIRequest) error {
	req.Stop = nil
	req.PresencePenalty = nil
	req.FrequencyPenalty = nil

	return nil
}

func (a *Adaptor) DoResponse(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if !adaptor.IsSuccessfulResponseStatus(meta.Mode, resp.StatusCode) {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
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
