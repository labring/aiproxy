package ali

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/utils"
)

func aliModelMatches(meta *meta.Meta, match func(string) bool) bool {
	if meta == nil {
		return false
	}
	return utils.FirstMatchingModelName(match, meta.OriginModel, meta.ActualModel) != ""
}

func isAliQwen3Model(meta *meta.Meta) bool {
	return aliModelMatches(meta, func(modelName string) bool {
		return strings.HasPrefix(strings.ToLower(modelName), "qwen3-")
	})
}

func isAliQwqModel(meta *meta.Meta) bool {
	return aliModelMatches(meta, func(modelName string) bool {
		return strings.HasPrefix(strings.ToLower(modelName), "qwq-")
	})
}

// qwen3 enable_thinking must be set to false for non-streaming calls
func patchQwen3EnableThinking(node *ast.Node) (bool, error) {
	streamNode := node.Get("stream")
	isStreaming := false

	if streamNode.Exists() {
		streamBool, err := streamNode.Bool()
		if err != nil {
			return false, errors.New("stream is not a boolean")
		}

		isStreaming = streamBool
	}

	// Set enable_thinking to false for non-streaming requests
	if !isStreaming {
		if _, err := node.Set("enable_thinking", ast.NewBool(false)); err != nil {
			return false, err
		}

		return true, nil
	}

	return false, nil
}

// qwq only support stream mode
func patchQwqOnlySupportStream(node *ast.Node) (bool, error) {
	if streaming, err := node.Get("stream").Bool(); err == nil && streaming {
		return false, nil
	}

	if _, err := node.Set("stream", ast.NewBool(true)); err != nil {
		return false, err
	}

	return true, nil
}

// https://help.aliyun.com/zh/model-studio/deep-thinking
func patchReasoningFromNode(meta *meta.Meta, node *ast.Node) (bool, error) {
	reasoning, err := utils.ParseOpenAIReasoningFromNode(node)
	if err != nil {
		return false, err
	}

	return utils.ApplyReasoningToAliNode(meta.OriginModel, meta.ActualModel, node, reasoning)
}

func ConvertCompletionsRequest(
	meta *meta.Meta,
	store adaptor.Store,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	callbacks := []func(node *ast.Node) (bool, error){
		func(node *ast.Node) (bool, error) {
			meta.Set(metaAliChatRequestFlags, int(aliChatRequestFlagsOf(node)))

			return patchReasoningFromNode(meta, node)
		},
	}
	if isAliQwen3Model(meta) {
		callbacks = append(callbacks, patchQwen3EnableThinking)
	}

	if isAliQwqModel(meta) {
		callbacks = append(callbacks, patchQwqOnlySupportStream)
	}

	return openai.ConvertCompletionsRequest(meta, req, callbacks...)
}

func ConvertChatCompletionsRequest(
	meta *meta.Meta,
	store adaptor.Store,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	callbacks := []func(node *ast.Node) (bool, error){
		func(node *ast.Node) (bool, error) {
			meta.Set(metaAliChatRequestFlags, int(aliChatRequestFlagsOf(node)))

			return patchReasoningFromNode(meta, node)
		},
	}
	if isAliQwen3Model(meta) {
		callbacks = append(callbacks, patchQwen3EnableThinking)
	}

	if isAliQwqModel(meta) {
		callbacks = append(callbacks, patchQwqOnlySupportStream)
	}

	return openai.ConvertChatCompletionsRequest(meta, req, false, callbacks...)
}

func ConvertGeminiRequest(
	meta *meta.Meta,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	hooks := []openai.OpenAIRequestHook{
		func(openAIReq *relaymodel.GeneralOpenAIRequest) error {
			reasoning := utils.ParseOpenAIReasoning(openAIReq)
			utils.ApplyReasoningToAliRequest(
				meta.OriginModel,
				meta.ActualModel,
				openAIReq,
				reasoning,
			)

			return nil
		},
	}

	if isAliQwen3Model(meta) {
		hooks = append(hooks, func(openAIReq *relaymodel.GeneralOpenAIRequest) error {
			if !openAIReq.Stream {
				enableThinking := false
				openAIReq.EnableThinking = &enableThinking
				openAIReq.ThinkingBudget = nil
			}

			return nil
		})
	}

	if isAliQwqModel(meta) {
		hooks = append(hooks, func(openAIReq *relaymodel.GeneralOpenAIRequest) error {
			openAIReq.Stream = true
			return nil
		})
	}

	return openai.ConvertGeminiRequest(meta, req, hooks...)
}

