package gemini

import (
	"bytes"
	"net/http"
	"strconv"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/utils"
)

func ConvertEmbeddingRequest(
	meta *meta.Meta,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	request, err := utils.UnmarshalGeneralOpenAIRequest(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	request.Model = meta.ActualModel

	inputs := request.ParseInput()
	requests := make([]EmbeddingRequest, len(inputs))
	model := "models/" + request.Model

	for i, input := range inputs {
		requests[i] = EmbeddingRequest{
			Model:                model,
			OutputDimensionality: request.Dimensions,
			Content: relaymodel.GeminiChatContent{
				Parts: []*relaymodel.GeminiPart{
					{
						Text: input,
					},
				},
			},
		}
	}

	data, err := sonic.Marshal(BatchEmbeddingRequest{
		Requests: requests,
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
		return adaptor.DoResponseResult{}, OpenAIErrorHandler(resp)
	}

	defer resp.Body.Close()

	var geminiEmbeddingResponse EmbeddingResponse

	err := sonic.ConfigDefault.NewDecoder(resp.Body).Decode(&geminiEmbeddingResponse)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	// An error the upstream sends with HTTP 200 is reported as one, so that the
	// relay retries the request.
	if geminiEmbeddingResponse.Error != nil {
		statusCode, e := errorWithoutStatus(*geminiEmbeddingResponse.Error)

		return adaptor.DoResponseResult{}, OpenAIError(statusCode, e)
	}

	fullTextResponse := embeddingResponse2OpenAI(meta, &geminiEmbeddingResponse)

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

func embeddingResponse2OpenAI(
	meta *meta.Meta,
	response *EmbeddingResponse,
) *relaymodel.EmbeddingResponse {
	openAIEmbeddingResponse := relaymodel.EmbeddingResponse{
		Object: "list",
		Data:   make([]*relaymodel.EmbeddingResponseItem, 0, len(response.Embeddings)),
		Model:  meta.OriginModel,
		Usage: relaymodel.EmbeddingUsage{
			TotalTokens:  int64(meta.RequestUsage.InputTokens),
			PromptTokens: int64(meta.RequestUsage.InputTokens),
		},
	}
	for i, item := range response.Embeddings {
		openAIEmbeddingResponse.Data = append(
			openAIEmbeddingResponse.Data,
			&relaymodel.EmbeddingResponseItem{
				Object:    `embedding`,
				Index:     i,
				Embedding: item.Values,
			},
		)
	}

	return &openAIEmbeddingResponse
}
