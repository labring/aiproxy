package baidu

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
	"github.com/labring/aiproxy/core/relay/utils"
)

// https://cloud.baidu.com/doc/WENXINWORKSHOP/s/flfmc9do2

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ChatRequest struct {
	Temperature     *float64             `json:"temperature,omitempty"`
	TopP            *float64             `json:"top_p,omitempty"`
	PenaltyScore    *float64             `json:"penalty_score,omitempty"`
	System          string               `json:"system,omitempty"`
	UserID          string               `json:"user_id,omitempty"`
	Messages        []relaymodel.Message `json:"messages"`
	MaxOutputTokens int                  `json:"max_output_tokens,omitempty"`
	Stream          bool                 `json:"stream,omitempty"`
	DisableSearch   bool                 `json:"disable_search,omitempty"`
	EnableCitation  bool                 `json:"enable_citation,omitempty"`
	Stop            []string             `json:"stop,omitempty"`
}

func ConvertRequest(meta *meta.Meta, req *http.Request) (adaptor.ConvertResult, error) {
	request, err := utils.UnmarshalGeneralOpenAIRequest(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	request.Model = meta.ActualModel

	// Wenxin only accepts string content, so flatten arrays of content parts.
	for i, message := range request.Messages {
		if _, ok := message.Content.([]any); !ok {
			continue
		}

		// StringContent would prefer ReasoningContent, so clear it on the copy.
		message.ReasoningContent = ""
		request.Messages[i].Content = strings.TrimSuffix(message.StringContent(), "\n")
	}

	baiduRequest := ChatRequest{
		Messages:        request.Messages,
		Temperature:     request.Temperature,
		TopP:            request.TopP,
		Stream:          request.Stream,
		DisableSearch:   false,
		EnableCitation:  false,
		MaxOutputTokens: request.OutputTokenLimit(),
		UserID:          request.User,
		Stop:            utils.ParseOpenAIStopSequences(request.Stop),
	}
	// Convert frequency penalty to penalty score range [1.0, 2.0]
	if request.FrequencyPenalty != nil {
		penaltyScore := *request.FrequencyPenalty
		if penaltyScore < -2.0 {
			penaltyScore = -2.0
		}

		if penaltyScore > 2.0 {
			penaltyScore = 2.0
		}
		// Map [-2.0, 2.0] to [1.0, 2.0]
		mappedScore := (penaltyScore+2.0)/4.0 + 1.0
		baiduRequest.PenaltyScore = &mappedScore
	}

	// Wenxin takes a single system string, so merge every system/developer
	// message into it and keep the rest of the conversation in order.
	var systemParts []string

	messages := make([]relaymodel.Message, 0, len(request.Messages))
	for _, message := range request.Messages {
		if message.Role != relaymodel.RoleSystem && message.Role != relaymodel.RoleDeveloper {
			messages = append(messages, message)
			continue
		}

		// empty instructions must not add blank lines to the persona
		if content := message.StringContent(); content != "" {
			systemParts = append(systemParts, content)
		}
	}

	// keep the request untouched when there is nothing to extract
	if len(messages) != len(request.Messages) {
		baiduRequest.System = strings.Join(systemParts, "\n")
		baiduRequest.Messages = messages
	}

	data, err := sonic.Marshal(baiduRequest)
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

// finishReason maps Wenxin flags to an OpenAI finish_reason.
// need_clear_history means the input tripped the safety check and the
// session must be cleared, so it takes precedence over is_truncated.
func finishReason(truncated, needClearHistory bool) relaymodel.FinishReason {
	if needClearHistory {
		return relaymodel.FinishReasonContentFilter
	}

	if truncated {
		return relaymodel.FinishReasonLength
	}

	return relaymodel.FinishReasonStop
}

func response2OpenAI(meta *meta.Meta, response *ChatResponse) *relaymodel.TextResponse {
	choice := relaymodel.TextResponseChoice{
		Index: 0,
		Message: relaymodel.Message{
			Role:    "assistant",
			Content: response.Result,
		},
		FinishReason: finishReason(response.IsTruncated, response.NeedClearHistory),
	}

	fullTextResponse := relaymodel.TextResponse{
		ID:      response.ID,
		Object:  relaymodel.ChatCompletionObject,
		Created: response.Created,
		Model:   meta.OriginModel,
		Choices: []*relaymodel.TextResponseChoice{&choice},
	}
	if response.Usage != nil {
		fullTextResponse.Usage = *response.Usage
	}

	return &fullTextResponse
}

func streamResponse2OpenAI(
	meta *meta.Meta,
	baiduResponse *ChatStreamResponse,
) *relaymodel.ChatCompletionsStreamResponse {
	var choice relaymodel.ChatCompletionsStreamResponseChoice

	choice.Delta.Content = baiduResponse.Result
	if baiduResponse.IsEnd {
		choice.FinishReason = finishReason(
			baiduResponse.IsTruncated,
			baiduResponse.NeedClearHistory,
		)
	}

	response := relaymodel.ChatCompletionsStreamResponse{
		ID:      baiduResponse.ID,
		Object:  relaymodel.ChatCompletionChunkObject,
		Created: baiduResponse.Created,
		Model:   meta.OriginModel,
		Choices: []*relaymodel.ChatCompletionsStreamResponseChoice{&choice},
		Usage:   baiduResponse.Usage,
	}

	return &response
}

func StreamHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	defer resp.Body.Close()

	log := common.GetLogger(c)

	var usage relaymodel.ChatUsage

	written := false
	failed := false
	finished := false

	scanner := utils.NewScanner(resp.Body)

	for scanner.Scan() {
		data := scanner.Bytes()
		if !render.IsValidSSEData(data) {
			continue
		}

		data = render.ExtractSSEData(data)
		if render.IsSSEDone(data) {
			break
		}

		var baiduResponse ChatStreamResponse

		err := sonic.Unmarshal(data, &baiduResponse)
		if err != nil {
			log.Error("error unmarshalling stream response: " + err.Error())
			continue
		}

		if baiduResponse.Error != nil && baiduResponse.ErrorCode != 0 {
			streamErr := ErrorHandler(baiduResponse.Error)
			if !written {
				return adaptor.DoResponseResult{}, streamErr
			}

			log.Error("response stream failed after data was sent: " + baiduResponse.ErrorMsg)

			_ = render.OpenaiObjectData(c, streamErr)
			failed = true

			break
		}

		response := streamResponse2OpenAI(meta, &baiduResponse)
		if response.Usage != nil {
			usage = *response.Usage
		}

		_ = render.OpenaiObjectData(c, response)
		written = true
		finished = finished || baiduResponse.IsEnd
	}

	// A read failure (e.g. the upstream connection dropped) must not be
	// reported to the client as a completed stream, and neither must a clean
	// EOF before the final is_end chunk. After the final chunk the answer is
	// already complete.
	err := scanner.Err()
	if err == nil && written && !finished {
		err = errors.New("stream ended before is_end")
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

	return adaptor.DoResponseResult{Usage: usage.ToModelUsage()}, nil
}

func Handler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	defer resp.Body.Close()

	var baiduResponse ChatResponse

	err := sonic.ConfigDefault.NewDecoder(resp.Body).Decode(&baiduResponse)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	if baiduResponse.Error != nil && baiduResponse.ErrorCode != 0 {
		return adaptor.DoResponseResult{}, ErrorHandler(baiduResponse.Error)
	}

	fullTextResponse := response2OpenAI(meta, &baiduResponse)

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
