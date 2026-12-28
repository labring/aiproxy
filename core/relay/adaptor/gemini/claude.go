package gemini

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
	"github.com/labring/aiproxy/core/relay/utils"
)

func ConvertClaudeRequest(meta *meta.Meta, req *http.Request) (adaptor.ConvertResult, error) {
	cfg, err := loadConfig(meta)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return convertClaudeRequest(meta, req, cfg)
}

func (a *Adaptor) convertClaudeRequest(
	meta *meta.Meta,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	cfg, err := a.loadConfig(meta)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return convertClaudeRequest(meta, req, cfg)
}

func convertClaudeRequest(
	meta *meta.Meta,
	req *http.Request,
	adaptorConfig Config,
) (adaptor.ConvertResult, error) {
	textRequest, err := openai.ConvertClaudeRequestModel(meta, req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	// Gemini documents topK, which the OpenAI-shaped conversion leaves out.
	if err := openai.ForwardClaudeTopK(req)(textRequest); err != nil {
		return adaptor.ConvertResult{}, err
	}

	textRequest.Model = meta.ActualModel
	meta.Set("stream", textRequest.Stream)

	disableAutoImageURLToBase64 := autoImageURLToBase64Disabled(meta, adaptorConfig)

	systemContent, contents, imageTasks, _, _ := buildContents(
		textRequest,
		!disableAutoImageURLToBase64,
		false,
		false,
	)

	// Process image tasks concurrently
	if len(imageTasks) > 0 {
		if err := processImageTasks(
			req.Context(),
			imageTasks,
		); err != nil {
			common.GetLoggerFromReq(req).Warnf("process gemini image tasks failed: %v", err)
		}
	}

	config := buildGenerationConfig(meta, req, textRequest, textRequest)

	// Build actual request
	geminiRequest := relaymodel.GeminiChatRequest{
		Contents:          contents,
		SystemInstruction: systemContent,
		SafetySettings:    buildSafetySettings(adaptorConfig.Safety),
		GenerationConfig:  config,
		Tools:             buildTools(textRequest),
		ToolConfig:        buildToolConfig(textRequest),
	}

	data, err := utils.SortedRequestJSON.Marshal(geminiRequest)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return adaptor.ConvertResult{
		Header: http.Header{
			"Content-Type":   {"application/json"},
			"Content-Length": {strconv.Itoa(len(data))},
		},
		Body: bytes.NewReader(data),
	}, nil
}

// ClaudeHandler handles non-streaming Gemini responses and converts them to Claude format
func ClaudeHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ClaudeErrorHandler(resp)
	}

	defer resp.Body.Close()

	var geminiResponse relaymodel.GeminiChatResponse

	err := utils.NewToolResponseDecoder(resp.Body).Decode(&geminiResponse)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperAnthropicError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	// An error the upstream sends with HTTP 200 is reported as one, so that the
	// relay retries the request.
	if geminiResponse.Error != nil {
		statusCode, e := errorWithoutStatus(*geminiResponse.Error)

		return adaptor.DoResponseResult{}, ClaudeError(statusCode, e)
	}

	// Convert Gemini response to Claude response
	claudeResponse := geminiResponse2Claude(meta, &geminiResponse)

	// Bill from the upstream usage: promptTokenCount already includes cached tokens
	modelUsage := responseUsage(meta, &geminiResponse)

	// A response without a usage reports the usage that is billed
	if geminiResponse.UsageMetadata == nil {
		claudeResponse.Usage.FromModelUsage(modelUsage)
	}

	jsonResponse, err := sonic.Marshal(claudeResponse)
	if err != nil {
		return adaptor.DoResponseResult{Usage: modelUsage},
			relaymodel.WrapperAnthropicError(
				err,
				"marshal_response_body_failed",
				http.StatusInternalServerError,
			)
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(jsonResponse)))
	_, _ = c.Writer.Write(jsonResponse)

	modelUsage.WebSearchCount = model.ZeroNullInt64(geminiResponse.GetWebSearchCount())

	return adaptor.DoResponseResult{Usage: modelUsage}, nil
}

