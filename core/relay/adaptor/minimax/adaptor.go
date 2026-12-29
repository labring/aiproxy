package minimax

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/adaptor/registry"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/utils"
)

type Adaptor struct {
	openai.Adaptor
	configCache utils.ChannelConfigCache[Config]
}

func init() {
	registry.Register(model.ChannelTypeMinimax, &Adaptor{})
}

const (
	baseURL          = "https://api.minimaxi.com/v1"
	legacyBaseURL    = "https://api.minimax.chat/v1"
	anthropicBaseURL = "https://api.minimaxi.com/anthropic/v1"
)

func (a *Adaptor) DefaultBaseURL() string {
	return baseURL
}

func (a *Adaptor) SupportMode(mt *meta.Meta) bool {
	m := adaptor.ModeFromMeta(mt)

	return m == mode.ChatCompletions ||
		m == mode.Embeddings ||
		m == mode.AudioSpeech ||
		m == mode.Anthropic ||
		m == mode.Gemini
}

func (a *Adaptor) Metadata() adaptor.Metadata {
	return adaptor.Metadata{
		Readme:  "MiniMax API\nOpenAI-compatible base URL: https://api.minimaxi.com/v1\nAnthropic-compatible base URL: https://api.minimaxi.com/anthropic/v1\nSupports chat, embeddings, TTS, Gemini-compatible requests, and Anthropic-compatible requests\nKey format supports `api_key` or `api_key|group_id`; `group_id` remains optional for backward compatibility",
		KeyHelp: "api_key or api_key|group_id",
		Models:  ModelList,
		ConfigSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"use_chat_completions_path": map[string]any{
					"type":        "boolean",
					"title":       "Use /chat/completions Path",
					"description": "Defaults to /chat/completions for MiniMax-M4 and /text/chatcompletion_v2 otherwise. Set explicitly to override.",
				},
			},
		},
	}
}

func (a *Adaptor) SetupRequestHeader(
	meta *meta.Meta,
	_ adaptor.Store,
	c *gin.Context,
	req *http.Request,
) error {
	apiKey, _, err := GetAPIKeyAndGroupID(meta.Channel.Key)
	if err != nil {
		return err
	}

	if meta.Mode != mode.Anthropic {
		req.Header.Set("Authorization", "Bearer "+apiKey)
		return nil
	}

	req.Header.Set(anthropic.AnthropicTokenHeader, apiKey)

	anthropicVersion := anthropic.AnthropicVersion
	if c != nil && c.Request != nil {
		if v := c.Request.Header.Get("Anthropic-Version"); v != "" {
			anthropicVersion = v
		}

		if rawBetas := anthropicBetaHeader(c.Request.Header); rawBetas != "" {
			req.Header.Set(anthropic.AnthropicBeta, rawBetas)
		}
	}

	req.Header.Set("Anthropic-Version", anthropicVersion)

	return nil
}

func (a *Adaptor) GetRequestURL(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
) (adaptor.RequestURL, error) {
	switch meta.Mode {
	case mode.ChatCompletions, mode.Gemini:
		cfg, err := a.loadConfig(meta)
		if err != nil {
			return adaptor.RequestURL{}, err
		}

		path := "/text/chatcompletion_v2"

		useChat := isM4(meta)
		if cfg.UseChatCompletionsPath != nil {
			useChat = *cfg.UseChatCompletionsPath
		}

		if useChat {
			path = "/chat/completions"
		}

		url, err := url.JoinPath(meta.Channel.BaseURL, path)
		if err != nil {
			return adaptor.RequestURL{}, err
		}

		return adaptor.RequestURL{
			Method: http.MethodPost,
			URL:    url,
		}, nil
	case mode.Anthropic:
		targetBaseURL, err := resolveAnthropicBaseURL(meta.Channel.BaseURL)
		if err != nil {
			return adaptor.RequestURL{}, err
		}

		targetURL, err := url.JoinPath(targetBaseURL, "/messages")
		if err != nil {
			return adaptor.RequestURL{}, err
		}

		targetURL, err = appendBetaQuery(targetURL, c)
		if err != nil {
			return adaptor.RequestURL{}, err
		}

		return adaptor.RequestURL{
			Method: http.MethodPost,
			URL:    targetURL,
		}, nil
	case mode.Embeddings:
		_, groupID, err := GetAPIKeyAndGroupID(meta.Channel.Key)
		if err != nil {
			return adaptor.RequestURL{}, err
		}

		url, err := url.JoinPath(meta.Channel.BaseURL, "/embeddings")
		if err != nil {
			return adaptor.RequestURL{}, err
		}

		url, err = appendGroupID(url, groupID)
		if err != nil {
			return adaptor.RequestURL{}, err
		}

		return adaptor.RequestURL{
			Method: http.MethodPost,
			URL:    url,
		}, nil
	case mode.AudioSpeech:
		_, groupID, err := GetAPIKeyAndGroupID(meta.Channel.Key)
		if err != nil {
			return adaptor.RequestURL{}, err
		}

		url, err := url.JoinPath(meta.Channel.BaseURL, "/t2a_v2")
		if err != nil {
			return adaptor.RequestURL{}, err
		}

		url, err = appendGroupID(url, groupID)
		if err != nil {
			return adaptor.RequestURL{}, err
		}

		return adaptor.RequestURL{
			Method: http.MethodPost,
			URL:    url,
		}, nil
	default:
		return a.Adaptor.GetRequestURL(meta, store, c)
	}
}

