package ollama

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/image"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
	"github.com/labring/aiproxy/core/relay/utils"
)

func ConvertRequest(meta *meta.Meta, req *http.Request) (adaptor.ConvertResult, error) {
	var request relaymodel.GeneralOpenAIRequest

	err := common.UnmarshalRequestReusable(req, &request)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	ollamaRequest := ChatRequest{
		Model: meta.ActualModel,
		Options: &Options{
			Seed:             int(request.Seed),
			Temperature:      request.Temperature,
			TopP:             request.TopP,
			FrequencyPenalty: request.FrequencyPenalty,
			PresencePenalty:  request.PresencePenalty,
			TopK:             request.TopK,
			NumPredict:       request.OutputTokenLimit(),
			NumCtx:           request.NumCtx,
		},
		Stream:   request.Stream,
		Messages: make([]Message, 0, len(request.Messages)),
		Prompt:   request.Prompt,
		Tools:    make([]*Tool, 0, len(request.Tools)),
	}

	if stop := utils.ParseOpenAIStopSequences(request.Stop); len(stop) > 0 {
		ollamaRequest.Options.Stop = stop
	}

	if request.ResponseFormat != nil {
		if request.ResponseFormat.Type == "json_schema" &&
			request.ResponseFormat.JSONSchema != nil &&
			request.ResponseFormat.JSONSchema.Schema != nil {
			ollamaRequest.Format = request.ResponseFormat.JSONSchema.Schema
		} else if request.ResponseFormat.Type == "json_object" {
			ollamaRequest.Format = "json"
		}
	}

	ollamaRequest.Think = thinkFromReasoning(utils.ParseOpenAIReasoning(&request))

	// Ollama's native API identifies a tool result by tool_name, while OpenAI
	// only references the call id.
	toolNames := make(map[string]string)

	for _, message := range request.Messages {
		openaiContent := message.ParseContent()

		var (
			imageUrls   []string
			contentText strings.Builder
		)

		for _, part := range openaiContent {
			switch part.Type {
			case relaymodel.ContentTypeText:
				contentText.WriteString(part.Text)
			case relaymodel.ContentTypeImageURL:
				_, data, err := image.GetImageFromURL(req.Context(), part.ImageURL.URL)
				if err != nil {
					return adaptor.ConvertResult{}, err
				}

				imageUrls = append(imageUrls, data)
			}
		}

		role := message.Role
		if role == relaymodel.RoleDeveloper {
			role = relaymodel.RoleSystem
		}

		m := Message{
			Role:       role,
			Content:    contentText.String(),
			Images:     imageUrls,
			ToolCallID: message.ToolCallID,
			ToolCalls:  make([]*Tool, 0, len(message.ToolCalls)),
		}
		if role == relaymodel.RoleTool {
			m.ToolName = toolNames[message.ToolCallID]
			if m.ToolName == "" && message.Name != nil {
				m.ToolName = *message.Name
			}
		}

		for _, tool := range message.ToolCalls {
			toolNames[tool.ID] = tool.Function.Name

			t := &Tool{
				ID:   tool.ID,
				Type: tool.Type,
				Function: Function{
					Name:        tool.Function.Name,
					Description: tool.Function.Description,
					Parameters:  tool.Function.Parameters,
				},
			}
			_ = utils.UnmarshalToolArguments(tool.Function.Arguments, &t.Function.Arguments)
			m.ToolCalls = append(m.ToolCalls, t)
		}

		ollamaRequest.Messages = append(ollamaRequest.Messages, m)
	}

	for _, tool := range request.Tools {
		ollamaRequest.Tools = append(ollamaRequest.Tools, &Tool{
			Type: tool.Type,
			Function: Function{
				Name:        tool.Function.Name,
				Description: tool.Function.Description,
				Parameters:  tool.Function.Parameters,
			},
		})
	}

	// Tool schemas and tool arguments are Go maps: sorted keys keep the body
	// identical across identical requests for the upstream prompt cache.
	data, err := utils.SortedRequestJSON.Marshal(ollamaRequest)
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

// thinkFromReasoning maps the normalized reasoning effort to Ollama's think
// parameter: false disables thinking, "low"/"medium"/"high" set the effort.
// It returns nil (field omitted) when no effort is requested or it is unknown.
func thinkFromReasoning(reasoning relaymodel.NormalizedReasoning) any {
	if !reasoning.Specified {
		return nil
	}

	switch utils.ReasoningToOpenAIEffort(reasoning) {
	case relaymodel.ReasoningEffortNone:
		return false
	case relaymodel.ReasoningEffortMinimal, relaymodel.ReasoningEffortLow:
		return "low"
	case relaymodel.ReasoningEffortMedium:
		return "medium"
	case relaymodel.ReasoningEffortHigh, relaymodel.ReasoningEffortXHigh:
		return "high"
	default:
		return nil
	}
}

// getToolCalls converts Ollama tool calls to OpenAI ones. indexOffset is the
// number of tool calls already emitted earlier in the same stream, so that
// every call gets a distinct index.
func getToolCalls(ollamaResponse *ChatResponse, indexOffset int) []relaymodel.ToolCall {
	if ollamaResponse.Message == nil || len(ollamaResponse.Message.ToolCalls) == 0 {
		return nil
	}

	toolCalls := make([]relaymodel.ToolCall, 0, len(ollamaResponse.Message.ToolCalls))
	for _, tool := range ollamaResponse.Message.ToolCalls {
		if tool == nil {
			continue
		}

		argString, err := sonic.MarshalString(tool.Function.Arguments)
		if err != nil {
			continue
		}

		toolCalls = append(toolCalls, relaymodel.ToolCall{
			Index: indexOffset + len(toolCalls),
			ID:    openai.CallID(),
			Type:  "function",
			Function: relaymodel.Function{
				Name:      tool.Function.Name,
				Arguments: argString,
			},
		})
	}

	return toolCalls
}

func response2OpenAI(meta *meta.Meta, response *ChatResponse) *relaymodel.TextResponse {
	choice := relaymodel.TextResponseChoice{
		Text: response.Response,
	}
	if response.Message != nil {
		choice.Message = relaymodel.Message{
			Role:             response.Message.Role,
			Content:          response.Message.Content,
			ReasoningContent: response.Message.Thinking,
			ToolCalls:        getToolCalls(response, 0),
		}
	}

	if response.Done {
		choice.FinishReason = finishReason(response.DoneReason, len(choice.Message.ToolCalls) > 0)
	}

	fullTextResponse := relaymodel.TextResponse{
		ID:      openai.ChatCompletionID(),
		Model:   meta.OriginModel,
		Object:  relaymodel.ChatCompletionObject,
		Created: time.Now().Unix(),
		Choices: []*relaymodel.TextResponseChoice{&choice},
		Usage: relaymodel.ChatUsage{
			PromptTokens:     response.PromptEvalCount,
			CompletionTokens: response.EvalCount,
			TotalTokens:      response.PromptEvalCount + response.EvalCount,
		},
	}

	return &fullTextResponse
}

// finishReason maps Ollama's done_reason to the OpenAI finish_reason.
// Ollama reports "stop" even when the model ended its turn with tool calls,
// while OpenAI clients expect "tool_calls" in that case.
func finishReason(doneReason string, hasToolCalls bool) string {
	if hasToolCalls && (doneReason == "" || doneReason == "stop") {
		return relaymodel.FinishReasonToolCalls
	}

	return doneReason
}

func streamResponse2OpenAI(
	meta *meta.Meta,
	ollamaResponse *ChatResponse,
	toolCallOffset int,
) *relaymodel.ChatCompletionsStreamResponse {
	choice := relaymodel.ChatCompletionsStreamResponseChoice{
		Text: ollamaResponse.Response,
	}
	if ollamaResponse.Message != nil {
		choice.Delta = relaymodel.Message{
			Role:             ollamaResponse.Message.Role,
			Content:          ollamaResponse.Message.Content,
			ReasoningContent: ollamaResponse.Message.Thinking,
			ToolCalls:        getToolCalls(ollamaResponse, toolCallOffset),
		}
	}

	if ollamaResponse.Done {
		choice.FinishReason = finishReason(
			ollamaResponse.DoneReason,
			toolCallOffset > 0 || len(choice.Delta.ToolCalls) > 0,
		)
	}

	response := relaymodel.ChatCompletionsStreamResponse{
		ID:      openai.ChatCompletionID(),
		Object:  relaymodel.ChatCompletionChunkObject,
		Created: time.Now().Unix(),
		Model:   meta.OriginModel,
		Choices: []*relaymodel.ChatCompletionsStreamResponseChoice{&choice},
	}

	if ollamaResponse.EvalCount != 0 {
		response.Usage = &relaymodel.ChatUsage{
			PromptTokens:     ollamaResponse.PromptEvalCount,
			CompletionTokens: ollamaResponse.EvalCount,
			TotalTokens:      ollamaResponse.PromptEvalCount + ollamaResponse.EvalCount,
		}
	}

	return &response
}

func StreamHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	log := common.GetLogger(c)

	var usage *relaymodel.ChatUsage

	toolCallCount := 0
	written := false
	failed := false
	finished := false

	scanner := utils.NewScanner(resp.Body)

	for scanner.Scan() {
		data := scanner.Bytes()

		var ollamaResponse ChatResponse

		err := utils.UnmarshalToolResponse(data, &ollamaResponse)
		if err != nil {
			log.Error("error unmarshalling stream response: " + err.Error())
			continue
		}

		if ollamaResponse.Error != "" {
			streamErr := responseError(ollamaResponse.Error)
			if !written {
				return adaptor.DoResponseResult{}, streamErr
			}

			log.Error("response stream failed after data was sent: " + ollamaResponse.Error)

			_ = render.OpenaiObjectData(c, streamErr)
			failed = true

			break
		}

		response := streamResponse2OpenAI(meta, &ollamaResponse, toolCallCount)

		toolCallCount += len(response.Choices[0].Delta.ToolCalls)
		if response.Usage != nil {
			usage = response.Usage
		}

		_ = render.OpenaiObjectData(c, response)
		written = true
		finished = finished || ollamaResponse.Done
	}

	// A read failure (e.g. the upstream connection dropped) must not be
	// reported to the client as a completed stream, and neither must a clean
	// EOF before the final done chunk. After the final chunk the answer is
	// already complete.
	err := scanner.Err()
	if err == nil && written && !finished {
		err = errors.New("stream ended before done")
	}

	if err != nil && !failed {
		log.Error("error reading stream: " + err.Error())

		if !finished {
			streamErr := relaymodel.WrapperError(
				meta.Mode,
				http.StatusBadGateway,
				err,
				relaymodel.WithType(relaymodel.ErrorTypeUpstream),
			)
			if !written {
				return adaptor.DoResponseResult{}, streamErr
			}

			_ = render.OpenaiObjectData(c, streamErr)
			failed = true
		}
	}

	// A stream without a single event is not an answer: report it as a failure
	// instead of ending an empty stream as a success.
	if !written {
		return adaptor.DoResponseResult{}, relaymodel.EmptyStreamError(meta.Mode)
	}

	if !failed {
		render.OpenaiDone(c)
	}

	if usage == nil {
		return adaptor.DoResponseResult{Usage: meta.RequestUsage}, nil
	}

	return adaptor.DoResponseResult{Usage: usage.ToModelUsage()}, nil
}

