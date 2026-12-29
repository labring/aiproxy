package moonshot

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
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
		target, err := url.JoinPath(meta.Channel.BaseURL, "/chat/completions")
		if err != nil {
			return adaptor.RequestURL{}, err
		}

		return adaptor.RequestURL{Method: http.MethodPost, URL: target}, nil
	case mode.Responses,
		mode.ResponsesGet,
		mode.ResponsesDelete,
		mode.ResponsesCancel,
		mode.ResponsesInputItems:
		return adaptor.RequestURL{}, fmt.Errorf("unsupported mode: %s", meta.Mode)
	default:
		return a.Adaptor.GetRequestURL(meta, store, c)
	}
}

func (a *Adaptor) ConvertRequest(
	meta *meta.Meta,
	store adaptor.Store,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	name := moonshotModelName(meta)
	k3 := isKimiK3(name)
	opts := openai.ChatConversionOptions{PreserveEffort: k3, PreserveThinking: k3}
	patch := func(chat *relaymodel.GeneralOpenAIRequest) error {
		patchReasoningRequest(name, chat)

		if k3 {
			if err := restrictToolChoice(chat); err != nil {
				return utils.ConvertRequestError(meta, err.Error())
			}
		}

		if name == kimi32Flash {
			if chat.MaxCompletionTokens == 0 {
				chat.MaxCompletionTokens = chat.MaxTokens
			}

			chat.MaxTokens = 0

			return openai.InlineRequestImages(req.Context(), chat, "ms://")
		}

		return nil
	}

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
				changed, err := patchReasoningFromNode(name, node)
				if err != nil || !k3 {
					return changed, err
				}

				selected, err := restrictToolChoiceNode(node)
				changed = changed || selected

				if err != nil || name != kimi32Flash {
					return changed, err
				}

				if ttl, _ := node.Get("prompt_cache_options").Get("ttl").String(); ttl == "1h" {
					return false, errCacheTTL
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

				imagesChanged, err := openai.InlineChatImages(req.Context(), node, "ms://")

				return changed || imagesChanged, err
			},
		)
	case mode.Anthropic:
		if name == kimi32Flash {
			// The generic Messages conversion does not retain top-level cache_control.
			body, err := common.GetRequestBodyReusable(req)
			if err != nil {
				return adaptor.ConvertResult{}, err
			}

			ttl, _ := common.GetJSONNodeNoCopy(body, "cache_control", "ttl")
			if value, _ := ttl.String(); value == "1h" {
				return adaptor.ConvertResult{}, utils.ConvertRequestError(meta, errCacheTTL.Error())
			}
		}

		return opts.ConvertClaudeRequest(meta, req, patch)
	case mode.Gemini:
		return opts.ConvertGeminiRequest(meta, req, patch)
	default:
		return a.Adaptor.ConvertRequest(meta, store, req)
	}
}

func (a *Adaptor) DoResponse(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	return openai.DoResponse(
		meta,
		store,
		c,
		resp,
		openai.DoResponseOptions{
			ChatCompletionsOnly: true,
			PreserveThinking:    isKimiK3(moonshotModelName(meta)),
		},
	)
}

var (
	errCacheTTL   = errors.New("1h cache writes unsupported for kimi-k3.2-flash, use 5m")
	errToolChoice = errors.New("tool_choice must name a declared function")
)

// K3 always thinks and rejects a named choice. Requiring the selected function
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

