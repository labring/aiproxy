package anthropic

import (
	"bytes"
	"fmt"
	"math"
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

// ConvertGeminiRequest converts a Gemini native request to Claude format
func ConvertGeminiRequest(
	meta *meta.Meta,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	claudeReq, err := ConvertGeminiRequestToStruct(meta, req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	// Tool schemas, tool inputs and tool result strings are Go maps: sorted
	// keys keep the body identical across identical requests.
	data, err := utils.SortedRequestJSON.Marshal(claudeReq)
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

func ConvertGeminiRequestToStruct(
	meta *meta.Meta,
	req *http.Request,
) (*relaymodel.ClaudeRequest, error) {
	resolvedModel := ResolveModelName(meta.OriginModel, meta.ActualModel)

	// Parse Gemini request
	geminiReq, err := utils.UnmarshalGeminiChatRequest(req)
	if err != nil {
		return nil, err
	}

	caps := utils.ClaudeCapabilitiesFor(resolvedModel)
	tools := convertGeminiTools(geminiReq)

	choice := convertGeminiToolConfig(geminiReq, len(tools) > 0)

	choiceType, _ := choice["type"].(string)
	if err := validateToolChoice(resolvedModel, caps, choiceType); err != nil {
		return nil, err
	}

	// Convert to Claude format
	claudeReq := relaymodel.ClaudeRequest{
		Model:     meta.ActualModel,
		MaxTokens: caps.DefaultMaxTokens,
		Tools:     tools,
		Messages:  []relaymodel.ClaudeMessage{},
		System:    convertGeminiSystemInstruction(geminiReq),
	}

	// Check if this is a streaming request by checking the URL path
	// URL format: /v1beta/models/{model}:streamGenerateContent
	if utils.IsGeminiStreamRequest(req.URL.Path) {
		claudeReq.Stream = true
	}

	// Convert contents to messages
	toolCallMap := make(map[string][]string)
	for i, content := range geminiReq.Contents {
		msg := convertGeminiContent(content, i, toolCallMap)
		if len(msg.Content) == 0 {
			continue
		}

		if len(claudeReq.Messages) > 0 {
			lastMsg := &claudeReq.Messages[len(claudeReq.Messages)-1]
			if lastMsg.Role == msg.Role {
				lastMsg.Content = append(lastMsg.Content, msg.Content...)
				continue
			}
		}

		claudeReq.Messages = append(claudeReq.Messages, msg)
	}

	// Convert generation config
	if geminiReq.GenerationConfig != nil {
		if geminiReq.GenerationConfig.Temperature != nil {
			claudeReq.Temperature = geminiReq.GenerationConfig.Temperature
		}

		if geminiReq.GenerationConfig.TopP != nil {
			claudeReq.TopP = geminiReq.GenerationConfig.TopP
		}

		if topK := geminiReq.GenerationConfig.TopK; topK > 0 && topK <= math.MaxInt32 {
			claudeReq.TopK = int(topK)
		}

		if geminiReq.GenerationConfig.MaxOutputTokens != nil {
			claudeReq.MaxTokens = *geminiReq.GenerationConfig.MaxOutputTokens
		}

		claudeReq.StopSequences = geminiReq.GenerationConfig.StopSequences
	}

	maxTokensWithoutThinking := claudeReq.MaxTokens

	reasoning := utils.ParseGeminiReasoning(nil)
	if geminiReq.GenerationConfig != nil {
		reasoning = utils.ParseGeminiReasoning(geminiReq.GenerationConfig.ThinkingConfig)
	}

	caps.ApplyReasoning(
		&claudeReq.MaxTokens,
		&claudeReq.Thinking,
		&claudeReq.OutputConfig,
		reasoning,
	)

	if choice != nil {
		claudeReq.ToolChoice = choice
	}

	applyThinkingConstraints(&claudeReq, choiceType, maxTokensWithoutThinking)
	applySamplingConstraints(caps, &claudeReq)

	return &claudeReq, nil
}

// stopReasonClaude2Gemini maps a Claude stop reason to a Gemini finish reason,
// mirroring stopReasonClaude2OpenAI so a refusal or a context-window cut-off is
// not reported as a normal STOP.
func stopReasonClaude2Gemini(reason string) string {
	switch reason {
	case relaymodel.ClaudeStopReasonMaxTokens, relaymodel.ClaudeStopReasonContextLimit:
		return relaymodel.GeminiFinishReasonMaxTokens
	case relaymodel.ClaudeStopReasonRefusal:
		return relaymodel.GeminiFinishReasonSafety
	default:
		return relaymodel.GeminiFinishReasonStop
	}
}

// ConvertClaudeToGeminiResponse converts Claude response to Gemini format
func ConvertClaudeToGeminiResponse(
	meta *meta.Meta,
	claudeResp *relaymodel.ClaudeResponse,
) *relaymodel.GeminiChatResponse {
	geminiResp := &relaymodel.GeminiChatResponse{
		ModelVersion: meta.ActualModel,
		Candidates:   []*relaymodel.GeminiChatCandidate{},
	}

	// Convert usage
	if claudeResp.Usage.InputTokens > 0 || claudeResp.Usage.OutputTokens > 0 {
		usage := claudeResp.Usage.ToGeminiUsage()
		geminiResp.UsageMetadata = &usage
	}

	// Create candidate
	candidate := &relaymodel.GeminiChatCandidate{
		Index: 0,
		Content: relaymodel.GeminiChatContent{
			Role:  relaymodel.GeminiRoleModel,
			Parts: []*relaymodel.GeminiPart{},
		},
	}

	// Convert stop reason
	candidate.FinishReason = stopReasonClaude2Gemini(claudeResp.StopReason)

	// Convert content
	for _, content := range claudeResp.Content {
		switch content.Type {
		case relaymodel.ClaudeContentTypeText:
			if content.Text != "" {
				candidate.Content.Parts = append(candidate.Content.Parts, &relaymodel.GeminiPart{
					Text: content.Text,
				})
			}
		case relaymodel.ClaudeContentTypeThinking:
			if content.Thinking != "" {
				candidate.Content.Parts = append(candidate.Content.Parts, &relaymodel.GeminiPart{
					Text:    content.Thinking,
					Thought: true,
				})
			}
		case relaymodel.ClaudeContentTypeToolUse:
			if inputMap, ok := content.Input.(map[string]any); ok {
				candidate.Content.Parts = append(candidate.Content.Parts, &relaymodel.GeminiPart{
					FunctionCall: &relaymodel.GeminiFunctionCall{
						Name: content.Name,
						Args: inputMap,
					},
				})
			}
		}
	}

	geminiResp.Candidates = append(geminiResp.Candidates, candidate)

	return geminiResp
}

// GeminiHandler handles non-streaming responses and converts them to Gemini format
func GeminiHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, GeminiErrorHandler(resp)
	}

	defer resp.Body.Close()

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperGeminiError(
			err,
			http.StatusInternalServerError,
		)
	}

	var claudeResp relaymodel.ClaudeResponse
	if err := sonic.Unmarshal(respBody, &claudeResp); err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperGeminiError(
			err,
			http.StatusInternalServerError,
		)
	}

	// An error the upstream sends in the body of a response with HTTP 200 is
	// reported as one, so that the relay retries the request.
	if statusCode, e := ResponseError(respBody, &claudeResp); e != nil {
		return adaptor.DoResponseResult{}, GeminiError(statusCode, *e)
	}

	// A response that reports no usage is billed from the request and its text.
	if claudeResp.Usage == (relaymodel.ClaudeUsage{}) {
		claudeResp.Usage.FromModelUsage(
			openai.ResponseText2Usage(
				responseText(&claudeResp),
				meta.ActualModel,
				int64(meta.RequestUsage.InputTokens),
			).ToModelUsage(),
		)
	}

	geminiResp := ConvertClaudeToGeminiResponse(meta, &claudeResp)

	jsonResponse, err := sonic.Marshal(geminiResp)
	if err != nil {
		responseErr := relaymodel.WrapperGeminiError(err, http.StatusInternalServerError)

		return adaptor.DoResponseResult{
			Usage: claudeResp.Usage.ToOpenAIUsage().ToModelUsage(),
		}, responseErr
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(jsonResponse)))

	_, _ = c.Writer.Write(jsonResponse)

	return adaptor.DoResponseResult{
		Usage:      claudeResp.Usage.ToOpenAIUsage().ToModelUsage(),
		UpstreamID: claudeResp.ID,
	}, nil
}

