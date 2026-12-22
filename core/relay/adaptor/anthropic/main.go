package anthropic

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/image"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
	"github.com/labring/aiproxy/core/relay/utils"
	log "github.com/sirupsen/logrus"
	"golang.org/x/sync/semaphore"
)

func autoImageURLToBase64Disabled(meta *meta.Meta, cfg Config) bool {
	if meta != nil {
		switch meta.Channel.Type {
		case model.ChannelTypeVertexAI, model.ChannelTypeAWS:
			return false
		}
	}

	return cfg.DisableAutoImageURLToBase64
}

func ConvertRequest(
	meta *meta.Meta,
	req *http.Request,
	callbacks ...func(node *ast.Node) error,
) (adaptor.ConvertResult, error) {
	cfg, err := loadConfig(meta)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return convertRequest(meta, req, cfg, callbacks...)
}

func convertRequest(
	meta *meta.Meta,
	req *http.Request,
	cfg Config,
	callbacks ...func(node *ast.Node) error,
) (adaptor.ConvertResult, error) {
	newBody, err := convertRequestToBytes(meta, req, cfg, callbacks...)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return adaptor.ConvertResult{
		Header: http.Header{
			"Content-Type":   {"application/json"},
			"Content-Length": {strconv.Itoa(len(newBody))},
		},
		Body: bytes.NewReader(newBody),
	}, nil
}

func RemoveToolsExamples(node *ast.Node) {
	toolsNode := node.Get("tools")
	if toolsNode != nil && toolsNode.Check() == nil {
		_ = toolsNode.ForEach(func(path ast.Sequence, toolNode *ast.Node) bool {
			_, _ = toolNode.Unset("input_examples")
			return true
		})
	}
}

func RemoveToolsCustomDeferLoading(node *ast.Node) {
	toolsNode := node.Get("tools")
	if toolsNode != nil && toolsNode.Check() == nil {
		_ = toolsNode.ForEach(func(path ast.Sequence, toolNode *ast.Node) bool {
			_, _ = toolNode.Unset("defer_loading")
			return true
		})
	}
}

func RemoveContextManagenetEdits(
	node *ast.Node,
	isSupportedEditsType ...func(t string) bool,
) {
	contextManagementNode := node.Get("context_management")
	if contextManagementNode.Check() != nil {
		return
	}

	editesNode := contextManagementNode.GetByPath("edits")
	if editesNode.Check() != nil {
		return
	}

	nodeLen, _ := editesNode.Len()
	newEdits := make([]ast.Node, 0, nodeLen)
	_ = editesNode.
		ForEach(func(path ast.Sequence, node *ast.Node) bool {
			t, err := node.Get("type").String()
			if err != nil {
				return true
			}

			for _, v := range isSupportedEditsType {
				if v != nil && !v(t) {
					return true
				}
			}

			newEdits = append(newEdits, *node)

			return true
		})

	if len(newEdits) == 0 {
		_, _ = contextManagementNode.Unset("edits")
		return
	}

	*editesNode = ast.NewArray(newEdits)
}

func ConvertRequestToBytes(
	meta *meta.Meta,
	req *http.Request,
	callbacks ...func(node *ast.Node) error,
) ([]byte, error) {
	cfg, err := loadConfig(meta)
	if err != nil {
		return nil, err
	}

	return convertRequestToBytes(meta, req, cfg, callbacks...)
}

func convertRequestToBytes(
	meta *meta.Meta,
	req *http.Request,
	cfg Config,
	callbacks ...func(node *ast.Node) error,
) ([]byte, error) {
	// Parse request body into AST node
	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return nil, err
	}

	return convertRequestBodyToBytes(meta, req.Context(), &node, cfg, callbacks...)
}

func resetCacheTTLWithContentsNode(contents *ast.Node) error {
	if contents.Check() != nil {
		return nil
	}

	return contents.ForEach(func(_ ast.Sequence, content *ast.Node) bool {
		cacheControl := content.Get("cache_control")
		if cacheControl.Check() != nil {
			return true
		}

		_, _ = cacheControl.Unset("ttl")

		return true
	})
}