func patchReasoningFromNode(name string, node *ast.Node) (bool, error) {
	changed := false

	if hasFixedSamplingParams(name) {
		for _, key := range fixedSamplingParamKeys {
			removed, _ := node.Unset(key)
			changed = changed || removed
		}
	}

	if isKimiK3(name) {
		removed, _ := node.Unset("thinking")

		effort, _ := node.Get("reasoning_effort").String()
		if !supportsEffort(name, effort) {
			dropped, _ := node.Unset("reasoning_effort")
			changed = changed || dropped
		}

		return changed || removed, nil
	}

	reasoning, err := utils.ParseOpenAIReasoningFromNode(node)
	if err != nil {
		return changed, err
	}

	if !reasoning.Specified {
		return changed, nil
	}

	_, _ = node.Unset("reasoning_effort")

	if thinking := kimiThinking(name, reasoning); thinking != nil {
		_, err = node.SetAny("thinking", thinking)
	} else {
		_, _ = node.Unset("thinking")
	}

	return true, err
}

func patchReasoningRequest(name string, openAIReq *relaymodel.GeneralOpenAIRequest) {
	if hasFixedSamplingParams(name) {
		openAIReq.Temperature = nil
		openAIReq.TopP = nil
		openAIReq.PresencePenalty = nil
		openAIReq.FrequencyPenalty = nil
		openAIReq.N = 0
	}

	if isKimiK3(name) {
		openAIReq.Thinking = nil
		if effort := openAIReq.ReasoningEffort; effort != nil && !supportsEffort(name, *effort) {
			openAIReq.ReasoningEffort = nil
		}

		return
	}

	reasoning := utils.ParseOpenAIReasoning(openAIReq)
	if reasoning.Specified {
		openAIReq.ReasoningEffort = nil
		openAIReq.Thinking = kimiThinking(name, reasoning)
	}
}

// Only K2.5 and K2.6 translate effort into a thinking toggle.
func kimiThinking(
	name string,
	reasoning relaymodel.NormalizedReasoning,
) *relaymodel.ClaudeThinking {
	if !strings.HasPrefix(name, "kimi-k2.5") && !strings.HasPrefix(name, "kimi-k2.6") {
		return nil
	}

	thinkingType := relaymodel.ClaudeThinkingTypeEnabled
	if reasoning.Disabled ||
		utils.ReasoningToOpenAIEffort(reasoning) == relaymodel.ReasoningEffortNone {
		thinkingType = relaymodel.ClaudeThinkingTypeDisabled
	}

	return &relaymodel.ClaudeThinking{Type: thinkingType}
}

// fixedSamplingParamKeys are the sampling parameters that Moonshot fixes for
// some Kimi models and rejects when the client sends a different value.
var fixedSamplingParamKeys = []string{
	"temperature",
	"top_p",
	"presence_penalty",
	"frequency_penalty",
	"n",
}

// hasFixedSamplingParams reports whether the model uses fixed sampling
// parameters, so client-provided values must be omitted and Moonshot applies
// its own settings.
// https://platform.kimi.ai/docs/api/models-overview.md
func hasFixedSamplingParams(name string) bool {
	return isKimiK3(name) || name == "kimi-k2.6" || name == "kimi-k2.7-code" ||
		name == "kimi-k2.7-code-highspeed"
}

func isKimiK3(name string) bool {
	return name == kimi32Flash || name == "kimi-k3" || name == "kimi-k3.1-pro" ||
		name == "kimi-k3.1-pro-highspeed"
}

func supportsEffort(name, effort string) bool {
	switch effort {
	case "low", "high", "max":
		return true
	case "medium", "xhigh":
		return name == kimi32Flash
	default:
		return false
	}
}

func moonshotModelName(meta *meta.Meta) string {
	if meta == nil {
		return ""
	}

	for _, modelName := range []string{meta.ActualModel, meta.OriginModel} {
		name := strings.ToLower(modelName[strings.LastIndexByte(modelName, '/')+1:])
		if strings.HasPrefix(name, "kimi-k") || strings.HasPrefix(name, "moonshot-v1-") {
			return name
		}
	}

	return ""
}

func (a *Adaptor) Metadata() adaptor.Metadata {
	return adaptor.Metadata{
		Readme: "Moonshot API\nOpenAI-compatible endpoint\nSupports Gemini-compatible request conversion",
		Models: ModelList,
	}
}
