package anthropic

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/conv"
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

const (
	serverToolUseType       = "server_tool_use"
	webSearchToolResult     = "web_search_tool_result"
	codeExecutionToolResult = "code_execution_tool_result"
)

func stopReasonClaude2OpenAI(reason string) string {
	switch reason {
	case relaymodel.ClaudeStopReasonEndTurn,
		relaymodel.ClaudeStopReasonStopSequence,
		relaymodel.ClaudeStopReasonPauseTurn:
		return relaymodel.FinishReasonStop
	case relaymodel.ClaudeStopReasonMaxTokens, relaymodel.ClaudeStopReasonContextLimit:
		return relaymodel.FinishReasonLength
	case relaymodel.ClaudeStopReasonRefusal:
		return relaymodel.FinishReasonContentFilter
	case relaymodel.ClaudeStopReasonToolUse:
		return relaymodel.FinishReasonToolCalls
	case "null":
		return ""
	default:
		return reason
	}
}

func OpenAIConvertRequest(meta *meta.Meta, req *http.Request) (*relaymodel.ClaudeRequest, error) {
	adaptorConfig, err := loadConfig(meta)
	if err != nil {
		return nil, err
	}

	return openAIConvertRequest(meta, req, adaptorConfig)
}

type claudeToolChoice struct {
	Type                   string `json:"type"`
	Name                   string `json:"name,omitempty"`
	DisableParallelToolUse bool   `json:"disable_parallel_tool_use,omitempty"`
}

func convertOpenAIToolChoice(req *relaymodel.ClaudeOpenAIRequest) claudeToolChoice {
	choice := claudeToolChoice{Type: relaymodel.ToolChoiceAuto}

	switch value := req.ToolChoice.(type) {
	case map[string]any:
		if function, ok := value["function"].(map[string]any); ok {
			choice.Type = relaymodel.ToolChoiceTypeTool
			choice.Name, _ = function["name"].(string)
		}
	case string:
		switch value {
		case relaymodel.ToolChoiceNone:
			choice.Type = relaymodel.ToolChoiceNone
		case relaymodel.ToolChoiceRequired, relaymodel.ToolChoiceAny:
			choice.Type = relaymodel.ToolChoiceAny
		}
	}

	choice.DisableParallelToolUse = req.ParallelToolCalls != nil && !*req.ParallelToolCalls &&
		choice.Type != relaymodel.ToolChoiceNone

	return choice
}

