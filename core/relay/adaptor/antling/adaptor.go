package antling

import (
	"context"
	"fmt"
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

var _ adaptor.Adaptor = (*Adaptor)(nil)

type Adaptor struct {
	openai.Adaptor
}

func init() {
	registry.Register(model.ChannelTypeAntLing, &Adaptor{})
}

const (
	baseURL               = "https://api.ant-ling.com"
	chatCompletionsPath   = "/v1/chat/completions"
	anthropicMessagesPath = "/anthropic/v1/messages"
)

func (a *Adaptor) DefaultBaseURL() string {
	return baseURL
}

func (a *Adaptor) SupportMode(mt *meta.Meta) bool {
	m := adaptor.ModeFromMeta(mt)

	return m == mode.ChatCompletions ||
		m == mode.Anthropic ||
		m == mode.Gemini
}

func (a *Adaptor) GetRequestURL(
	meta *meta.Meta,
	_ adaptor.Store,
	c *gin.Context,
) (adaptor.RequestURL, error) {
	rawURL := meta.Channel.BaseURL
	if rawURL == "" {
		rawURL = baseURL
	}

	target, err := url.Parse(rawURL)
	if err != nil {
		return adaptor.RequestURL{}, err
	}

	// Both API styles may be configured with their SDK base path.
	prefix := strings.TrimRight(target.Path, "/")
	prefix = strings.TrimSuffix(prefix, "/v1")
	target.Path = strings.TrimSuffix(prefix, "/anthropic")
	target.RawPath = ""

	legacy := strings.EqualFold(target.Hostname(), "api.tbox.cn")
	if legacy && target.Path == "/api/llm" {
		target.Path = "/api"
	}

	switch meta.Mode {
	case mode.ChatCompletions, mode.Gemini:
		if legacy && target.Path == "/api" {
			target = target.JoinPath("llm")
		}

		target = target.JoinPath(chatCompletionsPath)
	case mode.Anthropic:
		target = target.JoinPath(anthropicMessagesPath)
		if c != nil && c.Request != nil {
			if beta := c.Query("beta"); beta != "" {
				q := target.Query()
				q.Set("beta", beta)
				target.RawQuery = q.Encode()
			}
		}
	default:
		return adaptor.RequestURL{}, fmt.Errorf("unsupported mode: %s", meta.Mode)
	}

	return adaptor.RequestURL{Method: http.MethodPost, URL: target.String()}, nil
}

func (a *Adaptor) SetupRequestHeader(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	req *http.Request,
) error {
	if meta.Mode != mode.Anthropic {
		return a.Adaptor.SetupRequestHeader(meta, store, c, req)
	}

	req.Header.Del("Authorization")
	req.Header.Set(anthropic.AnthropicTokenHeader, meta.Channel.Key)

	version := anthropic.AnthropicVersion
	if c != nil && c.Request != nil {
		if v := c.Request.Header.Get("Anthropic-Version"); v != "" {
			version = v
		}

		if betas := c.Request.Header.Values(anthropic.AnthropicBeta); len(betas) > 0 {
			req.Header.Set(anthropic.AnthropicBeta, strings.Join(betas, ","))
		}
	}

	req.Header.Set("Anthropic-Version", version)

	return nil
}

func isLing33Flash(mt *meta.Meta) bool {
	actual := mt.ActualModel[strings.LastIndexByte(mt.ActualModel, '/')+1:]
	if strings.EqualFold(actual, ling33Flash) {
		return true
	}

	origin := mt.OriginModel[strings.LastIndexByte(mt.OriginModel, '/')+1:]
	if !strings.EqualFold(origin, ling33Flash) {
		return false
	}

	// An upstream deployment alias can hide the model, but a known destination wins.
	switch strings.ToLower(actual) {
	case "ling-3.2-flash", "ling-3.2-air", "ling-3.1-flash",
		"ling-3.0-flash", "ling-3.0-flash-vl", "ling-3.0-tiny":
		return false
	}

	for _, preset := range ModelList {
		if strings.EqualFold(actual, preset.Model) {
			return false
		}
	}

	return true
}

func (a *Adaptor) ConvertRequest(
	meta *meta.Meta,
	store adaptor.Store,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	if isLing33Flash(meta) {
		switch meta.Mode {
		case mode.Anthropic:
			opts := anthropic.MessagesOptions{
				DefaultMaxTokens:       ling33MaxTokens,
				RequireBase64Images:    true,
				PreserveSamplingParams: true,
			}

			return opts.ConvertRequest(meta, req, patchMessagesEffort)
		case mode.ChatCompletions:
			return openai.ConvertChatCompletionsRequest(
				meta,
				req,
				false,
				func(node *ast.Node) (bool, error) {
					return patchChat(req.Context(), node)
				},
			)
		case mode.Gemini:
			opts := openai.ChatConversionOptions{PreserveThinking: true}

			return opts.ConvertGeminiRequest(
				meta,
				req,
				func(chat *relaymodel.GeneralOpenAIRequest) error {
					return patchGemini(req.Context(), chat)
				},
			)
		}
	}

	if meta.Mode == mode.Anthropic {
		return anthropic.ConvertRequest(meta, req)
	}

	return a.Adaptor.ConvertRequest(meta, store, req)
}

func patchMessagesEffort(node *ast.Node) error {
	output := node.Get("output_config")

	effort := output.Get("effort")
	if !effort.Exists() {
		return nil
	}

	raw, _ := effort.String()
	_, _ = output.Unset("effort")

	if n, _ := output.Len(); n == 0 {
		_, _ = node.Unset("output_config")
	}

	if thinking := node.Get("thinking"); thinking.Exists() && thinking.TypeSafe() != ast.V_NULL {
		return nil
	}

	kind := relaymodel.ClaudeThinkingTypeEnabled
	switch relaymodel.NormalizeReasoningEffort(raw) {
	case "":
		return nil
	case relaymodel.ReasoningEffortNone:
		kind = relaymodel.ClaudeThinkingTypeDisabled
	}

	_, err := node.SetAny("thinking", relaymodel.ClaudeThinking{Type: kind})

	return err
}

func patchChat(ctx context.Context, node *ast.Node) (bool, error) {
	reasoning, err := utils.ParseOpenAIReasoningFromNode(node)
	if err != nil {
		return false, err
	}

	changed, err := utils.ApplyReasoningToDeepSeekNode(node, reasoning)
	if err != nil {
		return false, err
	}

	patched, err := openai.InlineChatImages(ctx, node, "")

	return changed || patched, err
}

func patchGemini(ctx context.Context, chat *relaymodel.GeneralOpenAIRequest) error {
	utils.ApplyReasoningToDeepSeekRequest(chat, utils.ParseOpenAIReasoning(chat))

	return openai.InlineRequestImages(ctx, chat, "")
}

func (a *Adaptor) DoResponse(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if meta.Mode == mode.Anthropic {
		if utils.IsStreamResponse(resp) {
			return anthropic.StreamHandler(meta, c, resp)
		}
		return anthropic.Handler(meta, c, resp)
	}

	if meta.Mode == mode.Gemini && isLing33Flash(meta) {
		opts := openai.DoResponseOptions{ChatCompletionsOnly: true, PreserveThinking: true}

		return openai.DoResponse(meta, store, c, resp, opts)
	}

	return a.Adaptor.DoResponse(meta, store, c, resp)
}

func (a *Adaptor) Metadata() adaptor.Metadata {
	return adaptor.Metadata{
		Readme: "Ant Ling (蚂蚁百灵) endpoint\n" +
			"OpenAI-compatible chat endpoint: " + chatCompletionsPath + "\n" +
			"Anthropic-compatible endpoint: " + anthropicMessagesPath + "\n" +
			"Supports Gemini-compatible request conversion via OpenAI chat endpoint",
		Models: ModelList,
	}
}
