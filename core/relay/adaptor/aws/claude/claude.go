// Package aws provides the AWS adaptor for the relay service.
package aws

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
)

func Handler(meta *meta.Meta, c *gin.Context) (adaptor.DoResponseResult, adaptor.Error) {
	resp, ok := meta.Get(ResponseOutput)
	if !ok {
		return adaptor.DoResponseResult{}, relaymodel.WrapperAnthropicErrorWithMessage(
			"missing response",
			relaymodel.ErrorTypeAIPROXY,
			http.StatusInternalServerError,
		)
	}

	awsResp, ok := resp.(*bedrockruntime.InvokeModelOutput)
	if !ok {
		return adaptor.DoResponseResult{}, relaymodel.WrapperAnthropicErrorWithMessage(
			"unknown response type",
			relaymodel.ErrorTypeAIPROXY,
			http.StatusInternalServerError,
		)
	}

	usage, upstreamID, adaptorErr := anthropic.ResponseUsage(meta, awsResp.Body)
	if adaptorErr != nil {
		return adaptor.DoResponseResult{}, adaptorErr
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(awsResp.Body)))
	_, _ = c.Writer.Write(awsResp.Body)

	return adaptor.DoResponseResult{
		Usage:      usage,
		UpstreamID: upstreamID,
	}, nil
}

func StreamHandler(meta *meta.Meta, c *gin.Context) (adaptor.DoResponseResult, adaptor.Error) {
	resp, ok := meta.Get(ResponseOutput)
	if !ok {
		return adaptor.DoResponseResult{}, relaymodel.WrapperAnthropicErrorWithMessage(
			"missing response",
			relaymodel.ErrorTypeAIPROXY,
			http.StatusInternalServerError,
		)
	}

	awsResp, ok := resp.(*bedrockruntime.InvokeModelWithResponseStreamOutput)
	if !ok {
		return adaptor.DoResponseResult{}, relaymodel.WrapperAnthropicErrorWithMessage(
			"unknown response type",
			relaymodel.ErrorTypeAIPROXY,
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

	for event := range stream.Events() {
		switch v := event.(type) {
		case *types.ResponseStreamMemberChunk:
			data := v.Value.Bytes

			response, err := streamState.StreamResponse2OpenAI(meta, v.Value.Bytes)
			if err != nil {
				if writed {
					log.Errorf("response error: %+v", err)

					if anthropic.IsStreamErrorEvent(data) {
						failed = true
					}
				} else {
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

					return adaptor.DoResponseResult{
						Usage: usage.ToModelUsage(),
					}, anthropic.StreamEventError(data)
				}
			}

			if isMessageStop(data) {
				finished = true
			}

			// Capture upstream ID from response ID
			if response != nil && response.ID != "" && upstreamID == "" {
				upstreamID = response.ID
			}

			if response != nil {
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
			}

			render.ClaudeData(c, data)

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
	// Before any output it is returned so the relay can retry; after output the
	// client is told with an error event, which ends an Anthropic stream.
	if !failed {
		if streamErr := streamCutError(stream.Err(), writed, finished); streamErr != nil {
			if !writed {
				return adaptor.DoResponseResult{}, bedrockStreamError(meta, streamErr)
			}

			log.Errorf("response error: %+v", streamErr)
			_ = render.ClaudeEventObjectData(c, "error", bedrockStreamError(meta, streamErr))
		}
	}

	if usage == nil {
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

	return adaptor.DoResponseResult{
		Usage:      usage.ToModelUsage(),
		UpstreamID: upstreamID,
	}, nil
}