//nolint:gocyclo
func openAIConvertRequest(
	meta *meta.Meta,
	req *http.Request,
	adaptorConfig Config,
) (*relaymodel.ClaudeRequest, error) {
	resolvedModel := ResolveModelName(meta.OriginModel, meta.ActualModel)

	var textRequest relaymodel.ClaudeOpenAIRequest

	err := common.UnmarshalRequestReusable(req, &textRequest)
	if err != nil {
		return nil, err
	}

	caps := utils.ClaudeCapabilitiesFor(resolvedModel)

	choice := convertOpenAIToolChoice(&textRequest)
	if err := validateToolChoice(resolvedModel, caps, choice.Type); err != nil {
		return nil, err
	}

	reasoning := utils.ParseClaudeOpenAIReasoning(&textRequest)

	textRequest.Model = meta.ActualModel
	claudeTools := make([]relaymodel.ClaudeTool, 0, len(textRequest.Tools))

	for _, tool := range textRequest.Tools {
		if tool == nil {
			continue
		}

		if tool.Type != "function" {
			claudeTools = append(claudeTools, relaymodel.ClaudeTool{
				Type:            tool.Type,
				Name:            tool.Name,
				DisplayWidthPx:  tool.DisplayWidthPx,
				DisplayHeightPx: tool.DisplayHeightPx,
				DisplayNumber:   tool.DisplayNumber,
				CacheControl:    tool.CacheControl.ResetTTL(),

				MaxUses:        tool.MaxUses,
				AllowedDomains: tool.AllowedDomains,
				BlockedDomains: tool.BlockedDomains,
				UserLocation:   tool.UserLocation,
			})
		} else {
			if params, ok := tool.Function.Parameters.(map[string]any); ok {
				t, _ := params["type"].(string)
				if t == "" {
					t = "object"
				}

				claudeTools = append(claudeTools, relaymodel.ClaudeTool{
					Name:        tool.Function.Name,
					Description: tool.Function.Description,
					InputSchema: &relaymodel.ClaudeInputSchema{
						Type:       t,
						Properties: params["properties"],
						Required:   params["required"],
					},
					CacheControl: tool.CacheControl.ResetTTL(),

					MaxUses:        tool.MaxUses,
					AllowedDomains: tool.AllowedDomains,
					BlockedDomains: tool.BlockedDomains,
					UserLocation:   tool.UserLocation,
				})
			}
		}
	}

	claudeRequest := relaymodel.ClaudeRequest{
		Model:       meta.ActualModel,
		MaxTokens:   textRequest.OutputTokenLimit(),
		Temperature: textRequest.Temperature,
		TopP:        textRequest.TopP,
		TopK:        textRequest.TopK,
		Stream:      textRequest.Stream,
		Tools:       claudeTools,
	}

	if claudeRequest.MaxTokens == 0 {
		claudeRequest.MaxTokens = caps.DefaultMaxTokens
	}

	claudeRequest.StopSequences = utils.ParseOpenAIStopSequences(textRequest.Stop)

	maxTokensWithoutThinking := claudeRequest.MaxTokens

	if !reasoning.Specified && utils.FirstMatchingModelName(
		func(modelName string) bool {
			return strings.Contains(strings.ToLower(modelName), "think")
		},
		meta.OriginModel,
		meta.ActualModel,
	) != "" {
		// Implicit thinking uses medium adaptive effort or the minimum legacy budget.
		reasoning = relaymodel.NormalizedReasoning{
			Specified:    true,
			Effort:       relaymodel.ReasoningEffortMedium,
			BudgetTokens: new(1024),
		}
	}

	if !reasoning.Disabled {
		caps.ApplyReasoning(
			&claudeRequest.MaxTokens,
			&claudeRequest.Thinking,
			&claudeRequest.OutputConfig,
			reasoning,
		)
	}

	toolChoiceType := ""
	if len(claudeTools) > 0 {
		claudeRequest.ToolChoice = choice
		toolChoiceType = choice.Type
	}

	applyThinkingConstraints(&claudeRequest, toolChoiceType, maxTokensWithoutThinking)
	applySamplingConstraints(caps, &claudeRequest)

	disableAutoImageURLToBase64 := autoImageURLToBase64Disabled(meta, adaptorConfig)

	var imageTasks []*relaymodel.ClaudeContent

	hasToolCalls := false

	for _, message := range textRequest.Messages {
		if message == nil {
			continue
		}

		// StringContent would prefer ReasoningContent over Content, so clear it
		// on this copy: reasoning must not replace the visible message text.
		message.ReasoningContent = ""

		if message.Role == relaymodel.RoleSystem || message.Role == relaymodel.RoleDeveloper {
			systemText := message.StringContent()
			if strings.TrimSpace(systemText) == "" {
				continue
			}

			claudeRequest.System = append(claudeRequest.System, relaymodel.ClaudeContent{
				Type:         relaymodel.ClaudeContentTypeText,
				Text:         systemText,
				CacheControl: message.CacheControl.ResetTTL(),
			})

			continue
		}

		claudeMessage := relaymodel.ClaudeMessage{
			Role: message.Role,
		}

		var content relaymodel.ClaudeContent

		content.CacheControl = message.CacheControl.ResetTTL()
		if message.IsStringContent() {
			content.Type = relaymodel.ClaudeContentTypeText

			content.Text = message.StringContent()
			if message.Role == relaymodel.RoleTool {
				claudeMessage.Role = relaymodel.RoleUser
				content.Type = "tool_result"
				content.Content = content.Text
				content.Text = ""
				content.ToolUseID = message.ToolCallID
			}

			//nolint:staticcheck
			if !(message.Role == relaymodel.RoleAssistant && content.Text == "" && len(message.ToolCalls) > 0) {
				claudeMessage.Content = append(claudeMessage.Content, content)
			}
		} else {
			var contents []relaymodel.ClaudeContent

			openaiContent := message.ParseContent()
			for _, part := range openaiContent {
				if message.Role == relaymodel.RoleAssistant && part.Text == "" &&
					len(message.ToolCalls) > 0 {
					continue
				}

				var content relaymodel.ClaudeContent
				switch part.Type {
				case relaymodel.ContentTypeText:
					content.Type = relaymodel.ClaudeContentTypeText
					content.Text = part.Text
				case relaymodel.ContentTypeImageURL:
					content.Type = relaymodel.ClaudeContentTypeImage

					content.Source = &relaymodel.ClaudeImageSource{
						Type: relaymodel.ClaudeImageSourceTypeURL,
						URL:  part.ImageURL.URL,
					}
					if !disableAutoImageURLToBase64 {
						imageTasks = append(imageTasks, &content)
					}
				}

				contents = append(contents, content)
			}

			if message.Role == relaymodel.RoleTool {
				// Claude has no tool role: a result whose content is a list of
				// parts is one tool_result block in a user message, the same as
				// a string result. Keep Content untyped nil when there are no
				// parts so JSON serialization omits content instead of emitting
				// null for a typed nil slice.
				claudeMessage.Role = relaymodel.RoleUser

				var resultContent any
				if len(contents) > 0 {
					resultContent = contents
				}

				contents = []relaymodel.ClaudeContent{{
					Type:         relaymodel.ClaudeContentTypeToolResult,
					ToolUseID:    message.ToolCallID,
					Content:      resultContent,
					CacheControl: message.CacheControl.ResetTTL(),
				}}
			}

			claudeMessage.Content = contents
		}

		for _, toolCall := range message.ToolCalls {
			hasToolCalls = true
			inputParam := make(map[string]any)
			_ = utils.UnmarshalToolArguments(toolCall.Function.Arguments, &inputParam)
			claudeMessage.Content = append(claudeMessage.Content, relaymodel.ClaudeContent{
				Type:  relaymodel.ClaudeContentTypeToolUse,
				ID:    toolCall.ID,
				Name:  toolCall.Function.Name,
				Input: inputParam,
			})
		}

		// Claude expects every tool_result answering one assistant turn in the
		// single user message that follows it, while OpenAI sends one tool
		// message per result. Strict upstreams reject the split form.
		if n := len(claudeRequest.Messages); n > 0 && isToolResultMessage(claudeMessage) &&
			isToolResultMessage(claudeRequest.Messages[n-1]) {
			last := &claudeRequest.Messages[n-1]
			last.Content = append(last.Content, claudeMessage.Content...)

			continue
		}

		claudeRequest.Messages = append(claudeRequest.Messages, claudeMessage)
	}

	if len(imageTasks) > 0 {
		batchPatchImage2Base64(req.Context(), imageTasks)
	}

	if hasToolCalls {
		claudeRequest.Thinking = nil
	}

	return &claudeRequest, nil
}

