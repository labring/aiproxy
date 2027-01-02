package openai

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
	"github.com/labring/aiproxy/core/relay/utils"
)

// HasClaudeHourCache checks Messages blocks, including nested tool results, before
// conversion drops cache_control. Tool arguments and schemas are opaque user data.
func HasClaudeHourCache(node *ast.Node) bool {
	if ttl, _ := node.Get("cache_control").Get("ttl").String(); strings.EqualFold(ttl, "1h") {
		return true
	}

	for _, key := range []string{"system", "messages", "tools", "content"} {
		child := node.Get(key)
		if !child.Exists() || child.TypeSafe() != ast.V_ARRAY {
			continue
		}

		blocks, _ := child.ArrayUseNode()
		for i := range blocks {
			if HasClaudeHourCache(&blocks[i]) {
				return true
			}
		}
	}

	return false
}

// ConvertClaudeRequest converts Claude API request format to OpenAI format
func ConvertClaudeRequest(
	meta *meta.Meta,
	req *http.Request,
	hooks ...OpenAIRequestHook,
) (adaptor.ConvertResult, error) {
	return ChatConversionOptions{}.ConvertClaudeRequest(meta, req, hooks...)
}

func (opts ChatConversionOptions) ConvertClaudeRequest(
	meta *meta.Meta,
	req *http.Request,
	hooks ...OpenAIRequestHook,
) (adaptor.ConvertResult, error) {
	openAIRequest, err := opts.convertClaudeRequestModel(meta, req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	for _, hook := range hooks {
		if hook == nil {
			continue
		}

		if err := hook(openAIRequest); err != nil {
			return adaptor.ConvertResult{}, err
		}
	}

	// Marshal the converted request
	jsonData, err := utils.SortedRequestJSON.Marshal(openAIRequest)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return adaptor.ConvertResult{
		Header: http.Header{
			"Content-Type":   {"application/json"},
			"Content-Length": {strconv.Itoa(len(jsonData))},
		},
		Body: bytes.NewReader(jsonData),
	}, nil
}

// ForwardClaudeTopK returns a hook that copies the top_k of the Claude request
// into the converted request. top_k is not part of the OpenAI API, so
// ConvertClaudeRequest leaves it out; pass the hook for upstreams whose API
// documents top_k.
func ForwardClaudeTopK(req *http.Request) OpenAIRequestHook {
	return forwardTopK(req, "top_k")
}

func ConvertClaudeRequestModel(
	meta *meta.Meta,
	req *http.Request,
) (*relaymodel.GeneralOpenAIRequest, error) {
	return ChatConversionOptions{}.convertClaudeRequestModel(meta, req)
}

func (opts ChatConversionOptions) convertClaudeRequestModel(
	meta *meta.Meta,
	req *http.Request,
) (*relaymodel.GeneralOpenAIRequest, error) {
	// Parse Claude request
	var claudeRequest relaymodel.ClaudeAnyContentRequest

	err := common.UnmarshalRequestReusable(req, &claudeRequest)
	if err != nil {
		return nil, err
	}

	// Convert to OpenAI format
	openAIRequest := relaymodel.GeneralOpenAIRequest{
		Model:               meta.ActualModel,
		Stream:              claudeRequest.Stream,
		MaxTokens:           claudeRequest.MaxTokens,
		MaxCompletionTokens: claudeRequest.MaxCompletionTokens,
		Temperature:         claudeRequest.Temperature,
		TopP:                claudeRequest.TopP,
	}

	// Convert messages
	openAIRequest.Messages = convertClaudeMessagesToOpenAI(claudeRequest, opts.PreserveThinking)

	// Convert tools
	if len(claudeRequest.Tools) > 0 {
		openAIRequest.Tools = ConvertClaudeToolsToOpenAI(claudeRequest.Tools)
		openAIRequest.ToolChoice = convertClaudeToolChoice(claudeRequest.ToolChoice)

		if disableParallel, ok := claudeDisableParallelToolUse(claudeRequest.ToolChoice); ok {
			parallel := !disableParallel
			openAIRequest.ParallelToolCalls = &parallel
		}
	}

	// Convert stop sequences
	if len(claudeRequest.StopSequences) > 0 {
		openAIRequest.Stop = claudeRequest.StopSequences
	}

	openAIRequest.ResponseFormat = convertClaudeOutputFormat(claudeRequest.OutputConfig)

	// Set stream options if streaming
	if claudeRequest.Stream {
		openAIRequest.StreamOptions = &relaymodel.StreamOptions{
			IncludeUsage: true,
		}
	}

	reasoning := utils.ParseClaudeReasoning(claudeRequest.Thinking, claudeRequest.OutputConfig)

	var effort string
	if cfg := claudeRequest.OutputConfig; cfg != nil && cfg.Effort != nil && !reasoning.Disabled {
		effort = *cfg.Effort
	}

	opts.applyReasoning(meta, &openAIRequest, reasoning, effort)

	return &openAIRequest, nil
}

// convertClaudeOutputFormat converts Claude output_config.format to the OpenAI
// response_format. OpenAI requires a schema name, which Claude does not have.
func convertClaudeOutputFormat(
	outputConfig *relaymodel.ClaudeOutputConfig,
) *relaymodel.ResponseFormat {
	if outputConfig == nil || outputConfig.Format == nil ||
		outputConfig.Format.Type != relaymodel.ClaudeOutputFormatTypeJSONSchema {
		return nil
	}

	return &relaymodel.ResponseFormat{
		Type: relaymodel.ClaudeOutputFormatTypeJSONSchema,
		JSONSchema: &relaymodel.JSONSchema{
			Name:   "response",
			Schema: outputConfig.Format.Schema,
		},
	}
}

// convertClaudeMessagesToOpenAI converts Claude message format to OpenAI format
func convertClaudeMessagesToOpenAI(
	claudeRequest relaymodel.ClaudeAnyContentRequest,
	preserveThinking bool,
) []relaymodel.Message {
	messages := make([]relaymodel.Message, 0)

	// Add system messages
	if len(claudeRequest.System) > 0 {
		var systemContent strings.Builder
		for i, content := range claudeRequest.System {
			if i > 0 {
				systemContent.WriteString("\n")
			}

			if content.Type == relaymodel.ClaudeContentTypeText {
				systemContent.WriteString(content.Text)
			}
		}

		if systemContent.Len() > 0 {
			messages = append(messages, relaymodel.Message{
				Role:    relaymodel.RoleSystem,
				Content: systemContent.String(),
			})
		}
	}

	// Convert regular messages
	for _, msg := range claudeRequest.Messages {
		openAIMsg := relaymodel.Message{
			Role: msg.Role,
		}

		result := convertClaudeContent(
			msg.Content,
			preserveThinking && msg.Role == relaymodel.RoleAssistant,
		)
		messages = append(messages, result.Messages...)
		openAIMsg.ToolCalls = result.ToolCalls

		openAIMsg.Content = result.Content
		openAIMsg.ReasoningContent = result.ReasoningContent

		// An assistant turn may contain only reasoning or tool calls.
		if openAIMsg.Content != nil || len(openAIMsg.ToolCalls) > 0 ||
			openAIMsg.ReasoningContent != "" {
			messages = append(messages, openAIMsg)
		}
	}

	return messages
}

type convertClaudeContentResult struct {
	ReasoningContent string
	Content          any
	ToolCalls        []relaymodel.ToolCall
	Messages         []relaymodel.Message
}

func convertClaudeContent(content any, preserveThinking bool) convertClaudeContentResult {
	result := convertClaudeContentResult{}
	switch content := content.(type) {
	case string:
		result.Content = content
	case []any:
		rawBytes, _ := utils.SortedRequestJSON.Marshal(content)

		var contentArray []relaymodel.ClaudeContent

		_ = sonic.Unmarshal(rawBytes, &contentArray)

		var parts []relaymodel.MessageContent
		for _, content := range contentArray {
			switch content.Type {
			case relaymodel.ClaudeContentTypeText:
				text := strings.TrimSpace(content.Text)
				if text == "" {
					continue
				}

				parts = append(parts, relaymodel.MessageContent{
					Type: relaymodel.ContentTypeText,
					Text: text,
				})
			case "thinking":
				if preserveThinking {
					result.ReasoningContent += content.Thinking
					continue
				}

				text := strings.TrimSpace(content.Thinking)
				if text == "" {
					continue
				}

				parts = append(parts, relaymodel.MessageContent{
					Type: relaymodel.ContentTypeText,
					Text: text,
				})
			case relaymodel.ClaudeContentTypeImage:
				if content.Source != nil {
					imageURL := relaymodel.ImageURL{}
					switch content.Source.Type {
					case relaymodel.ClaudeImageSourceTypeURL:
						imageURL.URL = content.Source.URL
					case relaymodel.ClaudeImageSourceTypeBase64:
						imageURL.URL = fmt.Sprintf("data:%s;base64,%s",
							content.Source.MediaType, content.Source.Data)
					}

					parts = append(parts, relaymodel.MessageContent{
						Type:     relaymodel.ContentTypeImageURL,
						ImageURL: &imageURL,
					})
				}
			case "tool_use":
				// Handle tool calls
				args, _ := utils.SortedRequestJSON.MarshalToString(content.Input)
				toolCall := relaymodel.ToolCall{
					ID:   content.ID,
					Type: relaymodel.ToolChoiceTypeFunction,
					Function: relaymodel.Function{
						Name:      content.Name,
						Arguments: args,
					},
				}
				// Preserve Gemini thought signature if present (OpenAI format)
				if content.Signature != "" {
					toolCall.ExtraContent = &relaymodel.ExtraContent{
						Google: &relaymodel.GoogleExtraContent{
							ThoughtSignature: content.Signature,
						},
					}
				}

				result.ToolCalls = append(result.ToolCalls, toolCall)
			case "tool_result":
				// Create a separate tool message for each tool_result
				var newContent any
				switch v := content.Content.(type) {
				case string:
					newContent = v
				case []any:
					result := convertClaudeContent(v, false)
					newContent = result.Content
				}

				toolMsg := relaymodel.Message{
					Role:       relaymodel.RoleTool,
					Content:    newContent,
					ToolCallID: content.ToolUseID,
				}

				result.Messages = append(result.Messages, toolMsg)

				continue
			default:
				continue
			}
		}

		if len(parts) > 0 {
			result.Content = parts
		}
	}

	return result
}

// ConvertClaudeToolsToOpenAI converts Claude tools to OpenAI format
func ConvertClaudeToolsToOpenAI(claudeTools []relaymodel.ClaudeTool) []relaymodel.Tool {
	openAITools := make([]relaymodel.Tool, 0, len(claudeTools))

	for _, tool := range claudeTools {
		openAITool := relaymodel.Tool{
			Type: relaymodel.ToolChoiceTypeFunction,
			Function: relaymodel.Function{
				Name:        tool.Name,
				Description: tool.Description,
			},
		}

		// Convert input schema
		if tool.InputSchema != nil {
			params := map[string]any{
				"type":       tool.InputSchema.Type,
				"properties": tool.InputSchema.Properties,
			}

			// Only add required field if it's non-empty
			// Some OpenAI-compatible APIs reject null or empty required arrays
			if tool.InputSchema.Required != nil {
				// Check if required is a non-empty array
				if reqArray, ok := tool.InputSchema.Required.([]string); ok && len(reqArray) > 0 {
					params["required"] = tool.InputSchema.Required
				} else if reqAnyArray, ok := tool.InputSchema.Required.([]any); ok && len(reqAnyArray) > 0 {
					params["required"] = tool.InputSchema.Required
				}
			}

			openAITool.Function.Parameters = params
		}

		openAITools = append(openAITools, openAITool)
	}

	return openAITools
}

// convertClaudeToolChoice converts Claude tool choice to OpenAI format
func convertClaudeToolChoice(toolChoice any) any {
	if toolChoice == nil {
		return relaymodel.ToolChoiceAuto
	}

	switch v := toolChoice.(type) {
	case string:
		if v == relaymodel.ToolChoiceAny {
			return relaymodel.ToolChoiceRequired
		}
		return v
	case map[string]any:
		if toolType, ok := v["type"].(string); ok {
			switch toolType {
			case relaymodel.RoleTool:
				if name, ok := v["name"].(string); ok {
					return map[string]any{
						"type": relaymodel.ToolChoiceTypeFunction,
						"function": map[string]any{
							"name": name,
						},
					}
				}
			case relaymodel.ToolChoiceAny:
				return relaymodel.ToolChoiceRequired
			case relaymodel.ToolChoiceAuto:
				return relaymodel.ToolChoiceAuto
			case relaymodel.ToolChoiceNone:
				return relaymodel.ToolChoiceNone
			}
		}
	}

	return relaymodel.ToolChoiceAuto
}

func claudeDisableParallelToolUse(toolChoice any) (bool, bool) {
	choice, ok := toolChoice.(map[string]any)
	if !ok {
		return false, false
	}

	disable, ok := choice["disable_parallel_tool_use"].(bool)

	return disable, ok
}

// sendClaudeMessageStart sends the message_start and ping events that open a Claude stream
func sendClaudeMessageStart(
	meta *meta.Meta,
	c *gin.Context,
	messageID string,
	usage *relaymodel.ChatUsage,
) {
	messageStartResp := relaymodel.ClaudeStreamResponse{
		Type: relaymodel.ClaudeStreamTypeMessageStart,
		Message: &relaymodel.ClaudeResponse{
			ID:      messageID,
			Type:    relaymodel.ClaudeTypeMessage,
			Role:    relaymodel.RoleAssistant,
			Model:   responseModelName(meta),
			Content: []relaymodel.ClaudeContent{},
		},
	}

	// Add initial usage if available
	if usage != nil {
		messageStartResp.Message.Usage = usage.ToClaudeUsage()
	}

	_ = render.ClaudeObjectData(c, messageStartResp)

	// Send ping event
	_ = render.ClaudeObjectData(
		c,
		relaymodel.ClaudeStreamResponse{Type: relaymodel.ClaudeStreamTypePing},
	)
}

// claudeStreamBlock is one content block and the deltas not sent yet
type claudeStreamBlock struct {
	content *relaymodel.ClaudeContent
	args    strings.Builder
	pending []*relaymodel.ClaudeDelta
}

// claudeStreamBlocks keeps one Claude content block open at a time. The head of
// the queue is sent as it arrives, the blocks behind it wait for their turn.
type claudeStreamBlocks struct {
	c     *gin.Context
	index int
	queue []*claudeStreamBlock
}

func (b *claudeStreamBlocks) add(content *relaymodel.ClaudeContent) *claudeStreamBlock {
	block := &claudeStreamBlock{content: content}

	b.queue = append(b.queue, block)
	if len(b.queue) == 1 {
		b.start()
	}

	b.advance()

	return block
}

// last returns the newest block if it has the given type
func (b *claudeStreamBlocks) last(contentType string) *claudeStreamBlock {
	if len(b.queue) == 0 || b.queue[len(b.queue)-1].content.Type != contentType {
		return nil
	}

	return b.queue[len(b.queue)-1]
}

func (b *claudeStreamBlocks) write(block *claudeStreamBlock, delta *relaymodel.ClaudeDelta) {
	block.args.WriteString(delta.PartialJSON)

	if block != b.queue[0] {
		block.pending = append(block.pending, delta)
		return
	}

	b.send(delta)
	b.advance()
}

// advance stops the head once another block waits and nothing more is expected
// for it: a tool call is complete when its arguments are valid JSON.
func (b *claudeStreamBlocks) advance() {
	for len(b.queue) > 1 {
		head := b.queue[0]
		if head.content.Type == relaymodel.ClaudeContentTypeToolUse &&
			!sonic.ValidString(head.args.String()) {
			return
		}

		b.next()
	}
}

// drain sends every waiting block and stops the last one
func (b *claudeStreamBlocks) drain() {
	for len(b.queue) > 0 {
		b.next()
	}
}

func (b *claudeStreamBlocks) next() {
	_ = render.ClaudeObjectData(b.c, relaymodel.ClaudeStreamResponse{
		Type:  relaymodel.ClaudeStreamTypeContentBlockStop,
		Index: b.index,
	})

	b.queue = b.queue[1:]
	if len(b.queue) > 0 {
		b.start()
	}
}

func (b *claudeStreamBlocks) start() {
	head := b.queue[0]
	b.index++

	_ = render.ClaudeObjectData(b.c, relaymodel.ClaudeStreamResponse{
		Type:         relaymodel.ClaudeStreamTypeContentBlockStart,
		Index:        b.index,
		ContentBlock: head.content,
	})

	for _, delta := range head.pending {
		b.send(delta)
	}

	head.pending = nil
}

func (b *claudeStreamBlocks) send(delta *relaymodel.ClaudeDelta) {
	_ = render.ClaudeObjectData(b.c, relaymodel.ClaudeStreamResponse{
		Type:  relaymodel.ClaudeStreamTypeContentBlockDelta,
		Index: b.index,
		Delta: delta,
	})
}

// ClaudeStreamHandler handles OpenAI streaming responses and converts them to Claude format
func ClaudeStreamHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ClaudeErrorHandler(resp)
	}

	defer resp.Body.Close()

	log := common.GetLogger(c)

	scanner := utils.NewStreamScanner(resp.Body, meta.OriginModel, meta.ActualModel)

	// Initialize Claude response tracking
	var (
		messageID        = "msg_" + common.ShortUUID()
		contentText      strings.Builder
		thinkingText     strings.Builder
		usageContext     model.UsageContext
		usage            relaymodel.ChatUsage
		stopReason       string
		blocks           = &claudeStreamBlocks{c: c, index: -1}
		sentMessageStart = false
		finished         = false
		toolCallsBuffer  = make(map[int]*claudeStreamBlock)
		streamErr        adaptor.Error
	)

	for scanner.Scan() {
		data := scanner.Bytes()
		if !render.IsValidSSEData(data) {
			continue
		}

		data = render.ExtractSSEData(data)
		if render.IsSSEDone(data) {
			finished = true

			break
		}

		// The chunk is read with the member that reports a failure.
		var chunk chatStreamChunk

		err := sonic.Unmarshal(data, &chunk)
		if err != nil {
			log.Error("error unmarshalling stream response: " + err.Error())
			continue
		}

		if statusCode, e, ok := chatStreamChunkError(data, &chunk); ok {
			chunkErr := ClaudeError(statusCode, e)

			if !sentMessageStart {
				return adaptor.DoResponseResult{}, chunkErr
			}

			streamErr = chunkErr

			break
		}

		openAIResponse := &chunk.ChatCompletionsStreamResponse
		updateResponseTier(meta, &usageContext, openAIResponse.ServiceTier)

		// Handle usage update
		if openAIResponse.Usage != nil {
			usage = *openAIResponse.Usage
		}

		// Send message_start event (only once)
		if !sentMessageStart {
			sentMessageStart = true

			sendClaudeMessageStart(meta, c, messageID, openAIResponse.Usage)
		}

		// Process each choice
		for _, choice := range common.NonNil(openAIResponse.Choices) {
			// Handle reasoning/thinking content
			if choice.Delta.ReasoningContent != "" {
				// If we're not in a thinking block, start one
				block := blocks.last(relaymodel.ClaudeContentTypeThinking)
				if block == nil {
					block = blocks.add(&relaymodel.ClaudeContent{
						Type:     relaymodel.ClaudeContentTypeThinking,
						Thinking: "",
					})
				}

				thinkingText.WriteString(choice.Delta.ReasoningContent)

				blocks.write(block, &relaymodel.ClaudeDelta{
					Type:     relaymodel.ClaudeDeltaTypeThinkingDelta,
					Thinking: choice.Delta.ReasoningContent,
				})
			}

			// Handle text content (and refusal content)
			textDelta := ""
			if content, ok := choice.Delta.Content.(string); ok {
				textDelta = content
			}

			if choice.Delta.Refusal != "" {
				textDelta += choice.Delta.Refusal
			}

			if textDelta != "" {
				// If we're not in a text block, start one
				block := blocks.last(relaymodel.ClaudeContentTypeText)
				if block == nil {
					block = blocks.add(&relaymodel.ClaudeContent{
						Type: relaymodel.ClaudeContentTypeText,
						Text: "",
					})
				}

				contentText.WriteString(textDelta)

				blocks.write(block, &relaymodel.ClaudeDelta{
					Type: relaymodel.ClaudeDeltaTypeTextDelta,
					Text: textDelta,
				})
			}

			// Handle tool calls
			if len(choice.Delta.ToolCalls) > 0 {
				for _, toolCall := range choice.Delta.ToolCalls {
					idx := toolCall.Index

					// Initialize tool call if new
					current, exists := toolCallsBuffer[idx]
					if !exists || startsNewToolCall(current.content.ID, toolCall) {
						current = blocks.add(&relaymodel.ClaudeContent{
							Type:  relaymodel.ClaudeContentTypeToolUse,
							ID:    toolCall.ID,
							Name:  toolCall.Function.Name,
							Input: make(map[string]any),
						})
						toolCallsBuffer[idx] = current
					}

					// Send tool arguments delta
					if toolCall.Function.Arguments != "" {
						blocks.write(current, &relaymodel.ClaudeDelta{
							Type:        relaymodel.ClaudeDeltaTypeInputJSONDelta,
							PartialJSON: toolCall.Function.Arguments,
						})
					}
				}
			}

			// Handle finish reason
			if choice.FinishReason != "" {
				stopReason = *convertFinishReasonToClaude(choice.FinishReason)

				finished = true
			}
		}
	}

	// A read failure, or a clean EOF without the [DONE] or the finish_reason
	// that ends the answer, is a stream the upstream cut.
	if err := streamCutError(
		scanner.Err(),
		finished,
		sentMessageStart,
		streamErr != nil,
	); err != nil {
		log.Error("error reading stream: " + err.Error())

		if streamErr == nil {
			readErr := streamReadError(meta, err)
			if !sentMessageStart {
				return adaptor.DoResponseResult{Usage: usage.ToModelUsage()}, readErr
			}

			streamErr = readErr
		}
	}

	// A stream without a single event is not an answer: report it as a failure
	// instead of ending a message that never started.
	if !sentMessageStart {
		return adaptor.DoResponseResult{
			Usage: usage.ToModelUsage(),
		}, relaymodel.EmptyStreamError(meta.Mode)
	}

	// Send the blocks still waiting and close the last one
	blocks.drain()

	usage = streamUsage(usage, contentText.String(), thinkingText.String(), meta)

	if streamErr != nil {
		log.Errorf("response error: %+v", streamErr)
		// end the stream with an error event in place of message_stop
		_ = render.ClaudeEventObjectData(c, "error", streamErr)

		return adaptor.DoResponseResult{
			Usage:        usage.ToModelUsage(),
			UsageContext: usageContext,
		}, nil
	}

	claudeUsage := usage.ToClaudeUsage()

	if stopReason == "" {
		stopReason = relaymodel.ClaudeStopReasonEndTurn
	}

	// Send message_delta with final usage
	_ = render.ClaudeObjectData(c, relaymodel.ClaudeStreamResponse{
		Type: relaymodel.ClaudeStreamTypeMessageDelta,
		Delta: &relaymodel.ClaudeDelta{
			StopReason: &stopReason,
		},
		Usage: claudeUsage.ToStreamUsage(),
	})

	// Send message_stop
	_ = render.ClaudeObjectData(c, relaymodel.ClaudeStreamResponse{
		Type: relaymodel.ClaudeStreamTypeMessageStop,
	})

	return adaptor.DoResponseResult{Usage: usage.ToModelUsage(), UsageContext: usageContext}, nil
}