const metaAliChatRequestFlags = "ali_chat_request_flags"

// aliChatRequestFlags carries what ChatHandler needs to know about the body
// of the request. The body of the request is decoded once, by the conversion
// of the request; ChatHandler used to decode it a second time on the response
// path only to read these.
type aliChatRequestFlags uint8

const (
	aliChatRequestFlagEnableSearch aliChatRequestFlags = 1 << iota
	aliChatRequestFlagInputMedia
	aliChatRequestFlagInputVideo
	aliChatRequestFlagOutputAudio

	maxAliChatRequestFlag = aliChatRequestFlagOutputAudio
)

func (f aliChatRequestFlags) enableSearch() bool { return f&aliChatRequestFlagEnableSearch != 0 }

func (f aliChatRequestFlags) usageContext() coremodel.UsageContext {
	var usageContext coremodel.UsageContext

	if f&aliChatRequestFlagInputMedia != 0 {
		usageContext.InputMedia = new(bool)
		*usageContext.InputMedia = true
	}

	if f&aliChatRequestFlagInputVideo != 0 {
		usageContext.InputVideo = new(bool)
		*usageContext.InputVideo = true
	}

	if f&aliChatRequestFlagOutputAudio != 0 {
		usageContext.OutputAudio = new(bool)
		*usageContext.OutputAudio = true
	}

	return usageContext
}

func aliChatRequestFlagsOf(node *ast.Node) aliChatRequestFlags {
	var flags aliChatRequestFlags

	if enableSearch, _ := node.Get("enable_search").Bool(); enableSearch {
		flags |= aliChatRequestFlagEnableSearch
	}

	if aliChatRequestHasInputMedia(node) {
		flags |= aliChatRequestFlagInputMedia
	}

	if aliChatRequestHasInputVideo(node) {
		flags |= aliChatRequestFlagInputVideo
	}

	if aliChatRequestWantsOutputAudio(node) {
		flags |= aliChatRequestFlagOutputAudio
	}

	return flags
}

func ChatHandler(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	result, e := openai.DoResponse(meta, store, c, resp, openai.DoResponseOptions{
		ChatNodePreHandler: patchQwenCacheCreationUsage,
	})
	if e != nil {
		return adaptor.DoResponseResult{}, e
	}

	// The flags were stored by the conversion of the request, always within
	// the range of the type.
	stored := meta.GetInt(metaAliChatRequestFlags)

	var flags aliChatRequestFlags
	if stored >= 0 && stored <= int(maxAliChatRequestFlag) {
		flags = aliChatRequestFlags(stored)
	}

	if flags.enableSearch() {
		result.Usage.WebSearchCount++
	}

	result.UsageContext = aliChatUsageContextWithDefaults(
		aliChatUsageContext(result.Usage).
			WithFallback(flags.usageContext()).
			WithFallback(result.UsageContext),
	)

	return result, nil
}

// patchQwenCacheCreationUsage mirrors Model Studio's cache write alias
// (usage.prompt_tokens_details.cache_creation_input_tokens) into the canonical
// cache_write_tokens so the forwarded response and usage accounting carry one
// name. An explicitly supplied canonical count, including zero, wins.
func patchQwenCacheCreationUsage(_ *meta.Meta, node *ast.Node) (bool, error) {
	details := node.Get("usage").Get("prompt_tokens_details")
	if !details.Exists() {
		return false, nil
	}

	cacheWrite := details.Get("cache_write_tokens")
	if cacheWrite.Exists() && cacheWrite.TypeSafe() != ast.V_NULL {
		return false, nil
	}

	creation, err := details.Get("cache_creation_input_tokens").StrictInt64()
	if err != nil || creation < 0 {
		return false, nil
	}

	_, err = details.Set("cache_write_tokens", ast.NewNumber(strconv.FormatInt(creation, 10)))

	return err == nil, err
}

