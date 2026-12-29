package moonshot

import (
	"fmt"
	"net/http"
	"net/url"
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
	"github.com/labring/aiproxy/core/relay/utils"
)

type Adaptor struct {
	openai.Adaptor
}

func init() {
	registry.Register(model.ChannelTypeMoonshot, &Adaptor{})
}

const baseURL = "https://api.moonshot.cn/v1"

func (a *Adaptor) DefaultBaseURL() string {
	return baseURL
}

func (a *Adaptor) SupportMode(mt *meta.Meta) bool {
	m := adaptor.ModeFromMeta(mt)

	return m == mode.ChatCompletions ||
		m == mode.Completions ||
		m == mode.Embeddings ||
		m == mode.Moderations ||
		m == mode.ImagesGenerations ||
		m == mode.ImagesEdits ||
		m == mode.AudioSpeech ||
		m == mode.AudioTranscription ||
		m == mode.AudioTranslation ||
		m == mode.Rerank ||
		m == mode.ParsePdf ||
		m == mode.VideoGenerationsJobs ||
		m == mode.VideoGenerationsGetJobs ||
		m == mode.VideoGenerationsContent ||
		m == mode.Anthropic ||
		m == mode.Gemini
}

func (a *Adaptor) GetRequestURL(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
) (adaptor.RequestURL, error) {
	switch meta.Mode {
	case mode.ChatCompletions, mode.Anthropic, mode.Gemini:
		if isKimi32Flash(meta) {
			target, err := url.JoinPath(meta.Channel.BaseURL, "/chat/completions")

			return adaptor.RequestURL{Method: http.MethodPost, URL: target}, err
		}
	case mode.Responses,
		mode.ResponsesGet,
		mode.ResponsesDelete,
		mode.ResponsesCancel,
		mode.ResponsesInputItems:
		return adaptor.RequestURL{}, fmt.Errorf("unsupported mode: %s", meta.Mode)
	}

	return a.Adaptor.GetRequestURL(meta, store, c)
}

func (a *Adaptor) ConvertRequest(
	meta *meta.Meta,
	store adaptor.Store,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	switch meta.Mode {
	case mode.Responses,
		mode.ResponsesGet,
		mode.ResponsesDelete,
		mode.ResponsesCancel,
		mode.ResponsesInputItems:
		return adaptor.ConvertResult{}, fmt.Errorf("unsupported mode: %s", meta.Mode)
	case mode.ChatCompletions:
		return openai.ConvertChatCompletionsRequest(
			meta,
			req,
			false,
			func(node *ast.Node) (bool, error) {
				if isKimi32Flash(meta) {
					return patchKimi32Chat(req.Context(), node)
				}

				return patchReasoningFromNode(meta, node)
			},
		)
	case mode.Anthropic, mode.Gemini:
		if isKimi32Flash(meta) {
			return convertKimi32Request(meta, req)
		}

		patch := func(chat *relaymodel.GeneralOpenAIRequest) error {
			return patchReasoningRequest(meta, chat)
		}
		if meta.Mode == mode.Gemini {
			return openai.ConvertGeminiRequest(meta, req, patch)
		}

		return openai.ConvertClaudeRequest(meta, req, patch)
	default:
		return a.Adaptor.ConvertRequest(meta, store, req)
	}
}

func (a *Adaptor) DoResponse(
	mt *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if !isKimi32Flash(mt) {
		return a.Adaptor.DoResponse(mt, store, c, resp)
	}

	opts := openai.DoResponseOptions{ChatCompletionsOnly: true, PreserveThinking: true}

	return openai.DoResponse(mt, store, c, resp, opts)
}

func patchReasoningFromNode(meta *meta.Meta, node *ast.Node) (bool, error) {
	changed := false

	if node != nil && hasFixedSamplingParams(meta) {
		for _, key := range fixedSamplingParamKeys {
			if node.Get(key).Exists() {
				_, _ = node.Unset(key)
				changed = true
			}
		}
	}

	reasoning, err := utils.ParseOpenAIReasoningFromNode(node)
	if err != nil {
		return changed, err
	}

	reasoningChanged, err := applyReasoningToMoonshotNode(meta, node, reasoning)

	return changed || reasoningChanged, err
}

