// Package aws provides the AWS adaptor for the relay service.
package aws

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
)

func OpenaiHandler(meta *meta.Meta, c *gin.Context) (adaptor.DoResponseResult, adaptor.Error) {
	resp, ok := meta.Get(ResponseOutput)
	if !ok {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIErrorWithMessage(
			"missing response",
			nil,
			http.StatusInternalServerError,
		)
	}

	awsResp, ok := resp.(*bedrockruntime.InvokeModelOutput)
	if !ok {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIErrorWithMessage(
			"unknow response type",
			nil,
			http.StatusInternalServerError,
		)
	}

	openaiResp, adaptorErr := anthropic.Response2OpenAI(meta, awsResp.Body)
	if adaptorErr != nil {
		return adaptor.DoResponseResult{}, adaptorErr
	}

	jsonBody, err := sonic.Marshal(openaiResp)
	if err != nil {
		responseErr := relaymodel.WrapperOpenAIErrorWithMessage(
			err.Error(),
			nil,
			http.StatusInternalServerError,
		)

		return adaptor.DoResponseResult{
			Usage:      openaiResp.Usage.ToModelUsage(),
			UpstreamID: openaiResp.ID,
		}, responseErr
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(jsonBody)))
	_, _ = c.Writer.Write(jsonBody)

	return adaptor.DoResponseResult{
		Usage:      openaiResp.Usage.ToModelUsage(),
		UpstreamID: openaiResp.ID,
	}, nil
}

func OpenaiStreamHandler(
	meta *meta.Meta,
	c *gin.Context,
) (adaptor.DoResponseResult, adaptor.Error) {
	resp, ok := meta.Get(ResponseOutput)
	if !ok {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIErrorWithMessage(
			"missing response",
			nil,
			http.StatusInternalServerError,
		)
	}

	awsResp, ok := resp.(*bedrockruntime.InvokeModelWithResponseStreamOutput)
	if !ok {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIErrorWithMessage(
			"unknow response type",
			nil,
			http.StatusInternalServerError,
		)
	}

	stream := awsResp.GetStream()
	defer stream.Close()

	responseText := strings.Builder{}

	var (
		usage      *relaymodel.ChatUsage
		writed     bool
		finished   bool
		failed     bool
		upstreamID string
	)

	streamState := anthropic.NewStreamState()

	log := common.GetLogger(c)

loop:
	for event := range stream.Events() {
		switch v := event.(type) {
		case *types.ResponseStreamMemberChunk:
			response, err := streamState.StreamResponse2OpenAI(meta, v.Value.Bytes)
			if err != nil {
				if writed {
					log.Errorf("response error: %+v", err)

					if !anthropic.IsStreamErrorEvent(v.Value.Bytes) {
						continue
					}

					// the upstream failed mid-stream: pass the error on
					// instead of ending the stream as a success
					_ = render.OpenaiObjectData(c, err)
					failed = true

					break loop
				}

				if usage == nil {
					usage = &relaymodel.ChatUsage{}
				}

				if response != nil && response.Usage != nil {
					usage = response.Usage
				} else if usage.PromptTokens == 0 || usage.TotalTokens == 0 {
					complateTokens := openai.CountTokenText(
						responseText.String(),
						meta.OriginModel,
					)
					usage = &relaymodel.ChatUsage{
						PromptTokens:     int64(meta.RequestUsage.InputTokens),
						CompletionTokens: complateTokens,
						TotalTokens:      int64(meta.RequestUsage.InputTokens) + complateTokens,
					}
				}

				return adaptor.DoResponseResult{Usage: usage.ToModelUsage()}, err
			}

			if isMessageStop(v.Value.Bytes) {
				finished = true
			}

			// Capture upstream ID from response ID
			if response != nil && response.ID != "" && upstreamID == "" {
				upstreamID = response.ID
			}

			if response == nil {
				continue
			}

			switch {
			case response.Usage != nil:
				usage = response.Usage

				responseText.Reset()
			case usage == nil:
				for _, choice := range response.Choices {
					responseText.WriteString(choice.Delta.StringContent())
				}
			default:
				response.Usage = usage
			}

			_ = render.OpenaiObjectData(c, response)
			writed = true
		case *types.UnknownUnionMember:
			log.Error("unknown tag: " + v.Tag)
			continue
		default:
			log.Errorf("union is nil or unknown type: %v", v)
			continue
		}
	}

	// A Bedrock mid-stream failure is reported on stream.Err(), not as a chunk,
	// and a clean EOF before message_stop also leaves the reply cut off.
	// Before any output it is returned so the relay can retry.
	if !failed {
		if streamErr := streamCutError(stream.Err(), writed, finished); streamErr != nil {
			if !writed {
				return adaptor.DoResponseResult{}, bedrockStreamError(meta, streamErr)
			}

			// the upstream failed mid-stream: pass the error on
			// instead of ending the stream as a success
			log.Errorf("response error: %+v", streamErr)
			_ = render.OpenaiObjectData(c, bedrockStreamError(meta, streamErr))
			failed = true
		}
	}

	if usage == nil {
		completionTokens := openai.CountTokenText(responseText.String(), meta.OriginModel)
		promptTokens := int64(meta.RequestUsage.InputTokens)
		usage = &relaymodel.ChatUsage{
			PromptTokens:     promptTokens,
			CompletionTokens: completionTokens,
			TotalTokens:      promptTokens + completionTokens,
		}

		if !failed {
			_ = render.OpenaiObjectData(c, &relaymodel.ChatCompletionsStreamResponse{
				ID:      openai.ChatCompletionID(),
				Model:   meta.OriginModel,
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

func bedrockStreamError(meta *meta.Meta, err error) adaptor.Error {
	// Status codes are the HTTPError traits on the InvokeModelWithResponseStream
	// exception members. Anything else is still an upstream failure.
	status := http.StatusBadGateway

	switch {
	case errors.As(err, new(*types.ModelStreamErrorException)):
		status = http.StatusFailedDependency
	case errors.As(err, new(*types.ThrottlingException)):
		status = http.StatusTooManyRequests
	case errors.As(err, new(*types.ServiceUnavailableException)):
		status = http.StatusServiceUnavailable
	case errors.As(err, new(*types.InternalServerException)):
		status = http.StatusInternalServerError
	case errors.As(err, new(*types.ModelTimeoutException)):
		status = http.StatusRequestTimeout
	case errors.As(err, new(*types.ValidationException)):
		status = http.StatusBadRequest
	}

	return relaymodel.WrapperError(
		meta.Mode,
		status,
		err,
		relaymodel.WithType(relaymodel.ErrorTypeUpstream),
	)
}

func isMessageStop(data []byte) bool {
	if !bytes.Contains(data, []byte("message_stop")) {
		return false
	}

	node, err := common.GetJSONNodeNoCopy(data, "type")
	if err != nil || node.TypeSafe() != ast.V_STRING {
		return false
	}

	name, err := node.String()

	return err == nil && name == "message_stop"
}

func streamCutError(streamErr error, writed, finished bool) error {
	if finished {
		return nil
	}

	if streamErr != nil {
		return streamErr
	}

	if writed {
		return errors.New("stream ended before message_stop")
	}

	return nil
}