// ClaudeStreamHandler handles streaming Gemini responses and converts them to Claude format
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

	scanner := utils.NewStreamScanner(resp.Body, meta.ActualModel)

	var (
		messageID           = "msg_" + common.ShortUUID()
		usage               model.Usage
		outputText          strings.Builder
		webSearchQueries    = map[string]struct{}{}
		webSearchGrounded   bool
		webSearchGemini3    = isGemini3Meta(meta)
		stopReason          string
		hasToolUse          bool
		currentContentIndex = -1
		currentContentType  = ""
		thinkingSignature   string
		sentMessageStart    = false
		failed              bool
		finished            bool
		toolCallsBuffer     = make(map[int]*relaymodel.ClaudeContent)
	)

	// Helper function to close current content block
	closeCurrentBlock := func() {
		if thinkingSignature != "" {
			_ = render.ClaudeObjectData(c, relaymodel.ClaudeStreamResponse{
				Type:  relaymodel.ClaudeStreamTypeContentBlockDelta,
				Index: currentContentIndex,
				Delta: &relaymodel.ClaudeDelta{
					Type:      "signature_delta",
					Signature: thinkingSignature,
				},
			})
			thinkingSignature = ""
		}

		if currentContentIndex >= 0 {
			_ = render.ClaudeObjectData(c, relaymodel.ClaudeStreamResponse{
				Type:  relaymodel.ClaudeStreamTypeContentBlockStop,
				Index: currentContentIndex,
			})
		}
	}

	for scanner.Scan() {
		data := scanner.Bytes()
		if !render.IsValidSSEData(data) {
			continue
		}

		data = render.ExtractSSEData(data)
		if render.IsSSEDone(data) {
			break
		}

		var geminiResponse relaymodel.GeminiChatResponse

		err := utils.UnmarshalToolResponse(data, &geminiResponse)
		if err != nil {
			log.Error("error unmarshalling stream response: " + err.Error())
			continue
		}

		if geminiResponse.Error != nil {
			statusCode, e := errorWithoutStatus(*geminiResponse.Error)
			streamErr := ClaudeError(statusCode, e)
			// before any output, return the error so the relay can retry
			if !sentMessageStart {
				return adaptor.DoResponseResult{}, streamErr
			}

			// the upstream failed mid-stream: pass the error on
			// instead of ending the stream as a success
			log.Errorf("response error: %+v", streamErr)
			closeCurrentBlock()

			_ = render.ClaudeEventObjectData(c, "error", streamErr)
			failed = true

			break
		}

		firstChunk := !sentMessageStart

		// Send message_start event (only once)
		if firstChunk {
			sentMessageStart = true

			messageStartResp := relaymodel.ClaudeStreamResponse{
				Type: relaymodel.ClaudeStreamTypeMessageStart,
				Message: &relaymodel.ClaudeResponse{
					ID:      messageID,
					Type:    "message",
					Role:    relaymodel.RoleAssistant,
					Model:   meta.ActualModel,
					Content: []relaymodel.ClaudeContent{},
				},
			}

			// Add initial usage if available
			if geminiResponse.UsageMetadata != nil {
				claudeUsage := geminiResponse.UsageMetadata.ToUsage().ToClaudeUsage()
				messageStartResp.Message.Usage = claudeUsage
			}

			_ = render.ClaudeObjectData(c, messageStartResp)

			// Send ping event
			_ = render.ClaudeObjectData(c, relaymodel.ClaudeStreamResponse{Type: "ping"})
		}

		trackStreamUsage(&usage, &outputText, &geminiResponse)

		trackGeminiWebSearch(
			&geminiResponse,
			webSearchQueries,
			&webSearchGrounded,
			&webSearchGemini3,
		)

		if geminiResponse.IsPromptBlocked() {
			stopReason = relaymodel.ClaudeStopReasonRefusal

			if firstChunk {
				finished = true
			}
		}

		// Process each candidate
		for _, candidate := range common.NonNil(geminiResponse.Candidates) {
			// Handle finish reason
			if candidate.FinishReason != "" {
				stopReason = geminiFinishReason2Claude(candidate.FinishReason)
				// a finish reason ends the answer: a read failure after it
				// leaves the answer complete
				finished = true
			}

			// Process content parts
			for _, part := range common.NonNil(candidate.Content.Parts) {
				switch {
				case part.Thought:
					// Handle thinking content
					if currentContentType != relaymodel.ClaudeContentTypeThinking {
						closeCurrentBlock()

						currentContentIndex++
						currentContentType = relaymodel.ClaudeContentTypeThinking

						_ = render.ClaudeObjectData(c, relaymodel.ClaudeStreamResponse{
							Type:  relaymodel.ClaudeStreamTypeContentBlockStart,
							Index: currentContentIndex,
							ContentBlock: &relaymodel.ClaudeContent{
								Type:     relaymodel.ClaudeContentTypeThinking,
								Thinking: "",
							},
						})
					}

					if part.ThoughtSignature != "" {
						thinkingSignature = part.ThoughtSignature
					}

					_ = render.ClaudeObjectData(c, relaymodel.ClaudeStreamResponse{
						Type:  relaymodel.ClaudeStreamTypeContentBlockDelta,
						Index: currentContentIndex,
						Delta: &relaymodel.ClaudeDelta{
							Type:     "thinking_delta",
							Thinking: part.Text,
						},
					})
				case part.Text != "":
					// Handle text content
					if currentContentType != relaymodel.ClaudeContentTypeText {
						closeCurrentBlock()

						currentContentIndex++
						currentContentType = relaymodel.ClaudeContentTypeText

						_ = render.ClaudeObjectData(c, relaymodel.ClaudeStreamResponse{
							Type:  relaymodel.ClaudeStreamTypeContentBlockStart,
							Index: currentContentIndex,
							ContentBlock: &relaymodel.ClaudeContent{
								Type: relaymodel.ClaudeContentTypeText,
								Text: "",
							},
						})
					}

					_ = render.ClaudeObjectData(c, relaymodel.ClaudeStreamResponse{
						Type:  relaymodel.ClaudeStreamTypeContentBlockDelta,
						Index: currentContentIndex,
						Delta: &relaymodel.ClaudeDelta{
							Type: "text_delta",
							Text: part.Text,
						},
					})
				case part.FunctionCall != nil:
					hasToolUse = true
					// Handle tool/function calls
					closeCurrentBlock()

					currentContentIndex++
					currentContentType = relaymodel.ClaudeContentTypeToolUse

					toolContent := &relaymodel.ClaudeContent{
						Type:      relaymodel.ClaudeContentTypeToolUse,
						ID:        openai.CallID(),
						Name:      part.FunctionCall.Name,
						Input:     part.FunctionCall.Args,
						Signature: part.ThoughtSignature,
					}
					toolCallsBuffer[currentContentIndex] = toolContent

					// Send content_block_start for tool use
					_ = render.ClaudeObjectData(c, relaymodel.ClaudeStreamResponse{
						Type:         relaymodel.ClaudeStreamTypeContentBlockStart,
						Index:        currentContentIndex,
						ContentBlock: toolContent,
					})

					// Send tool arguments as delta
					args, _ := sonic.MarshalString(part.FunctionCall.Args)
					_ = render.ClaudeObjectData(c, relaymodel.ClaudeStreamResponse{
						Type:  relaymodel.ClaudeStreamTypeContentBlockDelta,
						Index: currentContentIndex,
						Delta: &relaymodel.ClaudeDelta{
							Type:        "input_json_delta",
							PartialJSON: args,
						},
					})
				}
			}
		}
	}

	// A stream that sent nothing to the client is reported as failed, so the
	// relay can retry the request: it could not be read, or the upstream ended
	// it without a single event.
	if !sentMessageStart {
		return adaptor.DoResponseResult{}, relaymodel.UnwrittenStreamError(meta.Mode, scanner.Err())
	}

	// A read failure must not be reported to the client as a completed stream,
	// and neither must a clean EOF before the finishReason that ends the
	// answer. A stream that already failed or ended has nothing to report.
	if err := streamEndErr(scanner.Err(), sentMessageStart, finished, failed); err != nil {
		log.Error("error reading stream: " + err.Error())

		closeCurrentBlock()

		_ = render.ClaudeEventObjectData(c, "error", readError(meta, err))
		failed = true
	}

	usage.WebSearchCount = model.ZeroNullInt64(
		geminiWebSearchCount(webSearchQueries, webSearchGrounded, webSearchGemini3),
	)

	usage = openai.CompleteStreamUsage(
		usage,
		int64(meta.RequestUsage.InputTokens),
		outputText.String(),
		meta.ActualModel,
	)

	if failed {
		// the stream already ended with an error event
		return adaptor.DoResponseResult{Usage: usage}, nil
	}

	// Close the last open content block
	closeCurrentBlock()

	claudeUsage := relaymodel.ClaudeFromModelUsage(usage)

	if hasToolUse && (stopReason == "" || stopReason == relaymodel.ClaudeStopReasonEndTurn) {
		stopReason = relaymodel.ClaudeStopReasonToolUse
	}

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
		Type: "message_stop",
	})

	return adaptor.DoResponseResult{Usage: usage}, nil
}