func patchReasoningRequest(meta *meta.Meta, openAIReq *relaymodel.GeneralOpenAIRequest) error {
	if openAIReq != nil && hasFixedSamplingParams(meta) {
		openAIReq.Temperature = nil
		openAIReq.TopP = nil
		openAIReq.PresencePenalty = nil
		openAIReq.FrequencyPenalty = nil
	}

	reasoning := utils.ParseOpenAIReasoning(openAIReq)
	applyReasoningToMoonshotRequest(meta, openAIReq, reasoning)

	return nil
}

func applyReasoningToMoonshotNode(
	meta *meta.Meta,
	node *ast.Node,
	reasoning relaymodel.NormalizedReasoning,
) (bool, error) {
	if node == nil || !reasoning.Specified {
		return false, nil
	}

	_, _ = node.Unset("reasoning_effort")

	if !supportsThinkingToggle(meta) {
		_, _ = node.Unset("thinking")
		return true, nil
	}

	thinkingType := relaymodel.ClaudeThinkingTypeEnabled
	if reasoning.Disabled ||
		utils.ReasoningToOpenAIEffort(reasoning) == relaymodel.ReasoningEffortNone {
		thinkingType = relaymodel.ClaudeThinkingTypeDisabled
	}

	if _, err := node.SetAny(
		"thinking",
		relaymodel.ClaudeThinking{Type: thinkingType},
	); err != nil {
		return false, err
	}

	return true, nil
}

func applyReasoningToMoonshotRequest(
	meta *meta.Meta,
	req *relaymodel.GeneralOpenAIRequest,
	reasoning relaymodel.NormalizedReasoning,
) {
	if req == nil || !reasoning.Specified {
		return
	}

	req.ReasoningEffort = nil

	if !supportsThinkingToggle(meta) {
		req.Thinking = nil
		return
	}

	thinkingType := relaymodel.ClaudeThinkingTypeEnabled
	if reasoning.Disabled ||
		utils.ReasoningToOpenAIEffort(reasoning) == relaymodel.ReasoningEffortNone {
		thinkingType = relaymodel.ClaudeThinkingTypeDisabled
	}

	req.Thinking = &relaymodel.ClaudeThinking{Type: thinkingType}
}

func supportsThinkingToggle(meta *meta.Meta) bool {
	modelName := moonshotModelName(meta)
	modelName = strings.ToLower(modelName)

	return strings.HasPrefix(modelName, "kimi-k2.5") ||
		strings.HasPrefix(modelName, "kimi-k2.6")
}

// fixedSamplingParamKeys are the sampling parameters that Moonshot fixes for
// some Kimi models and rejects when the client sends a different value.
var fixedSamplingParamKeys = []string{
	"temperature",
	"top_p",
	"presence_penalty",
	"frequency_penalty",
}

// hasFixedSamplingParams reports whether the model uses fixed sampling
// parameters, so client-provided values must be omitted and Moonshot applies
// its own settings.
// https://platform.kimi.ai/docs/api/models-overview.md
func hasFixedSamplingParams(meta *meta.Meta) bool {
	switch strings.ToLower(moonshotModelName(meta)) {
	case "kimi-k2.6",
		"kimi-k2.7-code",
		"kimi-k2.7-code-highspeed",
		"kimi-k3",
		"kimi-k3.1-pro",
		"kimi-k3.1-pro-highspeed":
		return true
	default:
		return false
	}
}

func moonshotModelName(meta *meta.Meta) string {
	if meta == nil {
		return ""
	}

	if meta.ActualModel != "" {
		return meta.ActualModel
	}

	return meta.OriginModel
}

func (a *Adaptor) Metadata() adaptor.Metadata {
	return adaptor.Metadata{
		Readme: "Moonshot API\nOpenAI-compatible endpoint\nSupports Gemini-compatible request conversion",
		Models: ModelList,
	}
}