// isToolResultMessage reports whether a converted message is a user message
// holding only tool_result blocks, the form an OpenAI tool message takes.
func isToolResultMessage(message relaymodel.ClaudeMessage) bool {
	if message.Role != relaymodel.RoleUser || len(message.Content) == 0 {
		return false
	}

	for _, content := range message.Content {
		if content.Type != relaymodel.ClaudeContentTypeToolResult {
			return false
		}
	}

	return true
}

func batchPatchImage2Base64(ctx context.Context, imageTasks []*relaymodel.ClaudeContent) {
	sem := semaphore.NewWeighted(3)

	var wg sync.WaitGroup

	for _, task := range imageTasks {
		if task.Source.URL == "" {
			continue
		}

		wg.Go(func() {
			if err := sem.Acquire(ctx, 1); err != nil {
				log.Warnf(
					"convert anthropic image url to base64 skipped, keep original url: %v",
					err,
				)

				return
			}
			defer sem.Release(1)

			mimeType, data, err := image.GetImageFromURL(ctx, task.Source.URL)
			if err != nil {
				log.Warnf(
					"convert anthropic image url to base64 failed, keep original url: %v",
					err,
				)

				return
			}

			task.Source.Type = relaymodel.ClaudeImageSourceTypeBase64
			task.Source.URL = ""
			task.Source.MediaType = mimeType
			task.Source.Data = data
		})
	}

	wg.Wait()
}