// streamUsage returns the usage of a stream. A stream that reports none is
// counted from its text, the thinking first.
func streamUsage(
	usage relaymodel.ChatUsage,
	contentText, thinkingText string,
	mt *meta.Meta,
) relaymodel.ChatUsage {
	if usage.TotalTokens != 0 || (contentText == "" && thinkingText == "") {
		return usage
	}

	if thinkingText != "" {
		thinkingText += "\n"
	}

	return ResponseText2Usage(
		thinkingText+contentText,
		mt.ActualModel,
		int64(mt.RequestUsage.InputTokens),
	)
}

// ClaudeHandler handles OpenAI non-streaming responses and converts to Claude format
func ClaudeHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ClaudeErrorHandler(resp)
	}

	defer resp.Body.Close()

	// Read OpenAI response
	body, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperAnthropicError(
			err,
			"read_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	// Parse OpenAI response
	var openAIResponse relaymodel.TextResponse

	err = sonic.UnmarshalString(conv.BytesToString(body), &openAIResponse)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperAnthropicError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	if len(openAIResponse.Choices) == 0 &&
		openAIResponse.Usage.TotalTokens == 0 &&
		openAIResponse.Usage.PromptTokens == 0 &&
		openAIResponse.Usage.CompletionTokens == 0 {
		// An error the upstream sends with HTTP 200 is reported as one, so that
		// the relay retries the request.
		if openAIErr, ok := errorInBody(http.StatusOK, body); ok {
			return adaptor.DoResponseResult{}, ClaudeError(http.StatusBadGateway, openAIErr)
		}
	}

	// Convert to Claude response
	claudeResponse := relaymodel.ClaudeResponse{
		ID:           "msg_" + common.ShortUUID(),
		Type:         relaymodel.ClaudeTypeMessage,
		Role:         relaymodel.RoleAssistant,
		Model:        responseModelName(meta),
		Content:      []relaymodel.ClaudeContent{},
		StopReason:   "",
		StopSequence: nil,
	}

	// Process each choice (typically only one)
	for _, choice := range openAIResponse.Choices {
		if choice == nil {
			continue
		}

		// Handle text content
		if content, ok := choice.Message.Content.(string); ok &&
			(content != "" || choice.Message.Refusal == "") {
			claudeResponse.Content = append(claudeResponse.Content, relaymodel.ClaudeContent{
				Type: relaymodel.ClaudeContentTypeText,
				Text: content,
			})
		}

		// Handle refusal content
		if choice.Message.Refusal != "" {
			claudeResponse.Content = append(claudeResponse.Content, relaymodel.ClaudeContent{
				Type: relaymodel.ClaudeContentTypeText,
				Text: choice.Message.Refusal,
			})
		}

		// Handle reasoning content (for o1 models)
		if choice.Message.ReasoningContent != "" {
			claudeResponse.Content = append(claudeResponse.Content, relaymodel.ClaudeContent{
				Type:     relaymodel.ClaudeContentTypeThinking,
				Thinking: choice.Message.ReasoningContent,
			})
		}

		// Handle tool calls
		for _, toolCall := range choice.Message.ToolCalls {
			var input map[string]any
			if toolCall.Function.Arguments != "" {
				_ = utils.UnmarshalToolArguments(toolCall.Function.Arguments, &input)
			}

			claudeResponse.Content = append(claudeResponse.Content, relaymodel.ClaudeContent{
				Type:  relaymodel.ClaudeContentTypeToolUse,
				ID:    toolCall.ID,
				Name:  toolCall.Function.Name,
				Input: input,
			})
		}

		// Set stop reason
		claudeResponse.StopReason = *convertFinishReasonToClaude(choice.FinishReason)
	}

	// If no content was added, ensure at least an empty text block
	if len(claudeResponse.Content) == 0 {
		claudeResponse.Content = append(claudeResponse.Content, relaymodel.ClaudeContent{
			Type: relaymodel.ClaudeContentTypeText,
			Text: "",
		})
	}

	// Convert usage. A usage the upstream leaves out of a response with output
	// is completed from the request and the response. A response without
	// output, such as an error sent with HTTP 200, is left as it is.
	usage := &openAIResponse.Usage

	if len(openAIResponse.Choices) > 0 || usage.TotalTokens != 0 {
		usage = CompleteUsage(
			usage,
			int64(meta.RequestUsage.InputTokens),
			ChoicesText(openAIResponse.Choices),
			meta.ActualModel,
		)
	}

	claudeResponse.Usage = usage.ToClaudeUsage()

	// Add web search usage if available
	if usage.WebSearchCount > 0 {
		claudeResponse.Usage.ServerToolUse = &relaymodel.ClaudeServerToolUse{
			WebSearchRequests: usage.WebSearchCount,
		}
	}

	// Marshal Claude response
	claudeResponseData, err := sonic.Marshal(claudeResponse)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperAnthropicError(
			err,
			"marshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	// Write response
	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(claudeResponseData)))
	_, _ = c.Writer.Write(claudeResponseData)

	// Bill from the upstream usage: prompt_tokens already includes cached tokens
	var usageContext model.UsageContext
	updateResponseTier(meta, &usageContext, openAIResponse.ServiceTier)

	return adaptor.DoResponseResult{Usage: usage.ToModelUsage(), UsageContext: usageContext}, nil
}