// GeminiStreamHandler handles streaming responses and converts them to Gemini format
func GeminiStreamHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, GeminiErrorHandler(resp)
	}

	defer resp.Body.Close()

	log := common.GetLogger(c)

	scanner := utils.NewStreamScanner(resp.Body, meta.ActualModel)

	usage := model.Usage{}
	outputText := strings.Builder{}
	upstreamID := ""
	writed := false
	finished := false
	failed := false

	streamState := NewGeminiStreamState()

	for scanner.Scan() {
		data := scanner.Bytes()
		if !render.IsValidSSEData(data) {
			continue
		}

		data = render.ExtractSSEData(data)
		if render.IsSSEDone(data) {
			break
		}

		var claudeResp relaymodel.ClaudeStreamResponse
		if err := sonic.Unmarshal(data, &claudeResp); err != nil {
			log.Error("error unmarshalling stream response: " + err.Error())
			continue
		}

		if claudeResp.Type == "error" {
			// The event arrived in the body of a response with HTTP 200, so
			// the status the type calls for is derived the same way as the
			// one of a non-stream error body.
			streamErr := GeminiErrorHandlerWithBody(http.StatusOK, data)
			if !writed {
				return adaptor.DoResponseResult{
					Usage:      usage,
					UpstreamID: upstreamID,
				}, streamErr
			}

			log.Errorf("response error: %+v", streamErr)
			_ = render.GeminiObjectData(c, streamErr)
			failed = true

			break
		}

		if claudeResp.Message != nil && claudeResp.Message.ID != "" && upstreamID == "" {
			upstreamID = claudeResp.Message.ID
		}

		// message_stop ends the message, also when no message_delta carried a
		// stop reason: the end of the stream after it leaves the answer complete.
		if claudeResp.Type == relaymodel.ClaudeStreamTypeMessageStop {
			finished = true
		}

		// Convert to Gemini stream format
		geminiResp := streamState.ConvertClaudeStreamToGemini(
			meta,
			&claudeResp,
		)
		if geminiResp != nil {
			_ = render.GeminiObjectData(c, geminiResp)
			writed = true

			for _, candidate := range geminiResp.Candidates {
				if candidate.FinishReason != "" {
					finished = true
				}
			}

			if geminiResp.UsageMetadata != nil {
				usage = geminiResp.UsageMetadata.ToModelUsage()
			}

			if billed, ok := streamState.BilledUsage(); ok {
				usage = billed
			}
		}

		// The output is counted for as long as the stream reports no usage
		// with a total, so that a stream that reports none is still counted.
		if usage.TotalTokens == 0 && claudeResp.Delta != nil {
			outputText.WriteString(claudeResp.Delta.Text)
			outputText.WriteString(claudeResp.Delta.Thinking)
		}
	}

	// A stream that sent nothing to the client is reported as failed, so the
	// relay can retry the request: it could not be read, or the upstream ended
	// it without a single event.
	if !writed {
		return adaptor.DoResponseResult{}, relaymodel.UnwrittenStreamError(meta.Mode, scanner.Err())
	}

	// A read failure (e.g. the upstream connection dropped) must not be
	// reported to the client as a completed stream, and neither must a clean
	// EOF before the stream finishes.
	if err := streamCutError(scanner.Err(), finished); err != nil && !failed {
		log.Error("error reading stream: " + err.Error())

		// the upstream failed mid-stream: pass the error on instead of ending
		// the stream as a success
		_ = render.GeminiObjectData(c, relaymodel.WrapperError(
			meta.Mode,
			http.StatusBadGateway,
			err,
			relaymodel.WithType(relaymodel.ErrorTypeUpstream),
		))
	}

	usage = openai.CompleteStreamUsage(
		usage,
		int64(meta.RequestUsage.InputTokens),
		outputText.String(),
		meta.ActualModel,
	)

	return adaptor.DoResponseResult{
		Usage:      usage,
		UpstreamID: upstreamID,
	}, nil
}