func ConvertRequestBodyToBytes(
	meta *meta.Meta,
	ctx context.Context,
	node *ast.Node,
	callbacks ...func(node *ast.Node) error,
) ([]byte, error) { // Process image content if present
	adaptorConfig, err := loadConfig(meta)
	if err != nil {
		return nil, err
	}

	return convertRequestBodyToBytes(meta, ctx, node, adaptorConfig, callbacks...)
}

func convertRequestBodyToBytes(
	meta *meta.Meta,
	ctx context.Context,
	node *ast.Node,
	adaptorConfig Config,
	callbacks ...func(node *ast.Node) error,
) ([]byte, error) {
	if adaptorConfig.DisableContextManagement {
		_, _ = node.Unset("context_management")
	} else if len(adaptorConfig.SupportedContextManagementEditsType) > 0 {
		supported := make(
			map[string]struct{},
			len(adaptorConfig.SupportedContextManagementEditsType),
		)
		for _, t := range adaptorConfig.SupportedContextManagementEditsType {
			supported[t] = struct{}{}
		}

		RemoveContextManagenetEdits(node, func(t string) bool {
			_, ok := supported[t]
			return ok
		})
	}

	if adaptorConfig.RemoveToolsExamples {
		RemoveToolsExamples(node)
	}

	if adaptorConfig.RemoveToolsCustomDeferLoading {
		RemoveToolsCustomDeferLoading(node)
	}

	if !autoImageURLToBase64Disabled(meta, adaptorConfig) {
		err := ConvertImage2Base64(ctx, node)
		if err != nil {
			return nil, err
		}
	}

	// Set the actual model in the request
	_, err := node.Set("model", ast.NewString(meta.ActualModel))
	if err != nil {
		return nil, err
	}

	err = resetCacheTTLWithContentsNode(node.Get("system"))
	if err != nil {
		return nil, err
	}

	messagesNode := node.Get("messages")
	if messagesNode.Check() == nil {
		_ = messagesNode.ForEach(func(_ ast.Sequence, messages *ast.Node) bool {
			_ = resetCacheTTLWithContentsNode(messages.Get("content"))
			return true
		})
	}

	maxTokensNode := node.Get("max_tokens")
	if maxTokensNode == nil || !maxTokensNode.Exists() {
		resolvedModel := ResolveModelName(meta.OriginModel, meta.ActualModel)
		_, _ = node.Set(
			"max_tokens",
			ast.NewNumber(strconv.Itoa(ModelDefaultMaxTokens(resolvedModel))),
		)
	}

	removeThinkingSamplingParams(meta, node)

	if node.Get("temperature").Exists() && node.Get("top_p").Exists() {
		// Claude does not allow both temperature and top_p to be specified
		_, _ = node.Unset("top_p")
	}

	for _, callback := range callbacks {
		if callback == nil {
			continue
		}

		if err := callback(node); err != nil {
			return nil, err
		}
	}

	return node.MarshalJSON()
}

// removeThinkingSamplingParams removes temperature while thinking is on, and
// also top_k and a low top_p when the request goes to Claude, which rejects them.
func removeThinkingSamplingParams(meta *meta.Meta, node *ast.Node) {
	thinking := node.Get("thinking")
	if !thinking.Exists() {
		return
	}

	thinkingType, _ := thinking.Get("type").String()
	if thinkingType == relaymodel.ClaudeThinkingTypeDisabled {
		return
	}

	_, _ = node.Unset("temperature")

	if !isClaudeUpstream(meta) {
		return
	}

	_, _ = node.Unset("top_k")

	topP, err := node.Get("top_p").Float64()
	if err == nil && topP < 0.95 {
		_, _ = node.Unset("top_p")
	}
}

// isClaudeUpstream reports whether the request goes to a Claude model. Channels
// such as Ali or DeepSeek share this conversion but serve their own models, even
// when the requested model name is a Claude one mapped to them.
func isClaudeUpstream(meta *meta.Meta) bool {
	switch meta.Channel.Type {
	case model.ChannelTypeAnthropic, model.ChannelTypeAWS, model.ChannelTypeVertexAI:
	default:
		return false
	}

	modelName := strings.ToLower(ResolveModelName(meta.OriginModel, meta.ActualModel))

	return strings.Contains(modelName, "claude") || strings.Contains(modelName, "mythos")
}