// convertFinishReasonToClaude converts OpenAI finish reason to Claude stop reason
func convertFinishReasonToClaude(finishReason string) *string {
	switch finishReason {
	case relaymodel.FinishReasonStop:
		v := relaymodel.ClaudeStopReasonEndTurn
		return &v
	case relaymodel.FinishReasonLength:
		v := relaymodel.ClaudeStopReasonMaxTokens
		return &v
	case relaymodel.FinishReasonToolCalls:
		v := relaymodel.ClaudeStopReasonToolUse
		return &v
	case relaymodel.FinishReasonContentFilter:
		v := relaymodel.ClaudeStopReasonRefusal
		return &v
	case "":
		v := relaymodel.ClaudeStopReasonEndTurn
		return &v
	default:
		return &finishReason
	}
}

// ConvertClaudeToResponsesRequest converts a Claude request to Responses API format
func ConvertClaudeToResponsesRequest(
	meta *meta.Meta,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	// First convert Claude to OpenAI format
	openAIRequest, err := ConvertClaudeRequestModel(meta, req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	// Create Responses API request
	responsesReq := relaymodel.CreateResponseRequest{
		Model:  meta.ActualModel,
		Input:  ConvertMessagesToInputItems(openAIRequest.Messages),
		Stream: openAIRequest.Stream,
	}

	// Map fields from OpenAI request
	if openAIRequest.Temperature != nil {
		responsesReq.Temperature = openAIRequest.Temperature
	}

	if openAIRequest.TopP != nil {
		responsesReq.TopP = openAIRequest.TopP
	}

	if openAIRequest.MaxTokens > 0 {
		responsesReq.MaxOutputTokens = &openAIRequest.MaxTokens
	} else if openAIRequest.MaxCompletionTokens > 0 {
		responsesReq.MaxOutputTokens = &openAIRequest.MaxCompletionTokens
	}

	// Map tools
	if len(openAIRequest.Tools) > 0 {
		responsesReq.Tools = ConvertToolsToResponseTools(openAIRequest.Tools)
	}

	if openAIRequest.ToolChoice != nil {
		responsesReq.ToolChoice = convertChatToolChoiceToResponseToolChoice(
			openAIRequest.ToolChoice,
		)
	}

	if openAIRequest.ParallelToolCalls != nil {
		responsesReq.ParallelToolCalls = openAIRequest.ParallelToolCalls
	}

	applyReasoningToResponsesRequestForModel(
		meta,
		&responsesReq,
		utils.ParseOpenAIReasoning(openAIRequest),
	)

	if openAIRequest.ResponseFormat != nil {
		responsesReq.Text = convertChatResponseFormatToResponseText(openAIRequest.ResponseFormat)
	}

	// Force non-store mode
	storeValue := false
	responsesReq.Store = &storeValue

	// Marshal to JSON
	jsonData, err := utils.SortedRequestJSON.Marshal(responsesReq)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return adaptor.ConvertResult{
		Header: http.Header{
			"Content-Type":   {"application/json"},
			"Content-Length": {strconv.Itoa(len(jsonData))},
		},
		Body: bytes.NewReader(jsonData),
	}, nil
}

// ConvertResponsesToClaudeResponse converts Responses API response to Claude format
func ConvertResponsesToClaudeResponse(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return adaptor.DoResponseResult{}, ClaudeErrorHandler(resp)
	}

	defer resp.Body.Close()

	responseBody, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperAnthropicError(
			err,
			"read_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	var responsesResp relaymodel.Response

	err = sonic.UnmarshalString(conv.BytesToString(responseBody), &responsesResp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperAnthropicError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	// A response the upstream failed is reported as its error, so that the
	// relay retries the request.
	if responseFailed(&responsesResp) {
		statusCode, e := responseError(&responsesResp)

		return adaptor.DoResponseResult{}, ClaudeError(statusCode, e)
	}

	// Convert to Claude format
	claudeResp := relaymodel.ClaudeResponse{
		ID:      responsesResp.ID,
		Type:    relaymodel.ClaudeTypeMessage,
		Role:    relaymodel.RoleAssistant,
		Model:   responseModelName(meta),
		Content: []relaymodel.ClaudeContent{},
	}

	// Convert output items to Claude content
	for _, outputItem := range responsesResp.Output {
		// Handle different output types
		switch outputItem.Type {
		case "reasoning":
			// Convert the reasoning to thinking content: its reasoning text,
			// or else its summary
			for _, text := range reasoningThinking(outputItem) {
				claudeResp.Content = append(claudeResp.Content, relaymodel.ClaudeContent{
					Type:     relaymodel.ClaudeContentTypeThinking,
					Thinking: text,
				})
			}
		case relaymodel.InputItemTypeFunctionCall:
			claudeResp.Content = append(
				claudeResp.Content,
				responsesFunctionCallToClaudeToolUse(outputItem),
			)
		default:
			// Handle regular message content (and refusal content)
			for _, content := range outputItem.Content {
				switch {
				case (content.Type == relaymodel.ClaudeContentTypeText || content.Type == "output_text") &&
					content.Text != "":
					claudeResp.Content = append(claudeResp.Content, relaymodel.ClaudeContent{
						Type: relaymodel.ClaudeContentTypeText,
						Text: content.Text,
					})
				case content.Type == "refusal" && content.Refusal != "":
					claudeResp.Content = append(claudeResp.Content, relaymodel.ClaudeContent{
						Type: relaymodel.ClaudeContentTypeText,
						Text: content.Refusal,
					})
				}
			}
		}
	}

	// Set stop reason based on status and output
	claudeResp.StopReason = responsesStopReasonToClaude(
		&responsesResp,
		responsesOutputHasFunctionCall(responsesResp.Output),
	)

	// Convert usage
	if responsesResp.Usage != nil {
		claudeResp.Usage = responsesResp.Usage.ToClaudeUsage()
	}

	// Marshal and return
	claudeRespData, err := sonic.Marshal(claudeResp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperAnthropicError(
			err,
			"marshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(claudeRespData)))
	_, _ = c.Writer.Write(claudeRespData)

	return adaptor.DoResponseResult{
		Usage:      responsesResp.ToModelUsage(),
		UpstreamID: responsesResp.ID,
		AsyncUsage: responseNeedsAsyncUsage(&responsesResp),
	}, nil
}

// reasoningThinking returns the reasoning of a reasoning item of the Responses
// API: the texts of its reasoning content, or else the texts of its summary.
func reasoningThinking(item relaymodel.OutputItem) []string {
	var texts []string

	for _, content := range item.Content {
		switch content.Type {
		case relaymodel.ClaudeContentTypeText, "output_text", "reasoning_text":
			if content.Text != "" {
				texts = append(texts, content.Text)
			}
		}
	}

	if len(texts) > 0 {
		return texts
	}

	return reasoningSummaryText(item.Summary)
}

// responsesFunctionCallToClaudeToolUse converts a Responses function_call output item to a Claude tool_use block.
func responsesFunctionCallToClaudeToolUse(item relaymodel.OutputItem) relaymodel.ClaudeContent {
	id := item.CallID
	if id == "" {
		id = item.ID
	}

	input := map[string]any{}
	if args := item.Arguments.String(); args != "" {
		_ = utils.UnmarshalToolArguments(args, &input)
		if input == nil {
			input = map[string]any{}
		}
	}

	return relaymodel.ClaudeContent{
		Type:  relaymodel.ClaudeContentTypeToolUse,
		ID:    id,
		Name:  item.Name,
		Input: input,
	}
}

func responsesOutputHasFunctionCall(output []relaymodel.OutputItem) bool {
	for _, item := range output {
		if item.Type == relaymodel.InputItemTypeFunctionCall {
			return true
		}
	}

	return false
}

// responsesStopReasonToClaude maps a Responses result to a Claude stop_reason.
// Truncation wins over tool_use so a cut-off function call is not reported as
// a complete, executable tool invocation.
func responsesStopReasonToClaude(response *relaymodel.Response, hasToolUse bool) string {
	switch {
	case responseToChatFinishReason(response) == relaymodel.FinishReasonContentFilter:
		return relaymodel.ClaudeStopReasonRefusal
	case response.Status == relaymodel.ResponseStatusIncomplete:
		return relaymodel.ClaudeStopReasonMaxTokens
	case hasToolUse:
		return relaymodel.ClaudeStopReasonToolUse
	default:
		return relaymodel.ClaudeStopReasonEndTurn
	}
}

// ConvertResponsesToClaudeStreamResponse converts Responses API stream to Claude stream
func ConvertResponsesToClaudeStreamResponse(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ClaudeErrorHandler(resp)
	}

	defer resp.Body.Close()

	log := common.GetLogger(c)

	scanner := utils.NewStreamScanner(resp.Body, meta.OriginModel, meta.ActualModel)

	errorState := newResponsesStreamErrorState(meta, ClaudeError)

	var (
		pendingCreated *relaymodel.ResponseStreamEvent
		wroteStream    bool
		failed         bool
	)

	state := &claudeStreamState{
		meta: meta,
		c:    c,
	}

	// failStream ends the stream with an error event in place of message_stop.
	failStream := func(event *relaymodel.ResponseStreamEvent) {
		log.Error(
			"response stream failed after data was sent: " + responseStreamErrorMessage(event),
		)

		_ = render.ClaudeEventObjectData(c, "error", errorState.error(event))
	}

	for scanner.Scan() {
		data := scanner.Bytes()
		if !render.IsValidSSEData(data) {
			continue
		}

		data = render.ExtractSSEData(data)

		// Parse the stream event
		var event relaymodel.ResponseStreamEvent

		err := sonic.Unmarshal(data, &event)
		if err != nil {
			log.Error("error unmarshalling response stream: " + err.Error())
			continue
		}

		errorState.update(&event)

		if err := errorState.errorBeforeEvent(&event); err != nil {
			return errorState.result(), err
		}

		if event.Type == relaymodel.EventResponseFailed || event.Type == relaymodel.EventError {
			if wroteStream {
				failStream(&event)

				failed = true

				break
			}

			err, handled := errorState.handleFailure(&event)
			if handled && err == nil {
				continue
			}

			if handled {
				return errorState.result(), err
			}
		}

		if event.Type == relaymodel.EventResponseCreated && !wroteStream {
			pendingEvent := event
			pendingCreated = &pendingEvent
			continue
		}

		if pendingCreated != nil && !claudeResponseStreamEventWrites(event.Type) {
			continue
		}

		if pendingCreated != nil {
			state.handleResponseCreated(pendingCreated)

			wroteStream = true
			pendingCreated = nil
		}

		// Handle events
		switch event.Type {
		case relaymodel.EventResponseCreated:
			state.handleResponseCreated(&event)

			wroteStream = true
		case relaymodel.EventOutputItemAdded:
			state.handleOutputItemAdded(&event)
		case relaymodel.EventContentPartAdded:
			state.handleContentPartAdded(&event)
		case relaymodel.EventReasoningTextDelta, relaymodel.EventReasoningSummaryTextDelta:
			state.handleReasoningTextDelta(&event)
		case relaymodel.EventOutputTextDelta, relaymodel.EventRefusalDelta:
			state.handleOutputTextDelta(&event)
		case relaymodel.EventFunctionCallArgumentsDelta:
			state.handleFunctionCallArgumentsDelta(&event)
		case relaymodel.EventOutputItemDone:
			state.handleOutputItemDone(&event)
		case relaymodel.EventResponseCompleted,
			relaymodel.EventResponseIncomplete,
			relaymodel.EventResponseDone:
			state.handleResponseCompleted(&event)

			// The message is ended even when the stream did not start it.
			if event.Response != nil {
				wroteStream = true
			}
		}
	}

	// A stream that sent nothing to the client is reported as failed, so the
	// relay can retry the request: the response failed, the stream could not
	// be read, or the upstream ended it without a single event.
	if !wroteStream {
		if errorState.pendingFailure != nil {
			return errorState.result(), errorState.error(errorState.pendingFailure)
		}

		return errorState.result(), relaymodel.UnwrittenStreamError(meta.Mode, scanner.Err())
	}

	// A read failure or clean EOF before completion must not be reported to the
	// client as a completed stream. A response that already ended left the
	// message complete.
	if err := responseStreamCutError(
		scanner.Err(),
		errorState.responseEnded,
		wroteStream,
		failed,
	); err != nil {
		log.Error("error reading response stream: " + err.Error())

		_ = render.ClaudeEventObjectData(c, "error", streamReadError(meta, err))
	}

	return errorState.result(), nil
}

func claudeResponseStreamEventWrites(eventType string) bool {
	switch eventType {
	case relaymodel.EventOutputItemAdded,
		relaymodel.EventContentPartAdded,
		relaymodel.EventReasoningTextDelta,
		relaymodel.EventReasoningSummaryTextDelta,
		relaymodel.EventOutputTextDelta,
		relaymodel.EventRefusalDelta,
		relaymodel.EventFunctionCallArgumentsDelta,
		relaymodel.EventOutputItemDone,
		relaymodel.EventResponseCompleted,
		relaymodel.EventResponseIncomplete,
		relaymodel.EventResponseDone:
		return true
	default:
		return false
	}
}

// claudeStreamState manages state for Claude stream conversion
type claudeStreamState struct {
	messageID            string
	sentMessageStart     bool
	contentIndex         int
	currentContentType   string
	currentToolUseID     string
	currentToolUseName   string
	currentToolUseCallID string
	sawToolUse           bool
	meta                 *meta.Meta
	c                    *gin.Context
}

// handleResponseCreated handles response.created event for Claude
func (s *claudeStreamState) handleResponseCreated(event *relaymodel.ResponseStreamEvent) {
	if event.Response == nil {
		return
	}

	s.messageID = event.Response.ID
	s.sentMessageStart = true

	// Send message_start
	_ = render.ClaudeObjectData(s.c, relaymodel.ClaudeStreamResponse{
		Type: relaymodel.ClaudeStreamTypeMessageStart,
		Message: &relaymodel.ClaudeResponse{
			ID:      s.messageID,
			Type:    relaymodel.ClaudeTypeMessage,
			Role:    relaymodel.RoleAssistant,
			Model:   responseModelName(s.meta),
			Content: []relaymodel.ClaudeContent{},
		},
	})
}

// startBlock sends content_block_start for a block of the given type, unless a
// block of that type is already open. A block of another type is stopped first.
func (s *claudeStreamState) startBlock(block *relaymodel.ClaudeContent) {
	if s.currentContentType == block.Type {
		return
	}

	s.closeBlock()

	s.currentContentType = block.Type
	_ = render.ClaudeObjectData(s.c, relaymodel.ClaudeStreamResponse{
		Type:         relaymodel.ClaudeStreamTypeContentBlockStart,
		Index:        s.contentIndex,
		ContentBlock: block,
	})
}

// closeBlock sends content_block_stop for the open block, if there is one.
func (s *claudeStreamState) closeBlock() {
	if s.currentContentType == "" {
		return
	}

	_ = render.ClaudeObjectData(s.c, relaymodel.ClaudeStreamResponse{
		Type:  relaymodel.ClaudeStreamTypeContentBlockStop,
		Index: s.contentIndex,
	})

	s.contentIndex++
	s.currentContentType = ""
}

// handleOutputItemAdded handles response.output_item.added event for Claude
func (s *claudeStreamState) handleOutputItemAdded(event *relaymodel.ResponseStreamEvent) {
	if event.Item == nil || !s.sentMessageStart {
		return
	}

	// Track if this is a reasoning item
	switch event.Item.Type {
	case "reasoning":
		// Send content_block_start for thinking
		s.startBlock(&relaymodel.ClaudeContent{
			Type:     relaymodel.ClaudeContentTypeThinking,
			Thinking: "",
		})
	case relaymodel.InputItemTypeFunctionCall:
		s.sawToolUse = true
		s.currentToolUseID = event.Item.ID
		s.currentToolUseName = event.Item.Name
		s.currentToolUseCallID = event.Item.CallID
		// Every tool call is a block of its own: stop the block of a tool call
		// whose completion was not reported
		s.closeBlock()

		// Send content_block_start for tool_use
		s.startBlock(&relaymodel.ClaudeContent{
			Type:  relaymodel.ClaudeContentTypeToolUse,
			ID:    event.Item.CallID,
			Name:  event.Item.Name,
			Input: map[string]any{},
		})
	}
}

// handleFunctionCallArgumentsDelta handles response.function_call_arguments.delta event for Claude
func (s *claudeStreamState) handleFunctionCallArgumentsDelta(
	event *relaymodel.ResponseStreamEvent,
) {
	if event.Delta == "" || !s.sentMessageStart ||
		s.currentContentType != relaymodel.ClaudeContentTypeToolUse {
		return
	}

	// Send input_json_delta
	_ = render.ClaudeObjectData(s.c, relaymodel.ClaudeStreamResponse{
		Type:  relaymodel.ClaudeStreamTypeContentBlockDelta,
		Index: s.contentIndex,
		Delta: &relaymodel.ClaudeDelta{
			Type:        relaymodel.ClaudeDeltaTypeInputJSONDelta,
			PartialJSON: event.Delta,
		},
	})
}

// handleContentPartAdded handles response.content_part.added event for Claude
func (s *claudeStreamState) handleContentPartAdded(event *relaymodel.ResponseStreamEvent) {
	if event.Part == nil || !s.sentMessageStart {
		return
	}

	if event.Part.Type != "output_text" && event.Part.Type != "refusal" {
		return
	}

	// Send content_block_start for new text content
	s.startBlock(&relaymodel.ClaudeContent{
		Type: relaymodel.ClaudeContentTypeText,
		Text: "",
	})
}

// handleReasoningTextDelta handles response.reasoning_text.delta and
// response.reasoning_summary_text.delta events for Claude
func (s *claudeStreamState) handleReasoningTextDelta(event *relaymodel.ResponseStreamEvent) {
	if event.Delta == "" || !s.sentMessageStart {
		return
	}

	// A stream that sends the delta without the event that introduces the
	// reasoning still has a block to write it into
	s.startBlock(&relaymodel.ClaudeContent{
		Type:     relaymodel.ClaudeContentTypeThinking,
		Thinking: "",
	})

	_ = render.ClaudeObjectData(s.c, relaymodel.ClaudeStreamResponse{
		Type:  relaymodel.ClaudeStreamTypeContentBlockDelta,
		Index: s.contentIndex,
		Delta: &relaymodel.ClaudeDelta{
			Type:     relaymodel.ClaudeDeltaTypeThinkingDelta,
			Thinking: event.Delta,
		},
	})
}

// handleOutputTextDelta handles response.output_text.delta and response.refusal.delta events for Claude
func (s *claudeStreamState) handleOutputTextDelta(event *relaymodel.ResponseStreamEvent) {
	if event.Delta == "" || !s.sentMessageStart {
		return
	}

	// A stream that sends the delta without the events that introduce the
	// output item and the part still has a block to write it into
	s.startBlock(&relaymodel.ClaudeContent{
		Type: relaymodel.ClaudeContentTypeText,
		Text: "",
	})

	_ = render.ClaudeObjectData(s.c, relaymodel.ClaudeStreamResponse{
		Type:  relaymodel.ClaudeStreamTypeContentBlockDelta,
		Index: s.contentIndex,
		Delta: &relaymodel.ClaudeDelta{
			Type: relaymodel.ClaudeDeltaTypeTextDelta,
			Text: event.Delta,
		},
	})
}

// handleOutputItemDone handles response.output_item.done event for Claude
func (s *claudeStreamState) handleOutputItemDone(event *relaymodel.ResponseStreamEvent) {
	if event.Item == nil || !s.sentMessageStart {
		return
	}

	// For a tool_use block, reset the state the block was carried in
	if event.Item.Type == relaymodel.InputItemTypeFunctionCall &&
		s.currentContentType == relaymodel.ClaudeContentTypeToolUse {
		s.currentToolUseID = ""
		s.currentToolUseName = ""
		s.currentToolUseCallID = ""
	}

	// Only an item that reports output has a block to stop: the completion of
	// a built-in tool call arrives the same way, without a block of its own.
	s.closeBlock()
}

// handleResponseCompleted handles response.completed/incomplete/done event for Claude
func (s *claudeStreamState) handleResponseCompleted(event *relaymodel.ResponseStreamEvent) {
	if event.Response == nil {
		return
	}

	// A block whose item was not reported as done is stopped before the message ends
	s.closeBlock()

	// Send message_delta with stop reason
	stopReason := responsesStopReasonToClaude(
		event.Response,
		s.sawToolUse || responsesOutputHasFunctionCall(event.Response.Output),
	)

	messageDelta := relaymodel.ClaudeStreamResponse{
		Type: relaymodel.ClaudeStreamTypeMessageDelta,
		Delta: &relaymodel.ClaudeDelta{
			StopReason: &stopReason,
		},
		// Claude clients read the usage of message_delta without checking for it
		Usage: responseStreamUsage(event.Response.Usage).ToClaudeUsage().ToStreamUsage(),
	}

	_ = render.ClaudeObjectData(s.c, messageDelta)

	// Send message_stop
	_ = render.ClaudeObjectData(s.c, relaymodel.ClaudeStreamResponse{
		Type: relaymodel.ClaudeStreamTypeMessageStop,
	})
}