// GeminiStreamState maintains state during streaming response conversion
type GeminiStreamState struct {
	CurrentToolName string
	CurrentToolID   string
	CurrentToolArgs strings.Builder
	usage           *relaymodel.ClaudeUsage
}

// BilledUsage returns the latest usage, including cache creation and web search.
func (s *GeminiStreamState) BilledUsage() (model.Usage, bool) {
	if s.usage == nil {
		return model.Usage{}, false
	}

	return s.usage.ToOpenAIUsage().ToModelUsage(), true
}

func NewGeminiStreamState() *GeminiStreamState {
	return &GeminiStreamState{}
}

func (s *GeminiStreamState) ConvertClaudeStreamToGemini(
	meta *meta.Meta,
	claudeResp *relaymodel.ClaudeStreamResponse,
) *relaymodel.GeminiChatResponse {
	geminiResp := &relaymodel.GeminiChatResponse{
		ModelVersion: meta.ActualModel,
		Candidates:   []*relaymodel.GeminiChatCandidate{},
	}

	candidate := &relaymodel.GeminiChatCandidate{
		Index: 0,
		Content: relaymodel.GeminiChatContent{
			Role:  relaymodel.GeminiRoleModel,
			Parts: []*relaymodel.GeminiPart{},
		},
	}

	switch claudeResp.Type {
	case relaymodel.ClaudeStreamTypeMessageStart:
		if claudeResp.Message != nil {
			s.usage = new(claudeResp.Message.Usage)

			usage := s.usage.ToGeminiUsage()
			if usage.PromptTokenCount > 0 {
				geminiResp.UsageMetadata = &relaymodel.GeminiUsageMetadata{
					PromptTokenCount:        usage.PromptTokenCount,
					CachedContentTokenCount: usage.CachedContentTokenCount,
				}
			}
		}

		return geminiResp

	case relaymodel.ClaudeStreamTypeContentBlockDelta:
		if claudeResp.Delta != nil {
			switch {
			case claudeResp.Delta.Type == relaymodel.ClaudeDeltaTypeTextDelta && claudeResp.Delta.Text != "":
				candidate.Content.Parts = append(candidate.Content.Parts, &relaymodel.GeminiPart{
					Text: claudeResp.Delta.Text,
				})
			case claudeResp.Delta.Type == relaymodel.ClaudeDeltaTypeThinkingDelta && claudeResp.Delta.Thinking != "":
				candidate.Content.Parts = append(candidate.Content.Parts, &relaymodel.GeminiPart{
					Text:    claudeResp.Delta.Thinking,
					Thought: true,
				})
			case claudeResp.Delta.Type == relaymodel.ClaudeDeltaTypeInputJSONDelta && claudeResp.Delta.PartialJSON != "":
				s.CurrentToolArgs.WriteString(claudeResp.Delta.PartialJSON)
				return nil
			}
		}

	case relaymodel.ClaudeStreamTypeContentBlockStart:
		if claudeResp.ContentBlock != nil {
			if claudeResp.ContentBlock.Type == relaymodel.ClaudeContentTypeToolUse {
				s.CurrentToolName = claudeResp.ContentBlock.Name
				s.CurrentToolID = claudeResp.ContentBlock.ID
				s.CurrentToolArgs.Reset()

				// If input is already provided (non-streaming case sometimes), use it
				if inputMap, ok := claudeResp.ContentBlock.Input.(map[string]any); ok &&
					len(inputMap) > 0 {
					inputJSON, _ := sonic.MarshalString(inputMap)
					s.CurrentToolArgs.WriteString(inputJSON)
				}

				return nil
			}
		}

	case relaymodel.ClaudeStreamTypeContentBlockStop:
		if s.CurrentToolName != "" {
			argsStr := s.CurrentToolArgs.String()

			args := make(map[string]any)
			if argsStr != "" {
				_ = utils.UnmarshalToolArguments(argsStr, &args)
			}

			candidate.Content.Parts = append(candidate.Content.Parts, &relaymodel.GeminiPart{
				FunctionCall: &relaymodel.GeminiFunctionCall{
					Name: s.CurrentToolName,
					Args: args,
				},
			})

			s.CurrentToolName = ""
			s.CurrentToolID = ""
			s.CurrentToolArgs.Reset()
		} else {
			return nil
		}

	case relaymodel.ClaudeStreamTypeMessageDelta:
		if claudeResp.Delta != nil && claudeResp.Delta.StopReason != nil {
			candidate.FinishReason = stopReasonClaude2Gemini(*claudeResp.Delta.StopReason)
		}

		if claudeResp.Usage != nil {
			if s.usage == nil {
				s.usage = &relaymodel.ClaudeUsage{}
			}

			s.usage.ApplyStreamUsage(claudeResp.Usage)
			usage := s.usage.ToGeminiUsage()
			geminiResp.UsageMetadata = &usage
		}

	case relaymodel.ClaudeStreamTypeMessageStop:
		return nil
	}

	if len(candidate.Content.Parts) > 0 || candidate.FinishReason != "" ||
		geminiResp.UsageMetadata != nil {
		geminiResp.Candidates = append(geminiResp.Candidates, candidate)
		return geminiResp
	}

	return nil
}