// geminiResponse2Claude converts a Gemini response to Claude format
func geminiResponse2Claude(
	meta *meta.Meta,
	response *relaymodel.GeminiChatResponse,
) *relaymodel.ClaudeResponse {
	claudeResponse := relaymodel.ClaudeResponse{
		ID:           "msg_" + common.ShortUUID(),
		Type:         "message",
		Role:         relaymodel.RoleAssistant,
		Model:        meta.OriginModel,
		Content:      []relaymodel.ClaudeContent{},
		StopReason:   "",
		StopSequence: nil,
	}

	// Convert usage
	if response.UsageMetadata != nil {
		usage := response.UsageMetadata.ToUsage()
		claudeResponse.Usage = usage.ToClaudeUsage()
	}

	// Convert content from candidates
	for _, candidate := range response.Candidates {
		if candidate == nil {
			continue
		}

		// Map finish reason
		claudeResponse.StopReason = geminiFinishReason2Claude(candidate.FinishReason)

		// Extract content
		for _, part := range candidate.Content.Parts {
			if part == nil {
				continue
			}

			if part.FunctionCall != nil {
				if claudeResponse.StopReason == relaymodel.ClaudeStopReasonEndTurn {
					claudeResponse.StopReason = relaymodel.ClaudeStopReasonToolUse
				}
				// Convert function call to tool use
				claudeResponse.Content = append(claudeResponse.Content, relaymodel.ClaudeContent{
					Type:      relaymodel.ClaudeContentTypeToolUse,
					ID:        openai.CallID(),
					Name:      part.FunctionCall.Name,
					Input:     part.FunctionCall.Args,
					Signature: part.ThoughtSignature,
				})
			} else if part.Text != "" {
				if part.Thought {
					// Add thinking content
					claudeResponse.Content = append(
						claudeResponse.Content,
						relaymodel.ClaudeContent{
							Type:      relaymodel.ClaudeContentTypeThinking,
							Thinking:  part.Text,
							Signature: part.ThoughtSignature,
						},
					)
				} else {
					// Add text content
					claudeResponse.Content = append(
						claudeResponse.Content,
						relaymodel.ClaudeContent{
							Type: relaymodel.ClaudeContentTypeText,
							Text: part.Text,
						},
					)
				}
			}
		}
	}

	if response.IsPromptBlocked() {
		claudeResponse.StopReason = relaymodel.ClaudeStopReasonRefusal
	}

	// If no content was added, ensure at least an empty text block
	// This can happen when Gemini returns empty content after receiving a tool result,
	// indicating it has nothing more to add beyond the tool's response
	if len(claudeResponse.Content) == 0 {
		claudeResponse.Content = append(claudeResponse.Content, relaymodel.ClaudeContent{
			Type: relaymodel.ClaudeContentTypeText,
			Text: "",
		})
	}

	return &claudeResponse
}

// geminiFinishReason2Claude converts Gemini finish reason to Claude stop reason
func geminiFinishReason2Claude(reason string) string {
	switch reason {
	case relaymodel.GeminiFinishReasonStop:
		return relaymodel.ClaudeStopReasonEndTurn
	case relaymodel.GeminiFinishReasonSafety,
		relaymodel.GeminiFinishReasonRecitation,
		relaymodel.GeminiFinishReasonBlocklist,
		relaymodel.GeminiFinishReasonProhibitedContent,
		relaymodel.GeminiFinishReasonSPII,
		relaymodel.GeminiFinishReasonImageSafety,
		relaymodel.GeminiFinishReasonImageProhibitedContent,
		relaymodel.GeminiFinishReasonImageRecitation:
		return relaymodel.ClaudeStopReasonRefusal
	case relaymodel.GeminiFinishReasonMaxTokens:
		return relaymodel.ClaudeStopReasonMaxTokens
	case relaymodel.GeminiFinishReasonToolCalls, relaymodel.GeminiFinishReasonFunctionCall:
		return relaymodel.ClaudeStopReasonToolUse
	default:
		return relaymodel.ClaudeStopReasonEndTurn
	}
}