// ConvertImage2Base64 handles converting image URLs to base64 encoded data
func ConvertImage2Base64(ctx context.Context, node *ast.Node) error {
	messagesNode := node.Get("messages")
	if messagesNode == nil || messagesNode.TypeSafe() != ast.V_ARRAY {
		return nil
	}

	var imageItems []*ast.Node

	err := messagesNode.ForEach(func(_ ast.Sequence, msgNode *ast.Node) bool {
		contentNode := msgNode.Get("content")
		if contentNode == nil || contentNode.TypeSafe() != ast.V_ARRAY {
			return true
		}

		err := contentNode.ForEach(func(_ ast.Sequence, contentItem *ast.Node) bool {
			contentType, err := contentItem.Get("type").String()
			if err == nil && contentType == relaymodel.ClaudeContentTypeImage {
				sourceNode := contentItem.Get("source")
				if sourceNode != nil {
					imageType, err := sourceNode.Get("type").String()
					if err == nil && imageType == "url" {
						imageItems = append(imageItems, contentItem)
					}
				}
			}

			return true
		})

		return err == nil
	})
	if err != nil {
		return err
	}

	if len(imageItems) == 0 {
		return nil
	}

	sem := semaphore.NewWeighted(3)

	var (
		wg          sync.WaitGroup
		mu          sync.Mutex
		processErrs []error
	)

	for _, item := range imageItems {
		wg.Add(1)

		go func(contentItem *ast.Node) {
			defer wg.Done()

			if err := sem.Acquire(ctx, 1); err != nil {
				log.Warnf(
					"convert anthropic image url to base64 skipped, keep original url: %v",
					err,
				)

				return
			}
			defer sem.Release(1)

			err := convertImageURLToBase64(ctx, contentItem)
			if err != nil {
				mu.Lock()

				processErrs = append(processErrs, err)

				mu.Unlock()
			}
		}(item)
	}

	wg.Wait()

	if len(processErrs) != 0 {
		return errors.Join(processErrs...)
	}

	return nil
}

// convertImageURLToBase64 converts an image URL to base64 encoded data
func convertImageURLToBase64(ctx context.Context, contentItem *ast.Node) error {
	sourceNode := contentItem.Get("source")
	if sourceNode == nil {
		return nil
	}

	url, err := sourceNode.Get("url").String()
	if err != nil {
		return nil
	}

	mimeType, data, err := image.GetImageFromURL(ctx, url)
	if err != nil {
		log.Warnf("convert anthropic image url to base64 failed, keep original url: %v", err)
		return nil
	}

	patches := []func() (bool, error){
		func() (bool, error) { return sourceNode.Set("type", ast.NewString("base64")) },
		func() (bool, error) { return sourceNode.Set("media_type", ast.NewString(mimeType)) },
		func() (bool, error) { return sourceNode.Set("data", ast.NewString(data)) },
		func() (bool, error) { return sourceNode.Unset("url") },
	}

	for _, patch := range patches {
		if _, err := patch(); err != nil {
			return err
		}
	}

	return nil
}