func convertGeminiSystemInstruction(
	geminiReq *relaymodel.GeminiChatRequest,
) []relaymodel.ClaudeContent {
	var system []relaymodel.ClaudeContent
	if geminiReq.SystemInstruction != nil && len(geminiReq.SystemInstruction.Parts) > 0 {
		for _, part := range geminiReq.SystemInstruction.Parts {
			if part != nil && part.Text != "" {
				system = append(system, relaymodel.ClaudeContent{
					Type: relaymodel.ClaudeContentTypeText,
					Text: part.Text,
				})
			}
		}
	}

	return system
}

func convertGeminiContent(
	content *relaymodel.GeminiChatContent,
	msgIndex int,
	toolCallMap map[string][]string,
) relaymodel.ClaudeMessage {
	if content == nil {
		return relaymodel.ClaudeMessage{}
	}

	msg := relaymodel.ClaudeMessage{}

	// Map role
	if content.Role == "" {
		content.Role = relaymodel.GeminiRoleUser
	}

	switch content.Role {
	case relaymodel.GeminiRoleModel:
		msg.Role = relaymodel.RoleAssistant
	case relaymodel.GeminiRoleUser:
		msg.Role = relaymodel.RoleUser
	default:
		msg.Role = content.Role
	}

	// Convert parts
	for i, part := range content.Parts {
		if part == nil {
			continue
		}

		switch {
		case part.FunctionCall != nil:
			// Handle function call - convert to tool use
			// Generate a deterministic ID based on message index and part index
			id := fmt.Sprintf("toolu_%d_%d", msgIndex, i)
			// Store ID for matching with response
			toolCallMap[part.FunctionCall.Name] = append(toolCallMap[part.FunctionCall.Name], id)

			msg.Content = append(msg.Content, relaymodel.ClaudeContent{
				Type:  relaymodel.ClaudeContentTypeToolUse,
				ID:    id,
				Name:  part.FunctionCall.Name,
				Input: part.FunctionCall.Args,
			})
		case part.FunctionResponse != nil:
			// Handle function response - convert to tool result
			msg.Role = relaymodel.RoleUser
			content, _ := utils.SortedRequestJSON.MarshalToString(
				part.FunctionResponse.Response,
			)

			// Retrieve the corresponding tool call ID
			id := ""
			if ids, ok := toolCallMap[part.FunctionResponse.Name]; ok && len(ids) > 0 {
				id = ids[0]
				// Remove the used ID
				toolCallMap[part.FunctionResponse.Name] = ids[1:]
			}

			if id != "" {
				msg.Content = append(msg.Content, relaymodel.ClaudeContent{
					Type:      relaymodel.ClaudeContentTypeToolResult,
					ToolUseID: id,
					Content:   content,
				})
			} else {
				// Orphaned result - convert to text to avoid validation error
				msg.Content = append(msg.Content, relaymodel.ClaudeContent{
					Type: relaymodel.ClaudeContentTypeText,
					Text: fmt.Sprintf(
						"Tool result for %s: %s",
						part.FunctionResponse.Name,
						content,
					),
				})
			}
		case part.Text != "":
			if part.Thought {
				// Handle thinking content
				msg.Content = append(msg.Content, relaymodel.ClaudeContent{
					Type:     relaymodel.ClaudeContentTypeThinking,
					Thinking: part.Text,
				})
			} else {
				// Handle text content
				msg.Content = append(msg.Content, relaymodel.ClaudeContent{
					Type: relaymodel.ClaudeContentTypeText,
					Text: part.Text,
				})
			}
		case part.InlineData != nil:
			// Handle image
			imageData := part.InlineData.Data
			// If not base64, assume it's a URL (shouldn't happen in gemini native)
			if strings.HasPrefix(imageData, "http") {
				// Download and convert to base64
				// For now, just skip
				continue
			}

			msg.Content = append(msg.Content, relaymodel.ClaudeContent{
				Type: relaymodel.ClaudeContentTypeImage,
				Source: &relaymodel.ClaudeImageSource{
					Type:      relaymodel.ClaudeImageSourceTypeBase64,
					MediaType: part.InlineData.MimeType,
					Data:      imageData,
				},
			})
		}
	}

	return msg
}