func aliChatUsageContext(usage coremodel.Usage) coremodel.UsageContext {
	usageContext := coremodel.UsageContext{}

	if usage.ImageInputTokens > 0 || usage.AudioInputTokens > 0 || usage.VideoInputTokens > 0 {
		usageContext.InputMedia = new(bool)
		*usageContext.InputMedia = true
	}

	if usage.VideoInputTokens > 0 {
		usageContext.InputVideo = new(bool)
		*usageContext.InputVideo = true
	}

	if usage.AudioOutputTokens > 0 {
		usageContext.OutputAudio = new(bool)
		*usageContext.OutputAudio = true
	}

	return usageContext
}

func aliChatRequestUsageContext(node *ast.Node) coremodel.UsageContext {
	usageContext := coremodel.UsageContext{}

	if aliChatRequestHasInputMedia(node) {
		usageContext.InputMedia = new(bool)
		*usageContext.InputMedia = true
	}

	if aliChatRequestHasInputVideo(node) {
		usageContext.InputVideo = new(bool)
		*usageContext.InputVideo = true
	}

	if aliChatRequestWantsOutputAudio(node) {
		usageContext.OutputAudio = new(bool)
		*usageContext.OutputAudio = true
	}

	return usageContext
}

func aliChatUsageContextWithDefaults(usageContext coremodel.UsageContext) coremodel.UsageContext {
	if usageContext.InputMedia == nil {
		usageContext.InputMedia = new(bool)
	}

	if usageContext.OutputAudio == nil {
		usageContext.OutputAudio = new(bool)
	}

	return usageContext
}

func aliChatRequestHasInputMedia(node *ast.Node) bool {
	return aliChatRequestContentMatches(node, func(content *ast.Node) bool {
		return aliChatContentHasField(content, "image_url") ||
			aliChatContentHasField(content, "input_audio") ||
			aliChatContentHasField(content, "audio") ||
			aliChatContentHasField(content, "video") ||
			aliChatContentHasField(content, "video_url") ||
			aliChatContentTypeContains(content, "image") ||
			aliChatContentTypeContains(content, "audio") ||
			aliChatContentTypeContains(content, "video")
	})
}

func aliChatRequestHasInputVideo(node *ast.Node) bool {
	return aliChatRequestContentMatches(node, func(content *ast.Node) bool {
		return aliChatContentHasField(content, "video") ||
			aliChatContentHasField(content, "video_url") ||
			aliChatContentTypeContains(content, "video")
	})
}

func aliChatRequestWantsOutputAudio(node *ast.Node) bool {
	modalities := node.Get("modalities")
	if modalities.Exists() && modalities.TypeSafe() == ast.V_ARRAY {
		hasAudio := false
		_ = modalities.ForEach(func(_ ast.Sequence, item *ast.Node) bool {
			value, err := item.String()
			if err == nil && strings.EqualFold(value, "audio") {
				hasAudio = true
				return false
			}

			return true
		})

		if hasAudio {
			return true
		}
	}

	return node.Get("audio").Exists()
}

func aliChatRequestContentMatches(node *ast.Node, match func(*ast.Node) bool) bool {
	messages := node.Get("messages")
	if !messages.Exists() || messages.TypeSafe() != ast.V_ARRAY {
		return false
	}

	matched := false
	_ = messages.ForEach(func(_ ast.Sequence, message *ast.Node) bool {
		content := message.Get("content")
		if !content.Exists() {
			return true
		}

		if content.TypeSafe() == ast.V_ARRAY {
			_ = content.ForEach(func(_ ast.Sequence, item *ast.Node) bool {
				if match(item) {
					matched = true
					return false
				}

				return true
			})

			return !matched
		}

		if match(content) {
			matched = true
			return false
		}

		return true
	})

	return matched
}

func aliChatContentHasField(content *ast.Node, field string) bool {
	return content.TypeSafe() == ast.V_OBJECT && content.Get(field).Exists()
}

func aliChatContentTypeContains(content *ast.Node, pattern string) bool {
	if content.TypeSafe() != ast.V_OBJECT {
		return false
	}

	contentType, err := content.Get("type").String()
	if err != nil {
		return false
	}

	return strings.Contains(strings.ToLower(contentType), pattern)
}