// StreamState maintains state during streaming response conversion
type StreamState struct {
	usage relaymodel.ClaudeUsage
	// claudeIndexToToolCallIndex maps Claude's content block index to OpenAI tool call index
	// Claude's index includes all content blocks (text, thinking, tool_use), but OpenAI only counts tool calls
	claudeIndexToToolCallIndex map[int]int
	// nextToolCallIndex tracks the next tool call index to assign (0-based)
	nextToolCallIndex int
	// emptyToolCalls holds the Claude content block index of the tool calls that
	// have not streamed any argument yet
	emptyToolCalls map[int]bool
}

func NewStreamState() *StreamState {
	return &StreamState{
		claudeIndexToToolCallIndex: make(map[int]int),
		nextToolCallIndex:          0,
		emptyToolCalls:             make(map[int]bool),
	}
}

// getToolCallIndex returns the OpenAI tool call index for a given Claude content block index
// If this is the first time seeing this Claude index for a tool call, assigns a new tool call index
func (s *StreamState) getToolCallIndex(claudeIndex int, isNewToolCall bool) int {
	if idx, exists := s.claudeIndexToToolCallIndex[claudeIndex]; exists {
		return idx
	}

	if isNewToolCall {
		toolCallIndex := s.nextToolCallIndex
		s.claudeIndexToToolCallIndex[claudeIndex] = toolCallIndex
		s.nextToolCallIndex++
		return toolCallIndex
	}

	// This shouldn't happen in normal flow, but return a safe default
	return 0
}