func geminiAllowedFunctionNames(geminiReq *relaymodel.GeminiChatRequest) map[string]struct{} {
	if geminiReq.ToolConfig == nil ||
		geminiReq.ToolConfig.FunctionCallingConfig.Mode != relaymodel.GeminiFunctionCallingModeAny ||
		len(geminiReq.ToolConfig.FunctionCallingConfig.AllowedFunctionNames) <= 1 {
		return nil
	}

	allowed := make(
		map[string]struct{},
		len(geminiReq.ToolConfig.FunctionCallingConfig.AllowedFunctionNames),
	)
	for _, name := range geminiReq.ToolConfig.FunctionCallingConfig.AllowedFunctionNames {
		allowed[name] = struct{}{}
	}

	return allowed
}

func convertGeminiTools(geminiReq *relaymodel.GeminiChatRequest) []relaymodel.ClaudeTool {
	if len(geminiReq.Tools) == 0 {
		return nil
	}

	allowed := geminiAllowedFunctionNames(geminiReq)

	var tools []relaymodel.ClaudeTool
	for _, geminiTool := range geminiReq.Tools {
		if fnDecls, ok := geminiTool.FunctionDeclarations.([]any); ok {
			for _, fnDecl := range fnDecls {
				if fn, ok := fnDecl.(map[string]any); ok {
					if allowed != nil {
						name, _ := fn["name"].(string)
						if _, ok := allowed[name]; !ok {
							continue
						}
					}

					tools = append(tools, convertGeminiFunctionDeclaration(fn))
				}
			}
		}
	}

	return tools
}

