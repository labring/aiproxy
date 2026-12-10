package mistral

import (
	"bytes"
	"io"
	"net/http"
	"strconv"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/adaptor/registry"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
)

type Adaptor struct {
	openai.Adaptor
}

func init() {
	registry.Register(model.ChannelTypeMistral, &Adaptor{})
}

const baseURL = "https://api.mistral.ai/v1"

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

		if useResponses {
			return openai.ConvertChatCompletionToResponsesRequest(meta, req)
		}

		return openai.ConvertChatCompletionsRequest(
			meta,
			req,
			false,
			openai.PatchOpenAIReasoningEffort(meta),
			normalizeChatRequestNode,
		)
	case mode.Gemini:
		result, err := openai.ConvertGeminiRequest(meta, req)
		if err != nil {
			return adaptor.ConvertResult{}, err
		}

		return normalizeConvertResult(result)
	default:
		return a.Adaptor.ConvertRequest(meta, store, req)
	}
}

// normalizeConvertResult applies normalizeChatRequestNode to an already
// converted OpenAI-format body, e.g. the one built from a Gemini request.
func normalizeConvertResult(result adaptor.ConvertResult) (adaptor.ConvertResult, error) {
	data, err := io.ReadAll(result.Body)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	node, err := sonic.Get(data)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	changed, err := normalizeChatRequestNode(&node)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	if changed {
		data, err = node.MarshalJSON()
		if err != nil {
			return adaptor.ConvertResult{}, err
		}

		result.Header.Set("Content-Length", strconv.Itoa(len(data)))
	}

	result.Body = bytes.NewReader(data)

	return result, nil
}

// Mistral enforces strict API parameter validation on /v1/chat/completions and
// rejects OpenAI's max_completion_tokens and seed fields with HTTP 422.
func normalizeChatRequestNode(node *ast.Node) (bool, error) {
	changed := false

	if maxCompletionTokens := node.Get("max_completion_tokens"); maxCompletionTokens.Exists() {
		if !node.Get("max_tokens").Exists() && maxCompletionTokens.TypeSafe() != ast.V_NULL {
			if _, err := node.Set("max_tokens", *maxCompletionTokens); err != nil {
				return false, err
			}
		}

		if _, err := node.Unset("max_completion_tokens"); err != nil {
			return false, err
		}

		changed = true
	}

	if seed := node.Get("seed"); seed.Exists() {
		if !node.Get("random_seed").Exists() && seed.TypeSafe() != ast.V_NULL {
			if _, err := node.Set("random_seed", *seed); err != nil {
				return false, err
			}
		}

		if _, err := node.Unset("seed"); err != nil {
			return false, err
		}

		changed = true
	}

	return changed, nil
}

func (a *Adaptor) Metadata() adaptor.Metadata {
	return adaptor.Metadata{
		Readme:       "Mistral API\nOpenAI-compatible endpoint\nSupports Gemini-compatible request conversion",
		ConfigSchema: openai.ConfigSchema(),
		Models:       ModelList,
	}
}
