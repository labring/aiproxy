package antling

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/image"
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
	if actual == ling33Flash {
		return true
	}

	origin := mt.OriginModel[strings.LastIndexByte(mt.OriginModel, '/')+1:]
	if origin != ling33Flash {
		return false
	}

	// An upstream deployment alias can hide the model, but a known destination wins.
	for _, preset := range ModelList {
		if actual == preset.Model {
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
			return convertMessages(meta, req)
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
			return openai.ConvertGeminiRequest(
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

func convertMessages(meta *meta.Meta, req *http.Request) (adaptor.ConvertResult, error) {
	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	// The shared converter inserts Claude's fallback before running callbacks.
	if limit := node.Get("max_tokens"); !limit.Exists() || limit.TypeSafe() == ast.V_NULL {
		if _, err := node.SetAny("max_tokens", ling33MaxTokens); err != nil {
			return adaptor.ConvertResult{}, err
		}
	}

	opts := anthropic.MessagesOptions{
		RequireBase64Images:    true,
		PreserveSamplingParams: true,
	}

	body, err := anthropic.ConvertRequestBodyWithOptions(meta, req.Context(), &node, opts)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return adaptor.ConvertResult{
		Header: http.Header{
			"Content-Type":   {"application/json"},
			"Content-Length": {strconv.Itoa(len(body))},
		},
		Body: bytes.NewReader(body),
	}, nil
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

	messages := node.Get("messages")
	if messages == nil || messages.TypeSafe() != ast.V_ARRAY {
		return changed, nil
	}

	for i := 0; messages.Index(i).Exists(); i++ {
		parts := messages.Index(i).Get("content")
		if parts == nil || parts.TypeSafe() != ast.V_ARRAY {
			continue
		}

		for j := 0; parts.Index(j).Exists(); j++ {
			part := parts.Index(j)
			if kind, _ := part.Get("type").String(); kind != relaymodel.ContentTypeImageURL {
				continue
			}

			patched, err := patchImage(ctx, part.Get("image_url"))
			if err != nil {
				return false, err
			}

			changed = changed || patched
		}
	}

	return changed, nil
}

func patchImage(ctx context.Context, img *ast.Node) (bool, error) {
	raw, err := img.Get("url").String()
	if err != nil {
		return false, fmt.Errorf("invalid image_url.url: %w", err)
	}

	data, err := imageDataURL(ctx, raw)
	if err != nil {
		return false, err
	}

	removed, err := img.Unset("detail")
	if err != nil || data == raw {
		return removed, err
	}

	return img.Set("url", ast.NewString(data))
}

func patchGemini(ctx context.Context, chat *relaymodel.GeneralOpenAIRequest) error {
	utils.ApplyReasoningToDeepSeekRequest(chat, utils.ParseOpenAIReasoning(chat))

	for _, msg := range chat.Messages {
		parts, _ := msg.Content.([]relaymodel.MessageContent)
		for _, part := range parts {
			if part.ImageURL == nil {
				continue
			}

			data, err := imageDataURL(ctx, part.ImageURL.URL)
			if err != nil {
				return err
			}

			part.ImageURL.URL = data
		}
	}

	return nil
}

func imageDataURL(ctx context.Context, raw string) (string, error) {
	if strings.HasPrefix(raw, "data:") {
		return raw, nil
	}

	mime, data, err := image.GetImageFromURL(ctx, raw)
	if err != nil {
		return "", fmt.Errorf("convert Ant Ling image to base64: %w", err)
	}

	return "data:" + mime + ";base64," + data, nil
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