func convertGeminiFunctionDeclaration(fn map[string]any) relaymodel.ClaudeTool {
	var (
		inputSchema *relaymodel.ClaudeInputSchema
		parameters  map[string]any
	)

	if params, ok := fn["parameters"].(map[string]any); ok {
		parameters = params
	} else if params, ok := fn["parametersJsonSchema"].(map[string]any); ok {
		parameters = params
	}

	if parameters != nil {
		inputSchema = &relaymodel.ClaudeInputSchema{
			Type: "object",
		}

		// Check if parameters is a schema or just properties
		_, hasType := parameters["type"]
		_, hasProps := parameters["properties"]
		_, hasRequired := parameters["required"]

		if hasType || hasProps || hasRequired {
			openai.NormalizeGeminiSchema(parameters)

			if t, ok := parameters["type"].(string); ok {
				inputSchema.Type = t
			}

			if props, ok := parameters["properties"]; ok {
				inputSchema.Properties = props
			}

			if req, ok := parameters["required"]; ok {
				inputSchema.Required = req
			}
		} else {
			// Legacy support: treat as properties map
			inputSchema.Properties = parameters
		}
	}

	name, _ := fn["name"].(string)
	description, _ := fn["description"].(string)

	return relaymodel.ClaudeTool{
		Name:        name,
		Description: description,
		InputSchema: inputSchema,
	}
}

func convertGeminiToolConfig(
	geminiReq *relaymodel.GeminiChatRequest,
	hasTools bool,
) map[string]any {
	if geminiReq.ToolConfig == nil {
		return nil
	}

	switch geminiReq.ToolConfig.FunctionCallingConfig.Mode {
	case relaymodel.GeminiFunctionCallingModeAuto:
		return map[string]any{"type": relaymodel.ToolChoiceAuto}
	case relaymodel.GeminiFunctionCallingModeAny:
		if len(geminiReq.ToolConfig.FunctionCallingConfig.AllowedFunctionNames) == 1 {
			return map[string]any{
				"type": relaymodel.ToolChoiceTypeTool,
				"name": geminiReq.ToolConfig.FunctionCallingConfig.AllowedFunctionNames[0],
			}
		}

		return map[string]any{"type": relaymodel.ToolChoiceAny}
	case relaymodel.GeminiFunctionCallingModeNone:
		// Claude rejects tool_choice on requests that declare no tools
		if hasTools {
			return map[string]any{"type": relaymodel.ToolChoiceNone}
		}
	}

	return nil
}