func ConvertEmbeddingRequest(
	meta *meta.Meta,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	request, err := utils.UnmarshalGeneralOpenAIRequest(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	request.Model = meta.ActualModel

	data, err := sonic.Marshal(&EmbeddingRequest{
		Model:      request.Model,
		Input:      request.ParseInput(),
		Dimensions: request.Dimensions,
		Options: &Options{
			Seed:             int(request.Seed),
			Temperature:      request.Temperature,
			TopP:             request.TopP,
			FrequencyPenalty: request.FrequencyPenalty,
			PresencePenalty:  request.PresencePenalty,
			TopK:             request.TopK,
			NumCtx:           request.NumCtx,
		},
	})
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

func EmbeddingHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	var ollamaResponse EmbeddingResponse

	err := sonic.ConfigDefault.NewDecoder(resp.Body).Decode(&ollamaResponse)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	if ollamaResponse.Error != "" {
		return adaptor.DoResponseResult{}, responseError(ollamaResponse.Error)
	}

	fullTextResponse := embeddingResponseOllama2OpenAI(meta, &ollamaResponse)

	jsonResponse, err := sonic.Marshal(fullTextResponse)
	if err != nil {
		responseErr := relaymodel.WrapperOpenAIError(
			err,
			"marshal_response_body_failed",
			http.StatusInternalServerError,
		)

		return adaptor.DoResponseResult{
			Usage: fullTextResponse.Usage.ToModelUsage(),
		}, responseErr
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(jsonResponse)))
	_, _ = c.Writer.Write(jsonResponse)

	return adaptor.DoResponseResult{Usage: fullTextResponse.Usage.ToModelUsage()}, nil
}