func StreamHandler(
	m *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	log := common.GetLogger(c)

	scanner := utils.NewStreamScanner(resp.Body, m.ActualModel)

	responseText := strings.Builder{}

	var (
		usage      *relaymodel.ChatUsage
		writed     bool
		finished   bool
		failed     bool
		upstreamID string
	)

	streamState := NewStreamState()

	for scanner.Scan() {
		data := scanner.Bytes()
		if !render.IsValidSSEData(data) {
			continue
		}

		data = render.ExtractSSEData(data)
		if render.IsSSEDone(data) {
			break
		}

		// An event without a type has no meaning for a client, and writing it as
		// it is would fail and end the stream: leave it out and go on with the
		// next one
		if !streamEventNamesType(data) {
			log.Error("stream event without a type is left out")

			continue
		}

		// message_stop ends the message: a read failure after it leaves the
		// answer complete.
		if isMessageStop(data) {
			finished = true
		}

		// The conversion only feeds the usage, the upstream ID and, for as long
		// as the stream reports no usage with a total, the response text. An
		// event that carries neither a usage nor an error is forwarded as
		// received without being converted.
		if usage != nil && usage.TotalTokens != 0 &&
			!bytes.Contains(data, []byte(`"usage"`)) &&
			!bytes.Contains(data, []byte(`"error"`)) {
			render.ClaudeData(c, rewriteMessageModel(data, m.OriginModel, log))

			writed = true

			continue
		}

		response, err := streamState.StreamResponse2OpenAI(m, data)
		if err != nil {
			if writed {
				log.Errorf("response error: %+v", err)

				if IsStreamErrorEvent(data) {
					failed = true
				}
			} else {
				return adaptor.DoResponseResult{
					Usage: failedStreamUsage(
						usage,
						response,
						responseText.String(),
						m,
					).ToModelUsage(),
				}, StreamEventError(data)
			}
		}

		// Capture upstream ID from response ID
		if response != nil && response.ID != "" && upstreamID == "" {
			upstreamID = response.ID
		}

		if response != nil {
			if response.Usage != nil {
				usage = response.Usage
			}

			// The output is counted for as long as no usage with a total
			// arrives, so that a stream that reports none is still counted.
			switch {
			case usage == nil || usage.TotalTokens == 0:
				for _, choice := range response.Choices {
					responseText.WriteString(choice.Delta.StringContent())
				}
			case response.Usage == nil:
				response.Usage = usage
			default:
				responseText.Reset()
			}
		}

		data = rewriteMessageModel(data, m.OriginModel, log)

		render.ClaudeData(c, data)

		writed = true
	}

	// A stream that sent nothing to the client is reported as failed, so the
	// relay can retry the request: it could not be read, or the upstream ended
	// it without a single event.
	if !writed {
		return adaptor.DoResponseResult{}, relaymodel.UnwrittenStreamError(m.Mode, scanner.Err())
	}

	// A read failure (e.g. the upstream connection dropped) must not be
	// reported to the client as a completed stream, and neither must a clean
	// EOF before the message_stop that ends the answer.
	if err := streamCutError(scanner.Err(), finished); err != nil && !failed {
		log.Error("error reading stream: " + err.Error())

		// the upstream failed mid-stream: pass the error on instead of ending
		// the stream as a success
		_ = render.ClaudeEventObjectData(c, "error", relaymodel.WrapperError(
			m.Mode,
			http.StatusBadGateway,
			err,
			relaymodel.WithType(relaymodel.ErrorTypeUpstream),
		))
	}

	if usage == nil || usage.PromptTokens == 0 || usage.TotalTokens == 0 {
		complateTokens := openai.CountTokenText(
			responseText.String(),
			m.OriginModel,
		)
		usage = &relaymodel.ChatUsage{
			PromptTokens:     int64(m.RequestUsage.InputTokens),
			CompletionTokens: complateTokens,
			TotalTokens:      int64(m.RequestUsage.InputTokens) + complateTokens,
		}
	}

	return adaptor.DoResponseResult{
		Usage:      usage.ToModelUsage(),
		UpstreamID: upstreamID,
	}, nil
}

// failedStreamUsage returns the usage of a stream that failed before any
// output: the usage the upstream reported, or else the request and the output
// received so far.
func failedStreamUsage(
	usage *relaymodel.ChatUsage,
	response *relaymodel.ChatCompletionsStreamResponse,
	responseText string,
	m *meta.Meta,
) *relaymodel.ChatUsage {
	if usage == nil {
		usage = &relaymodel.ChatUsage{}
	}

	if response != nil && response.Usage != nil {
		usage = response.Usage
	} else if usage.PromptTokens == 0 || usage.TotalTokens == 0 {
		complateTokens := openai.CountTokenText(responseText, m.OriginModel)
		usage = &relaymodel.ChatUsage{
			PromptTokens:     int64(m.RequestUsage.InputTokens),
			CompletionTokens: complateTokens,
			TotalTokens:      int64(m.RequestUsage.InputTokens) + complateTokens,
		}
	}

	return usage
}