func (a *Adaptor) ConvertRequest(
	meta *meta.Meta,
	store adaptor.Store,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	switch meta.Mode {
	case mode.ChatCompletions:
		if !isM4(meta) {
			return openai.ConvertChatCompletionsRequest(meta, req, true)
		}

		return openai.ConvertChatCompletionsRequest(
			meta,
			req,
			true,
			func(node *ast.Node) (bool, error) {
				return patchM4Node(meta, node)
			},
		)
	case mode.Gemini:
		if !isM4(meta) {
			return openai.ConvertGeminiRequest(meta, req)
		}

		opts := openai.ChatConversionOptions{PreserveEffort: true, PreserveThinking: true}

		return opts.ConvertGeminiRequest(
			meta,
			req,
			func(chat *relaymodel.GeneralOpenAIRequest) error {
				return patchM4GeminiRequest(meta, chat)
			},
		)
	case mode.Anthropic:
		if !isM4(meta) {
			return anthropic.ConvertRequest(meta, req)
		}

		opts := anthropic.MessagesOptions{DefaultMaxTokens: 128_000}

		return opts.ConvertRequest(meta, req, func(node *ast.Node) error {
			_, err := patchM4Node(meta, node)

			return err
		})
	case mode.AudioSpeech:
		return ConvertTTSRequest(meta, req)
	default:
		return a.Adaptor.ConvertRequest(meta, store, req)
	}
}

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

func patchM4Node(mt *meta.Meta, node *ast.Node) (bool, error) {
	if isUSHosting(mt) {
		format, _ := node.Get("response_format").Get("type").String()
		choice := node.Get("tool_choice")

		kind, _ := choice.String()
		if choice.Exists() && choice.TypeSafe() == ast.V_OBJECT {
			kind, _ = choice.Get("type").String()
		}

		if (format != "" && format != "text") || (choice.Exists() && kind != "auto") ||
			node.Get("parallel_tool_calls").Exists() ||
			choice.Get("disable_parallel_tool_use").Exists() ||
			node.Get("output_config").Get("format").Exists() {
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

func (a *Adaptor) DoResponse(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	switch meta.Mode {
	case mode.Anthropic:
		if utils.IsStreamResponse(resp) {
			return anthropic.StreamHandler(meta, c, resp)
		}
		return anthropic.Handler(meta, c, resp)
	case mode.AudioSpeech:
		return TTSHandler(meta, c, resp)
	default:
		if !utils.IsStreamResponse(resp) {
			if err := TryErrorHandler(meta, resp); err != nil {
				return adaptor.DoResponseResult{}, err
			}
		}

		if isM4(meta) && (meta.Mode == mode.ChatCompletions || meta.Mode == mode.Gemini) {
			opts := openai.DoResponseOptions{ChatCompletionsOnly: true, PreserveThinking: true}

			return openai.DoResponse(meta, store, c, resp, opts)
		}

		return a.Adaptor.DoResponse(meta, store, c, resp)
	}
}

func (a *Adaptor) GetBalance(_ *model.Channel) (float64, error) {
	return 0, adaptor.ErrGetBalanceNotImplemented
}

func resolveAnthropicBaseURL(rawBaseURL string) (string, error) {
	if rawBaseURL == "" {
		rawBaseURL = baseURL
	}

	parsedURL, err := url.Parse(rawBaseURL)
	if err != nil {
		return "", err
	}

	if strings.TrimRight(rawBaseURL, "/") == legacyBaseURL ||
		strings.EqualFold(parsedURL.Host, "api.minimax.chat") {
		parsedURL.Scheme = "https"
		parsedURL.Host = "api.minimaxi.com"
	}

	trimmedPath := strings.TrimRight(parsedURL.Path, "/")

	switch {
	case trimmedPath == "":
		parsedURL.Path = "/anthropic/v1"
	case strings.HasSuffix(trimmedPath, "/anthropic/v1"):
		parsedURL.Path = trimmedPath
	case strings.HasSuffix(trimmedPath, "/anthropic"):
		parsedURL.Path = trimmedPath + "/v1"
	case strings.HasSuffix(trimmedPath, "/v1"):
		parsedURL.Path = strings.TrimSuffix(trimmedPath, "/v1") + "/anthropic/v1"
	default:
		parsedURL.Path = trimmedPath + "/anthropic/v1"
	}

	parsedURL.RawPath = ""
	parsedURL.RawQuery = ""
	parsedURL.Fragment = ""

	return parsedURL.String(), nil
}

func anthropicBetaHeader(header http.Header) string {
	return strings.Join(header.Values(anthropic.AnthropicBeta), ",")
}

func appendBetaQuery(rawURL string, c *gin.Context) (string, error) {
	if c == nil || c.Request == nil {
		return rawURL, nil
	}

	beta := c.Query("beta")
	if beta == "" {
		return rawURL, nil
	}

	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}

	queryValues := parsedURL.Query()
	queryValues.Set("beta", beta)
	parsedURL.RawQuery = queryValues.Encode()

	return parsedURL.String(), nil
}

func appendGroupID(rawURL, groupID string) (string, error) {
	if groupID == "" {
		return rawURL, nil
	}

	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}

	queryValues := parsedURL.Query()
	queryValues.Set("GroupId", groupID)
	parsedURL.RawQuery = queryValues.Encode()

	return parsedURL.String(), nil
}
