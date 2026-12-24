package anthropic

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/registry"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/utils"
)

type Adaptor struct {
	configCache utils.ChannelConfigCache[Config]
}

func init() {
	registry.Register(model.ChannelTypeAnthropic, &Adaptor{})
}

const baseURL = "https://api.anthropic.com/v1"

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
	u := meta.Channel.BaseURL

	pu, err := url.Parse(u)
	if err != nil {
		return adaptor.RequestURL{}, err
	}

	result := pu.JoinPath("/messages")

	beta := c.Query("beta")

	querys := url.Values{}
	if beta != "" {
		querys.Add("beta", beta)
	}

	result.RawQuery = querys.Encode()

	return adaptor.RequestURL{
		Method: http.MethodPost,
		URL:    result.String(),
	}, nil
}

const (
	AnthropicVersion = "2023-06-01"
	//nolint:gosec
	AnthropicTokenHeader = "X-Api-Key"
	AnthropicBeta        = "Anthropic-Beta"
)

func ModelDefaultMaxTokens(model string) int {
	switch {
	case strings.Contains(model, "opus-5-6"), strings.Contains(model, "sonnet-5-6"):
		return 64000
	case strings.Contains(model, "opus-4-5"):
		return 64000
	case strings.Contains(model, "sonnet-4-5"):
		return 64000
	case strings.Contains(model, "4-1"):
		return 204800
	case strings.Contains(model, "sonnet-4-"):
		return 64000
	case strings.Contains(model, "opus-4-"):
		return 32768
	case strings.Contains(model, "3-7"):
		return 131072
	default:
		return 4096
	}
}

func FixBetasStringWithModel(model, betas string, deleteFunc ...func(e string) bool) string {
	return strings.Join(FixBetasWithModel(model, strings.Split(betas, ","), deleteFunc...), ",")
}

func modelBetaSupported(model, beta string) bool {
	switch beta {
	case "computer-use-2025-01-24":
		return strings.Contains(model, "3-7-sonnet")
	case "token-efficient-tools-2025-02-19":
		return strings.Contains(model, "3-7-sonnet") ||
			strings.Contains(model, "4-") ||
			strings.Contains(model, "-4")
	case "interleaved-thinking-2025-05-14":
		return strings.Contains(model, "4-") ||
			strings.Contains(model, "-4")
	case "output-128k-2025-02-19":
		return strings.Contains(model, "3-7-sonnet")
	case "dev-full-thinking-2025-05-14":
		return strings.Contains(model, "4-") ||
			strings.Contains(model, "-4")
	case "context-1m-2025-08-07":
		return (strings.Contains(model, "4-") ||
			strings.Contains(model, "-4")) &&
			strings.Contains(model, "sonnet")
	case "context-management-2025-06-27":
		return strings.Contains(model, "4-5") ||
			strings.Contains(model, "-4-5")
	default:
		return true
	}
}

func FixBetasWithModel(model string, betas []string, deleteFunc ...func(e string) bool) []string {
	return slices.DeleteFunc(betas, func(beta string) bool {
		for _, v := range deleteFunc {
			if v != nil && v(beta) {
				return true
			}
		}

		return !modelBetaSupported(model, beta)
	})
}

func (a *Adaptor) SetupRequestHeader(
	meta *meta.Meta,
	_ adaptor.Store,
	c *gin.Context,
	req *http.Request,
) error {
	req.Header.Set(AnthropicTokenHeader, meta.Channel.Key)

	anthropicVersion := c.Request.Header.Get("Anthropic-Version")
	if anthropicVersion == "" {
		anthropicVersion = AnthropicVersion
	}

	req.Header.Set("Anthropic-Version", anthropicVersion)

	rawBetas := c.Request.Header.Get(AnthropicBeta)

	if rawBetas != "" {
		req.Header.Set(
			AnthropicBeta,
			FixBetasStringWithModel(ResolveModelName(meta.OriginModel, meta.ActualModel), rawBetas),
		)
	}

	return nil
}

func (a *Adaptor) ConvertRequest(
	meta *meta.Meta,
	_ adaptor.Store,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	cfg, err := a.loadConfig(meta)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	switch meta.Mode {
	case mode.ChatCompletions:
		data, err := openAIConvertRequest(meta, req, cfg)
		if err != nil {
			return adaptor.ConvertResult{}, err
		}

		data2, err := sonic.Marshal(data)
		if err != nil {
			return adaptor.ConvertResult{}, err
		}

		return adaptor.ConvertResult{
			Header: http.Header{
				"Content-Type":   {"application/json"},
				"Content-Length": {strconv.Itoa(len(data2))},
			},
			Body: bytes.NewReader(data2),
		}, nil
	case mode.Anthropic:
		return convertRequest(meta, req, cfg)
	case mode.Gemini:
		return ConvertGeminiRequest(meta, req)
	default:
		return adaptor.ConvertResult{}, fmt.Errorf("unsupported mode: %s", meta.Mode)
	}
}

func (a *Adaptor) DoRequest(
	meta *meta.Meta,
	_ adaptor.Store,
	_ *gin.Context,
	req *http.Request,
) (*http.Response, error) {
	return utils.DoRequestWithMeta(req, meta)
}

func (a *Adaptor) DoResponse(
	meta *meta.Meta,
	_ adaptor.Store,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	switch meta.Mode {
	case mode.ChatCompletions:
		if utils.IsStreamResponse(resp) {
			return OpenAIStreamHandler(meta, c, resp)
		}
		return OpenAIHandler(meta, c, resp)
	case mode.Anthropic:
		if utils.IsStreamResponse(resp) {
			return StreamHandler(meta, c, resp)
		}
		return Handler(meta, c, resp)
	case mode.Gemini:
		if utils.IsStreamResponse(resp) {
			return GeminiStreamHandler(meta, c, resp)
		}
		return GeminiHandler(meta, c, resp)
	default:
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIErrorWithMessage(
			fmt.Sprintf("unsupported mode: %s", meta.Mode),
			"unsupported_mode",
			http.StatusBadRequest,
		)
	}
}

func (a *Adaptor) Metadata() adaptor.Metadata {
	return adaptor.Metadata{
		Readme: "Support native Endpoint: /v1/messages",
		Models: ModelList,
		ConfigSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"disable_context_management": map[string]any{
					"type":        "boolean",
					"title":       "Disable Context Management",
					"description": "Remove the entire context_management field before sending the request upstream.",
				},
				"supported_context_management_edits_type": map[string]any{
					"type":        "array",
					"title":       "Supported Context Management Edit Types",
					"description": "Only keep the listed context management edit types. Leave empty to keep all edit types.",
					"items": map[string]any{
						"type": "string",
					},
				},
				"remove_tools_examples": map[string]any{
					"type":        "boolean",
					"title":       "Remove Tool Examples",
					"description": "Strip tool input_examples from the request body before relay.",
				},
				"remove_tools_custom_defer_loading": map[string]any{
					"type":        "boolean",
					"title":       "Remove Tool Defer Loading",
					"description": "Strip tool defer_loading from the request body before relay.",
				},
				"disable_auto_image_url_to_base64": map[string]any{
					"type":        "boolean",
					"title":       "Disable Auto Image URL To Base64",
					"description": "Keep image URLs unchanged instead of downloading and converting them to base64.",
				},
			},
		},
	}
}