// isMessageStop reports whether an event of a Claude stream is message_stop.
func isMessageStop(data []byte) bool {
	return len(data) < 64 && bytes.Contains(data, []byte("message_stop"))
}

// streamEventNamesType reports whether a data event of a stream names its type.
// An event of the API names it first, which is told without parsing it.
func streamEventNamesType(data []byte) bool {
	if bytes.HasPrefix(data, []byte(`{"type":"`)) {
		return true
	}

	node, err := common.GetJSONNodeNoCopy(data, "type")
	if err != nil {
		return false
	}

	if node.TypeSafe() != ast.V_STRING {
		return false
	}

	name, err := node.String()

	return err == nil && name != ""
}

// rewriteMessageModel replaces the model of a message_start event with the
// requested model. Events that already report it, and events without a model,
// are returned unchanged.
func rewriteMessageModel(data []byte, originModel string, log *log.Entry) []byte {
	// Only message_start carries a model to rewrite, so only events that
	// mention one need to be parsed.
	if !bytes.Contains(data, []byte(`"model"`)) {
		return data
	}

	node, err := common.GetJSONNodeNoCopy(data)
	if err != nil {
		log.Error("error unmarshalling stream response: " + err.Error())

		return data
	}

	// Check if model field exists in message.model (for message_start events)
	messageNode := node.Get("message")
	if messageNode == nil || !messageNode.Exists() {
		return data
	}

	modelNode := messageNode.Get("model")
	if modelNode == nil || !modelNode.Exists() {
		return data
	}

	// The event already reports the requested model, so it is forwarded as is
	// instead of being re-serialized.
	if modelIs(modelNode, originModel) {
		return data
	}

	_, setErr := messageNode.Set("model", ast.NewString(originModel))
	if setErr != nil {
		log.Error("error set response model in message: " + setErr.Error())

		return data
	}

	newData, marshalErr := node.MarshalJSON()
	if marshalErr != nil {
		log.Error("error marshalling stream response: " + marshalErr.Error())

		return data
	}

	return newData
}

// modelIs reports whether the node is a string holding the given model. A
// model of another type, such as null, reports false.
func modelIs(node *ast.Node, model string) bool {
	if node == nil || node.TypeSafe() != ast.V_STRING {
		return false
	}

	current, err := node.String()

	return err == nil && current == model
}

func Handler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperAnthropicError(
			err,
			"read_response_failed",
			http.StatusInternalServerError,
		)
	}

	usage, upstreamID, adaptorErr := ResponseUsage(meta, respBody)
	if adaptorErr != nil {
		return adaptor.DoResponseResult{}, adaptorErr
	}

	log := common.GetLogger(c)

	// Set model to OriginModel in response body, unless the upstream already
	// reports it and the body can be forwarded as is. The member is located
	// first: the body is parsed for editing only when the model differs.
	modelNode, nodeErr := common.GetJSONNodeNoCopy(respBody, "model")
	if nodeErr == nil && modelIs(&modelNode, meta.OriginModel) {
		c.Writer.Header().Set("Content-Type", "application/json")
		c.Writer.Header().Set("Content-Length", strconv.Itoa(len(respBody)))
		_, _ = c.Writer.Write(respBody)

		return adaptor.DoResponseResult{
			Usage:      usage,
			UpstreamID: upstreamID,
		}, nil
	}

	node, err := common.GetJSONNodeNoCopy(respBody)
	if err != nil {
		log.Error("error unmarshalling stream response: " + err.Error())
	} else {
		_, err = node.Set("model", ast.NewString(meta.OriginModel))
		if err != nil {
			log.Error("error set response model: " + err.Error())
		} else {
			newRespBody, err := node.MarshalJSON()
			if err != nil {
				log.Error("error marshalling response: " + err.Error())
			} else {
				respBody = newRespBody
			}
		}
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(respBody)))
	_, _ = c.Writer.Write(respBody)

	return adaptor.DoResponseResult{
		Usage:      usage,
		UpstreamID: upstreamID,
	}, nil
}
