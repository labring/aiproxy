package aws

import (
	"net/http"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
	relayutils "github.com/labring/aiproxy/core/relay/utils"
)

func handleGeminiRequest(meta *meta.Meta, request *http.Request) ([]byte, error) {
	// Convert Gemini format to Claude format
	claudeReq, err := anthropic.ConvertGeminiRequestToStruct(meta, request)
	if err != nil {
		return nil, err
	}

	// AWS Bedrock doesn't use model field in request body
	claudeReq.Model = ""

	// Store stream flag and set it to false for AWS
	meta.Set("stream", claudeReq.Stream)
	claudeReq.Stream = false

	req := Request{
		AnthropicVersion: anthropicVersion,
		ClaudeRequest:    claudeReq,
	}

	return relayutils.SortedRequestJSON.Marshal(req)
}

func GeminiHandler(meta *meta.Meta, c *gin.Context) (adaptor.DoResponseResult, adaptor.Error) {
	// Get the response output from meta
	resp, ok := meta.Get(ResponseOutput)
	if !ok {
		return adaptor.DoResponseResult{}, relaymodel.WrapperGeminiErrorWithMessage(
			"response output not found in meta",
			http.StatusInternalServerError,
		)
	}

	// Cast to AWS response type
	awsResp, ok := resp.(*bedrockruntime.InvokeModelOutput)
	if !ok {
		return adaptor.DoResponseResult{}, relaymodel.WrapperGeminiErrorWithMessage(
			"unknown response type",
			http.StatusInternalServerError,
		)
	}

	// Parse Claude response
	var claudeResp relaymodel.ClaudeResponse
	if err := sonic.Unmarshal(awsResp.Body, &claudeResp); err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperGeminiError(
			err,
			http.StatusInternalServerError,
		)
	}

	// An error the upstream sends in the body of a response with HTTP 200 is
	// reported as one, so that the relay retries the request.
	if statusCode, e := anthropic.ResponseError(awsResp.Body, &claudeResp); e != nil {
		return adaptor.DoResponseResult{}, anthropic.GeminiError(statusCode, *e)
	}

	// Convert to Gemini format
	geminiResp := anthropic.ConvertClaudeToGeminiResponse(meta, &claudeResp)

	// Marshal and send
	data, err := sonic.Marshal(geminiResp)
	if err != nil {
		responseErr := relaymodel.WrapperGeminiError(
			err,
			http.StatusInternalServerError,
		)

		return adaptor.DoResponseResult{
			Usage: claudeResp.Usage.ToOpenAIUsage().ToModelUsage(),
		}, responseErr
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	_, _ = c.Writer.Write(data)

	return adaptor.DoResponseResult{
		Usage:      claudeResp.Usage.ToOpenAIUsage().ToModelUsage(),
		UpstreamID: claudeResp.ID,
	}, nil
}

func GeminiStreamHandler(
	meta *meta.Meta,
	c *gin.Context,
) (adaptor.DoResponseResult, adaptor.Error) {
	// Get the response output from meta
	resp, ok := meta.Get(ResponseOutput)
	if !ok {
		return adaptor.DoResponseResult{}, relaymodel.WrapperGeminiErrorWithMessage(
			"response output not found in meta",
			http.StatusInternalServerError,
		)
	}

	// Cast to AWS streaming response type
	awsResp, ok := resp.(*bedrockruntime.InvokeModelWithResponseStreamOutput)
	if !ok {
		return adaptor.DoResponseResult{}, relaymodel.WrapperGeminiErrorWithMessage(
			"unknown response type",
			http.StatusInternalServerError,
		)
	}

	stream := awsResp.GetStream()
	defer stream.Close()

	log := common.GetLogger(c)

	usage := model.Usage{}
	upstreamID := ""
	writed := false
	finished := false

	streamState := anthropic.NewGeminiStreamState()

	for event := range stream.Events() {
		switch v := event.(type) {
		case *types.ResponseStreamMemberChunk:
			// Parse the chunk as Claude stream response
			var claudeResp relaymodel.ClaudeStreamResponse
			if err := sonic.Unmarshal(v.Value.Bytes, &claudeResp); err != nil {
				log.Errorf("error unmarshalling stream chunk: %+v", err)
				continue
			}

			if claudeResp.Type == "error" {
				streamErr := anthropic.GeminiErrorHandlerWithBody(
					http.StatusBadRequest,
					v.Value.Bytes,
				)
				if !writed {
					return adaptor.DoResponseResult{
						Usage:      usage,
						UpstreamID: upstreamID,
					}, streamErr
				}

				log.Errorf("response error: %+v", streamErr)
				_ = render.GeminiObjectData(c, streamErr)

				return adaptor.DoResponseResult{
					Usage:      usage,
					UpstreamID: upstreamID,
				}, nil
			}

			if claudeResp.Type == "message_stop" {
				finished = true
			}

			if claudeResp.Message != nil && claudeResp.Message.ID != "" && upstreamID == "" {
				upstreamID = claudeResp.Message.ID
			}

			// Convert to Gemini format
			geminiResp := streamState.ConvertClaudeStreamToGemini(
				meta,
				&claudeResp,
			)
			if geminiResp != nil {
				_ = render.GeminiObjectData(c, geminiResp)
				writed = true

				// Update usage metadata
				if geminiResp.UsageMetadata != nil {
					usage = geminiResp.UsageMetadata.ToModelUsage()
				}

				if billed, ok := streamState.BilledUsage(); ok {
					usage = billed
				}
			}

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
	// client is told with an error chunk, which ends a Gemini stream.
	if streamErr := streamCutError(stream.Err(), writed, finished); streamErr != nil {
		if !writed {
			return adaptor.DoResponseResult{}, bedrockStreamError(meta, streamErr)
		}

		log.Errorf("response error: %+v", streamErr)
		_ = render.GeminiObjectData(c, bedrockStreamError(meta, streamErr))
	}

	return adaptor.DoResponseResult{
		Usage:      usage,
		UpstreamID: upstreamID,
	}, nil
}
