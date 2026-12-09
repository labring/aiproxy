package openai

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/utils"
)

func ConvertEmbeddingsRequest(
	meta *meta.Meta,
	req *http.Request,
	inputToSlices bool,
	callback ...func(node *ast.Node) (bool, error),
) (adaptor.ConvertResult, error) {
	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return adaptor.ConvertResult{}, utils.ConvertRequestError(meta, err.Error())
	}

	changed := false

	for _, callback := range callback {
		if callback == nil {
			continue
		}

		callbackChanged, callbackErr := callback(&node)
		if callbackErr != nil {
			return adaptor.ConvertResult{}, callbackErr
		}

		changed = changed || callbackChanged
	}

	if !hasModel(&node, meta.ActualModel) {
		if _, err = node.Set("model", ast.NewString(meta.ActualModel)); err != nil {
			return adaptor.ConvertResult{}, err
		}

		changed = true
	}

	if inputToSlices {
		inputNode := node.Get("input")
		if inputNode.Exists() && inputNode.TypeSafe() == ast.V_STRING {
			inputString, err := inputNode.String()
			if err != nil {
				return adaptor.ConvertResult{}, err
			}

			input := ast.NewArray([]ast.Node{ast.NewString(inputString)})

			if _, err = node.Set("input", input); err != nil {
				return adaptor.ConvertResult{}, err
			}

			changed = true
		}
	}

	if !changed {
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

func GetEmbeddingsUsageFromNode(
	node *ast.Node,
) (*relaymodel.EmbeddingUsage, error) {
	usageNode := node.Get("usage")
	if usageNode == nil || usageNode.TypeSafe() == ast.V_NULL {
		return nil, nil
	}

	usageRaw, err := usageNode.Raw()
	if err != nil {
		if !errors.Is(err, ast.ErrNotExist) {
			return nil, err
		}
		return nil, nil
	}

	var usage relaymodel.EmbeddingUsage

	err = sonic.UnmarshalString(usageRaw, &usage)
	if err != nil {
		return nil, err
	}

	return &usage, nil
}

func EmbeddingsHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
	preHandler PreHandler,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	log := common.GetLogger(c)

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	node, err := common.GetValidatedJSONNode(respBody)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	// Some channels report a failure with HTTP 200, as an error body in the
	// place of the embeddings.
	if !hasArray(&node, "data") {
		if upstreamErr := upstreamErrorFromNode(&node); upstreamErr != nil {
			return adaptor.DoResponseResult{}, upstreamErr
		}
	}

	// patched tracks whether the response differs from what the upstream sent
	patched := false
	if preHandler != nil {
		patched, err = preHandler(meta, &node)
		if err != nil {
			return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
				err,
				"pre_handler_failed",
				http.StatusInternalServerError,
			)
		}
	}

	usage, err := GetEmbeddingsUsageFromNode(&node)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	if usage == nil ||
		(usage.TotalTokens == 0 && usage.PromptTokens == 0) {
		usage = &relaymodel.EmbeddingUsage{
			PromptTokens: int64(meta.RequestUsage.InputTokens),
			TotalTokens:  int64(meta.RequestUsage.InputTokens),
		}
		if meta.RequestUsage.ImageInputTokens != 0 {
			usage.PromptTokensDetails = &relaymodel.EmbeddingPromptTokensDetails{
				ImageTokens: int64(meta.RequestUsage.ImageInputTokens),
			}
		}

		_, err = node.Set("usage", ast.NewAny(usage))
		if err != nil {
			responseErr := relaymodel.WrapperOpenAIError(
				err,
				"set_usage_failed",
				http.StatusInternalServerError,
			)

			return adaptor.DoResponseResult{
				Usage: usage.ToModelUsage(),
			}, responseErr
		}

		patched = true
	} else if usage.TotalTokens != 0 && usage.PromptTokens == 0 { // some channels don't return prompt tokens
		usage.PromptTokens = usage.TotalTokens

		_, err = node.Set("usage", ast.NewAny(usage))
		if err != nil {
			responseErr := relaymodel.WrapperOpenAIError(
				err,
				"set_usage_failed",
				http.StatusInternalServerError,
			)

			return adaptor.DoResponseResult{
				Usage: usage.ToModelUsage(),
			}, responseErr
		}

		patched = true
	}

	// The response already reports the requested model and nothing was changed,
	// so it can be forwarded as is instead of being re-serialized.
	newData := respBody
	if patched || !hasModel(&node, meta.OriginModel) {
		_, err = node.Set("model", ast.NewString(meta.OriginModel))
		if err != nil {
			responseErr := relaymodel.WrapperOpenAIError(
				err,
				"set_model_failed",
				http.StatusInternalServerError,
			)

			return adaptor.DoResponseResult{
				Usage: usage.ToModelUsage(),
			}, responseErr
		}

		newData, err = node.MarshalJSON()
		if err != nil {
			responseErr := relaymodel.WrapperOpenAIError(
				err,
				"marshal_response_body_failed",
				http.StatusInternalServerError,
			)

			return adaptor.DoResponseResult{
				Usage: usage.ToModelUsage(),
			}, responseErr
		}
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(newData)))

	_, err = c.Writer.Write(newData)
	if err != nil {
		log.Warnf("write response body failed: %v", err)
	}

	return adaptor.DoResponseResult{Usage: usage.ToModelUsage()}, nil
}