// StreamResponse2OpenAI converts Claude streaming response to OpenAI format
func (s *StreamState) StreamResponse2OpenAI(
	meta *meta.Meta,
	respData []byte,
) (*relaymodel.ChatCompletionsStreamResponse, adaptor.Error) {
	var (
		usage      *relaymodel.ChatUsage
		content    string
		thinking   string
		signature  string
		stopReason string
		upstreamID string
	)

	tools := make([]relaymodel.ToolCall, 0)

	var claudeResponse relaymodel.ClaudeStreamResponse

	err := sonic.Unmarshal(respData, &claudeResponse)
	if err != nil {
		return nil, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response",
			http.StatusInternalServerError,
		)
	}

	switch claudeResponse.Type {
	case "error":
		// The event arrived in the body of a response with HTTP 200, so the
		// status the type calls for is derived the same way as the one of a
		// non-stream error body.
		return nil, OpenAIErrorHandlerWithBody(
			http.StatusOK,
			respData,
		)
	case "ping", "message_stop":
		return nil, nil
	case "content_block_stop":
		if !s.emptyToolCalls[claudeResponse.Index] {
			return nil, nil
		}

		// A tool without parameters may stream no argument at all, but OpenAI
		// clients parse the arguments as JSON.
		delete(s.emptyToolCalls, claudeResponse.Index)
		tools = append(tools, relaymodel.ToolCall{
			Index: s.getToolCallIndex(claudeResponse.Index, false),
			Type:  "function",
			Function: relaymodel.Function{
				Arguments: "{}",
			},
		})
	case "content_block_start":
		if claudeResponse.ContentBlock != nil {
			content = claudeResponse.ContentBlock.Text
			if claudeResponse.ContentBlock.Type == relaymodel.ClaudeContentTypeToolUse {
				toolCallIndex := s.getToolCallIndex(claudeResponse.Index, true)
				s.emptyToolCalls[claudeResponse.Index] = true
				tools = append(tools, relaymodel.ToolCall{
					Index: toolCallIndex,
					ID:    claudeResponse.ContentBlock.ID,
					Type:  "function",
					Function: relaymodel.Function{
						Name: claudeResponse.ContentBlock.Name,
					},
				})
			}
		}
	case "content_block_delta":
		if claudeResponse.Delta != nil {
			switch claudeResponse.Delta.Type {
			case "input_json_delta":
				if claudeResponse.Delta.PartialJSON != "" {
					delete(s.emptyToolCalls, claudeResponse.Index)
				}

				toolCallIndex := s.getToolCallIndex(claudeResponse.Index, false)
				tools = append(tools, relaymodel.ToolCall{
					Index: toolCallIndex,
					Type:  "function",
					Function: relaymodel.Function{
						Arguments: claudeResponse.Delta.PartialJSON,
					},
				})
			case "thinking_delta":
				thinking = claudeResponse.Delta.Thinking
			case "signature_delta":
				signature = claudeResponse.Delta.Signature
			default:
				content = claudeResponse.Delta.Text
			}
		}
	case "message_start":
		if claudeResponse.Message == nil {
			return nil, nil
		}

		s.usage = claudeResponse.Message.Usage
		openAIUsage := s.usage.ToOpenAIUsage()
		usage = &openAIUsage
		upstreamID = claudeResponse.Message.ID
	case "message_delta":
		if claudeResponse.Usage != nil {
			s.usage.ApplyStreamUsage(claudeResponse.Usage)
			openAIUsage := s.usage.ToOpenAIUsage()
			usage = &openAIUsage
		}

		if claudeResponse.Delta != nil && claudeResponse.Delta.StopReason != nil {
			stopReason = *claudeResponse.Delta.StopReason
		}
	}

	choice := relaymodel.ChatCompletionsStreamResponseChoice{
		Delta: relaymodel.Message{
			Content:          content,
			ReasoningContent: thinking,
			Signature:        signature,
			ToolCalls:        tools,
			Role:             relaymodel.RoleAssistant,
		},
		Index:        0,
		FinishReason: stopReasonClaude2OpenAI(stopReason),
	}

	// Use upstream ID if available, otherwise generate a new one
	responseID := upstreamID
	if responseID == "" {
		responseID = openai.ChatCompletionID()
	}

	openaiResponse := relaymodel.ChatCompletionsStreamResponse{
		ID:      responseID,
		Object:  relaymodel.ChatCompletionChunkObject,
		Created: time.Now().Unix(),
		Model:   meta.OriginModel,
		Usage:   usage,
		Choices: []*relaymodel.ChatCompletionsStreamResponseChoice{&choice},
	}

	return &openaiResponse, nil
}