func embeddingResponseOllama2OpenAI(
	meta *meta.Meta,
	response *EmbeddingResponse,
) *relaymodel.EmbeddingResponse {
	openAIEmbeddingResponse := relaymodel.EmbeddingResponse{
		Object: "list",
		Data:   make([]*relaymodel.EmbeddingResponseItem, 0, len(response.Embeddings)),
		Model:  meta.OriginModel,
		Usage: relaymodel.EmbeddingUsage{
			PromptTokens: response.PromptEvalCount,
			TotalTokens:  response.PromptEvalCount,
		},
	}
	for i, embedding := range response.Embeddings {
		openAIEmbeddingResponse.Data = append(
			openAIEmbeddingResponse.Data,
			&relaymodel.EmbeddingResponseItem{
				Object:    "embedding",
				Index:     i,
				Embedding: embedding,
			},
		)
	}

	return &openAIEmbeddingResponse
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

	var ollamaResponse ChatResponse

	err := utils.NewToolResponseDecoder(resp.Body).Decode(&ollamaResponse)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	if ollamaResponse.Error != "" {
		return adaptor.DoResponseResult{}, responseError(ollamaResponse.Error)
	}

	fullTextResponse := response2OpenAI(meta, &ollamaResponse)

	jsonResponse, err := sonic.Marshal(fullTextResponse)
	if err != nil {
		responseErr := relaymodel.WrapperOpenAIError(
			err,
			"marshal_response_body_failed",
			http.StatusInternalServerError,
		)

		return adaptor.DoResponseResult{
			Usage: fullTextResponse.Usage.ToModelUsage(),
		}, responseErr
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(jsonResponse)))
	_, _ = c.Writer.Write(jsonResponse)

	return adaptor.DoResponseResult{Usage: fullTextResponse.Usage.ToModelUsage()}, nil
}
