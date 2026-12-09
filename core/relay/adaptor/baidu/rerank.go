package baidu

import (
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

type RerankResponse struct {
	*Error
	Usage relaymodel.ChatUsage `json:"usage"`
}

func RerankHandler(
	_ *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	defer resp.Body.Close()

	log := common.GetLogger(c)

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"read_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	reRankResp := RerankResponse{}

	err = sonic.UnmarshalString(conv.BytesToString(respBody), &reRankResp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	if reRankResp.Error != nil && reRankResp.ErrorCode != 0 {
		return adaptor.DoResponseResult{}, ErrorHandler(reRankResp.Error)
	}

	respMap := make(map[string]any)

	err = sonic.UnmarshalString(conv.BytesToString(respBody), &respMap)
	if err != nil {
		responseErr := relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)

		return adaptor.DoResponseResult{
			Usage: reRankResp.Usage.ToModelUsage(),
		}, responseErr
	}

	delete(respMap, "model")
	delete(respMap, "usage")
	respMap["meta"] = &relaymodel.RerankMeta{
		Tokens: &relaymodel.RerankMetaTokens{
			InputTokens:  reRankResp.Usage.TotalTokens,
			OutputTokens: 0,
		},
	}
	respMap["result"] = respMap["results"]

	if results, ok := respMap["results"].([]any); ok {
		normalized := slices.Clone(results)

		for i, result := range results {
			entry, ok := result.(map[string]any)
			if !ok {
				continue
			}

			if document, ok := entry["document"].(string); ok {
				item := maps.Clone(entry)
				item["document"] = relaymodel.Document{Text: document}
				normalized[i] = item
			}
		}

		respMap["results"] = normalized
	}

	jsonData, err := sonic.Marshal(respMap)
	if err != nil {
		responseErr := relaymodel.WrapperOpenAIError(
			err,
			"marshal_response_body_failed",
			http.StatusInternalServerError,
		)

		return adaptor.DoResponseResult{
			Usage: reRankResp.Usage.ToModelUsage(),
		}, responseErr
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(jsonData)))

	_, err = c.Writer.Write(jsonData)
	if err != nil {
		log.Warnf("write response body failed: %v", err)
	}

	return adaptor.DoResponseResult{Usage: reRankResp.Usage.ToModelUsage()}, nil
}
