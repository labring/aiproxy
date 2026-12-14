package coze

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/coze/constant/messagetype"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
	"github.com/labring/aiproxy/core/relay/utils"
)

// https://www.coze.com/open

func StreamResponse2OpenAI(
	meta *meta.Meta,
	cozeResponse *StreamResponse,
) *relaymodel.ChatCompletionsStreamResponse {
	var choice relaymodel.ChatCompletionsStreamResponseChoice

	if cozeResponse.Message != nil {
		if cozeResponse.Message.Type != messagetype.Answer {
			return nil
		}

		choice.Delta.Content = cozeResponse.Message.Content
	}

	choice.Delta.Role = "assistant"

	if cozeResponse.IsFinish {
		choice.FinishReason = relaymodel.FinishReasonStop
	}

	openaiResponse := relaymodel.ChatCompletionsStreamResponse{
		ID:      cozeResponse.ConversationID,
		Model:   meta.OriginModel,
		Created: time.Now().Unix(),
		Object:  relaymodel.ChatCompletionChunkObject,
		Choices: []*relaymodel.ChatCompletionsStreamResponseChoice{&choice},
	}

	return &openaiResponse
}

func Response2OpenAI(meta *meta.Meta, cozeResponse *Response) *relaymodel.TextResponse {
	var responseText string
	for _, message := range cozeResponse.Messages {
		if message.Type == messagetype.Answer {
			responseText = message.Content
			break
		}
	}

	choice := relaymodel.TextResponseChoice{
		Index: 0,
		Message: relaymodel.Message{
			Role:    "assistant",
			Content: responseText,
			Name:    nil,
		},
		FinishReason: relaymodel.FinishReasonStop,
	}
	fullTextResponse := relaymodel.TextResponse{
		ID:      openai.ChatCompletionID(),
		Model:   meta.OriginModel,
		Object:  relaymodel.ChatCompletionObject,
		Created: time.Now().Unix(),
		Choices: []*relaymodel.TextResponseChoice{&choice},
	}

	return &fullTextResponse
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

	responseText := strings.Builder{}
	createdTime := time.Now().Unix()

	var writed, failed, finished bool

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

		var cozeResponse StreamResponse

		err := sonic.Unmarshal(data, &cozeResponse)
		if err != nil {
			log.Error("error unmarshalling stream response: " + err.Error())
			continue
		}

		if cozeResponse.Event == "error" {
			streamErr := streamError(cozeResponse.ErrorInformation, data)
			// Before any output the error is returned so the relay can retry.
			if !writed {
				return adaptor.DoResponseResult{}, streamErr
			}

			// the upstream failed mid-stream: pass the error on
			// instead of ending the stream as a success
			log.Errorf("response error: %+v", streamErr)
			_ = render.OpenaiObjectData(c, streamErr)
			failed = true

			break
		}

		response := StreamResponse2OpenAI(meta, &cozeResponse)
		if response == nil {
			continue
		}

		for _, choice := range response.Choices {
			responseText.WriteString(choice.Delta.StringContent())
		}

		response.Model = meta.OriginModel
		response.Created = createdTime

		_ = render.OpenaiObjectData(c, response)
		writed = true
		finished = finished || cozeResponse.IsFinish || cozeResponse.Event == "done"
	}

	// A read failure (e.g. the upstream connection dropped) must not be
	// reported to the client as a completed stream, and neither must a clean
	// EOF before the final chunk. After the final chunk the answer is already
	// complete.
	err := scanner.Err()
	if err == nil && writed && !finished {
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
			if !writed {
				return adaptor.DoResponseResult{}, streamErr
			}

			_ = render.OpenaiObjectData(c, streamErr)
			failed = true
		}
	}

	// A stream without a single event is not an answer: report it as a failure
	// instead of ending an empty stream as a success.
	if !writed {
		return adaptor.DoResponseResult{}, relaymodel.EmptyStreamError(meta.Mode)
	}

	if !failed {
		render.OpenaiDone(c)
	}

	return adaptor.DoResponseResult{Usage: openai.ResponseText2Usage(
		responseText.String(),
		meta.ActualModel,
		int64(meta.RequestUsage.InputTokens),
	).ToModelUsage()}, nil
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

	log := common.GetLogger(c)

	var cozeResponse Response

	err := sonic.ConfigDefault.NewDecoder(resp.Body).Decode(&cozeResponse)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	if cozeResponse.Code != 0 {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIErrorWithMessage(
			cozeResponse.Msg,
			cozeResponse.Code,
			http.StatusBadGateway,
		)
	}

	fullTextResponse := Response2OpenAI(meta, &cozeResponse)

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

	_, err = c.Writer.Write(jsonResponse)
	if err != nil {
		log.Warnf("write response body failed: %v", err)
	}

	var responseText string
	if len(fullTextResponse.Choices) > 0 {
		responseText = fullTextResponse.Choices[0].Message.StringContent()
	}

	return adaptor.DoResponseResult{
			Usage: openai.ResponseText2Usage(responseText, meta.ActualModel, int64(meta.RequestUsage.InputTokens)).
				ToModelUsage(),
		},
		nil
}