func Response2OpenAI(
	meta *meta.Meta,
	respData []byte,
) (*relaymodel.TextResponse, adaptor.Error) {
	var claudeResponse relaymodel.ClaudeResponse

	err := sonic.UnmarshalString(conv.BytesToString(respData), &claudeResponse)
	if err != nil {
		return nil, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	if statusCode, e := ResponseError(respData, &claudeResponse); e != nil {
		return nil, OpenAIError(statusCode, *e)
	}

	// A message can carry several text and thinking blocks, around tool calls
	// and built-in tool results: they are answered as one text, the way the
	// stream of the same message reads when its deltas are concatenated.
	var (
		content   strings.Builder
		thinking  strings.Builder
		signature string
	)

	tools := make([]relaymodel.ToolCall, 0)
	for _, v := range claudeResponse.Content {
		switch v.Type {
		case relaymodel.ClaudeContentTypeText:
			content.WriteString(v.Text)
		case relaymodel.ClaudeContentTypeThinking:
			thinking.WriteString(v.Thinking)
			signature = v.Signature
		case relaymodel.ClaudeContentTypeToolUse:
			args, _ := sonic.MarshalString(v.Input)
			tools = append(tools, relaymodel.ToolCall{
				Index: len(tools),
				ID:    v.ID,
				Type:  "function",
				Function: relaymodel.Function{
					Name:      v.Name,
					Arguments: args,
				},
			})
		case serverToolUseType:
		case webSearchToolResult:
		case codeExecutionToolResult:
		}
	}

	choice := relaymodel.TextResponseChoice{
		Index: 0,
		Message: relaymodel.Message{
			Role:             relaymodel.RoleAssistant,
			Content:          content.String(),
			ReasoningContent: thinking.String(),
			Signature:        signature,
			Name:             nil,
			ToolCalls:        tools,
		},
		FinishReason: stopReasonClaude2OpenAI(claudeResponse.StopReason),
	}

	// Use upstream ID if available, otherwise generate a new one
	responseID := claudeResponse.ID
	if responseID == "" {
		responseID = openai.ChatCompletionID()
	}

	fullTextResponse := relaymodel.TextResponse{
		ID:      responseID,
		Model:   meta.OriginModel,
		Object:  relaymodel.ChatCompletionObject,
		Created: time.Now().Unix(),
		Choices: []*relaymodel.TextResponseChoice{&choice},
	}

	fullTextResponse.Usage = responseUsage(meta, &claudeResponse)

	return &fullTextResponse, nil
}

// ResponseUsage returns the usage to bill and the ID of a response of the
// Claude API, in the body of its response. The usage a response leaves out is
// taken from the request and the response. An error the upstream sends in the
// body of a response with HTTP 200 is reported in the format of a Claude
// client, so that the relay retries the request.
func ResponseUsage(
	meta *meta.Meta,
	respBody []byte,
) (model.Usage, string, adaptor.Error) {
	var response relaymodel.ClaudeResponse

	if err := sonic.UnmarshalString(conv.BytesToString(respBody), &response); err != nil {
		return model.Usage{}, "", relaymodel.WrapperAnthropicError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	if statusCode, e := ResponseError(respBody, &response); e != nil {
		return model.Usage{}, "", relaymodel.NewAnthropicError(statusCode, *e)
	}

	return responseUsage(meta, &response).ToModelUsage(), response.ID, nil
}

// responseUsage returns the usage of a response. A usage the upstream leaves
// out is taken from the request and the response.
func responseUsage(meta *meta.Meta, response *relaymodel.ClaudeResponse) relaymodel.ChatUsage {
	usage := response.Usage.ToOpenAIUsage()

	return *openai.CompleteUsage(
		&usage,
		int64(meta.RequestUsage.InputTokens),
		responseText(response),
		meta.ActualModel,
	)
}

// responseText returns the text of a response: the text and the thinking of
// its content.
func responseText(response *relaymodel.ClaudeResponse) string {
	var text strings.Builder

	for _, content := range response.Content {
		switch content.Type {
		case relaymodel.ClaudeContentTypeText:
			text.WriteString(content.Text)
		case relaymodel.ClaudeContentTypeThinking:
			text.WriteString(content.Thinking)
		}
	}

	return text.String()
}

func OpenAIStreamHandler(
	m *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, OpenAIErrorHandler(resp)
	}

	defer resp.Body.Close()

	log := common.GetLogger(c)

	scanner := utils.NewStreamScanner(resp.Body, m.ActualModel)

	responseText := strings.Builder{}

	var (
		usage      *relaymodel.ChatUsage
		writed     bool
		failed     bool
		finished   bool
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

		// message_stop ends the message: a read failure after it leaves the
		// answer complete.
		if isMessageStop(data) {
			finished = true
		}

		response, err := streamState.StreamResponse2OpenAI(m, data)
		if err != nil {
			if writed {
				log.Errorf("response error: %+v", err)

				if !IsStreamErrorEvent(data) {
					continue
				}

				// the upstream failed mid-stream: pass the error on
				// instead of ending the stream as a success
				_ = render.OpenaiObjectData(c, err)
				failed = true

				break
			}

			if usage == nil {
				usage = &relaymodel.ChatUsage{}
			}

			if response != nil && response.Usage != nil {
				usage = response.Usage
			} else if usage.PromptTokens == 0 || usage.TotalTokens == 0 {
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

			return adaptor.DoResponseResult{Usage: usage.ToModelUsage()}, err
		}

		if response == nil {
			continue
		}

		// Capture upstream ID from response ID
		if response.ID != "" && upstreamID == "" {
			upstreamID = response.ID
		}

		if response.Usage != nil {
			usage = response.Usage
		}

		// The output is counted for as long as no usage with a total arrives,
		// so that a stream that reports none is still counted.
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

		_ = render.OpenaiObjectData(c, response)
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

		_ = render.OpenaiObjectData(c, relaymodel.WrapperError(
			m.Mode,
			http.StatusBadGateway,
			err,
			relaymodel.WithType(relaymodel.ErrorTypeUpstream),
		))
		failed = true
	}

	// A stream that reports no usage is counted from the request and its
	// output, and the count is sent as the last chunk the way OpenAI reports it.
	if usage == nil || usage.TotalTokens == 0 {
		usage = &relaymodel.ChatUsage{
			PromptTokens:     int64(m.RequestUsage.InputTokens),
			CompletionTokens: openai.CountTokenText(responseText.String(), m.OriginModel),
			TotalTokens: int64(
				m.RequestUsage.InputTokens,
			) + openai.CountTokenText(
				responseText.String(),
				m.OriginModel,
			),
		}

		if !failed {
			_ = render.OpenaiObjectData(c, &relaymodel.ChatCompletionsStreamResponse{
				ID:      openai.ChatCompletionID(),
				Model:   m.OriginModel,
				Object:  relaymodel.ChatCompletionChunkObject,
				Created: time.Now().Unix(),
				Choices: []*relaymodel.ChatCompletionsStreamResponseChoice{},
				Usage:   usage,
			})
		}
	}

	if !failed {
		render.OpenaiDone(c)
	}

	return adaptor.DoResponseResult{
		Usage:      usage.ToModelUsage(),
		UpstreamID: upstreamID,
	}, nil
}

func IsStreamErrorEvent(data []byte) bool {
	var event relaymodel.ClaudeStreamResponse
	return sonic.Unmarshal(data, &event) == nil && event.Type == "error"
}

func OpenAIHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, OpenAIErrorHandler(resp)
	}

	defer resp.Body.Close()

	body, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"read_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	fullTextResponse, adaptorErr := Response2OpenAI(meta, body)
	if adaptorErr != nil {
		return adaptor.DoResponseResult{}, adaptorErr
	}

	jsonResponse, err := sonic.Marshal(fullTextResponse)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"marshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(jsonResponse)))
	_, _ = c.Writer.Write(jsonResponse)

	return adaptor.DoResponseResult{
		Usage:      fullTextResponse.Usage.ToModelUsage(),
		UpstreamID: fullTextResponse.ID,
	}, nil
}

// streamCutError reports the read that ended a stream before the marker
// closing its answer: the read failure itself, or a clean EOF, which is a
// stream the upstream cut.
func streamCutError(readErr error, finished bool) error {
	if finished {
		return nil
	}

	if readErr != nil {
		return readErr
	}

	return errors.New("stream ended before message_stop")
}
