package openai

import (
	"bytes"
	"net/http"
	"strconv"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/utils"
)

// need to keep model import for model.ZeroNullInt64

func ConvertRerankRequest(
	meta *meta.Meta,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return adaptor.ConvertResult{}, utils.ConvertRequestError(meta, err.Error())
	}

	// A request that already names the deployed model and carries no
	// multimodal content passes through, and the body is only marshaled
	// when a rewrite applies.
	changed := false

	if !hasModel(&node, meta.ActualModel) {
		if _, err := node.Set("model", ast.NewString(meta.ActualModel)); err != nil {
			return adaptor.ConvertResult{}, err
		}

		changed = true
	}

	patchChanged, err := patchRerankMultimodalContent(&node)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	if changed || patchChanged {
		jsonData, err := node.MarshalJSON()
		if err != nil {
			return adaptor.ConvertResult{}, err
		}

		return adaptor.ConvertResult{
			Header: http.Header{
				"Content-Type":   {"application/json"},
				"Content-Length": {strconv.Itoa(len(jsonData))},
			},
			Body: bytes.NewReader(jsonData),
		}, nil
	}

	body, err := common.GetRequestBodyReusable(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return adaptor.ConvertResult{
		Header: http.Header{
			"Content-Type":   {"application/json"},
			"Content-Length": {strconv.Itoa(len(body))},
		},
		Body: bytes.NewReader(body),
	}, nil
}

func patchRerankMultimodalContent(node *ast.Node) (bool, error) {
	changed := false

	if query := node.Get("query"); query.Exists() {
		itemChanged, err := patchRerankContentItem(query)
		if err != nil {
			return false, err
		}

		changed = changed || itemChanged
	}

	documents := node.Get("documents")
	if !documents.Exists() || documents.TypeSafe() != ast.V_ARRAY {
		return changed, nil
	}

	err := documents.ForEach(func(_ ast.Sequence, item *ast.Node) bool {
		itemChanged, err := patchRerankContentItem(item)
		if err != nil {
			return false
		}

		changed = changed || itemChanged

		return true
	})
	if err != nil {
		return false, err
	}

	return changed, nil
}

func patchRerankContentItem(item *ast.Node) (bool, error) {
	if item == nil || !item.Exists() || item.TypeSafe() != ast.V_OBJECT {
		return false, nil
	}

	if image, ok, err := rerankStringOrURLValue(item.Get("image_url")); err != nil || ok {
		if err != nil {
			return false, err
		}

		*item = ast.NewObject([]ast.Pair{
			ast.NewPair("image", ast.NewString(image)),
		})

		return true, nil
	}

	if text, ok, err := rerankStringOrURLValue(item.Get("text")); err != nil || ok {
		if err != nil {
			return false, err
		}

		*item = ast.NewObject([]ast.Pair{
			ast.NewPair("text", ast.NewString(text)),
		})

		return true, nil
	}

	if image, ok, err := rerankStringOrURLValue(item.Get("image")); err != nil || ok {
		if err != nil {
			return false, err
		}

		*item = ast.NewObject([]ast.Pair{
			ast.NewPair("image", ast.NewString(image)),
		})

		return true, nil
	}

	if item.Get("type").Exists() {
		if _, err := item.Unset("type"); err != nil {
			return false, err
		}

		return true, nil
	}

	return false, nil
}

func rerankStringOrURLValue(node *ast.Node) (string, bool, error) {
	if node == nil || !node.Exists() {
		return "", false, nil
	}

	switch node.TypeSafe() {
	case ast.V_STRING:
		value, err := node.String()
		return value, true, err
	case ast.V_OBJECT:
		urlNode := node.Get("url")
		if !urlNode.Exists() || urlNode.TypeSafe() != ast.V_STRING {
			return "", false, nil
		}

		value, err := urlNode.String()

		return value, true, err
	default:
		return "", false, nil
	}
}

func RerankHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	log := common.GetLogger(c)

	responseBody, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"read_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	var rerankResponse relaymodel.SlimRerankResponse

	err = sonic.UnmarshalString(conv.BytesToString(responseBody), &rerankResponse)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	// Some channels report a failure with HTTP 200, as an error body in the
	// place of the results. The member is located in the cached bytes
	// first: a response that carries its results passes through without
	// the body being parsed for editing.
	if resultsNode, resultsErr := common.GetJSONNodeNoCopy(
		responseBody,
		"results",
	); resultsErr != nil ||
		!hasNonEmptyArray(&resultsNode) {
		if node, nodeErr := common.GetJSONNodeNoCopy(responseBody); nodeErr == nil {
			if upstreamErr := upstreamErrorFromNode(&node); upstreamErr != nil {
				return adaptor.DoResponseResult{}, upstreamErr
			}
		}
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(responseBody)))

	_, err = c.Writer.Write(responseBody)
	if err != nil {
		log.Warnf("write response body failed: %v", err)
	}

	if rerankResponse.Meta.Tokens == nil {
		// Some OpenAI-compatible rerank APIs (e.g. Zhipu, Baidu v2) report
		// usage in an OpenAI-style "usage" object instead of "meta.tokens".
		if usage := rerankResponse.Usage; usage != nil &&
			(usage.PromptTokens > 0 || usage.TotalTokens > 0) {
			inputTokens := usage.PromptTokens
			if inputTokens <= 0 {
				inputTokens = usage.TotalTokens
			}

			return adaptor.DoResponseResult{Usage: model.Usage{
				InputTokens: model.ZeroNullInt64(inputTokens),
				TotalTokens: model.ZeroNullInt64(max(usage.TotalTokens, inputTokens)),
			}}, nil
		}

		return adaptor.DoResponseResult{Usage: model.Usage{
			InputTokens: meta.RequestUsage.InputTokens,
			TotalTokens: meta.RequestUsage.InputTokens,
		}}, nil
	}

	if rerankResponse.Meta.Tokens.InputTokens <= 0 {
		rerankResponse.Meta.Tokens.InputTokens = int64(meta.RequestUsage.InputTokens)
	}

	return adaptor.DoResponseResult{Usage: model.Usage{
		InputTokens:  model.ZeroNullInt64(rerankResponse.Meta.Tokens.InputTokens),
		OutputTokens: model.ZeroNullInt64(rerankResponse.Meta.Tokens.OutputTokens),
		TotalTokens: model.ZeroNullInt64(
			rerankResponse.Meta.Tokens.InputTokens + rerankResponse.Meta.Tokens.OutputTokens,
		),
	}}, nil
}
