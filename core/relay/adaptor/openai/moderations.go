package openai

import (
	"bytes"
	"net/http"
	"strconv"

	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

// need to keep model import for model.Usage

func ConvertModerationsRequest(
	meta *meta.Meta,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	// A request that already names the deployed model passes through, and
	// the body is only marshaled when the mapping applies.
	if hasModel(&node, meta.ActualModel) {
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

	if _, err = node.Set("model", ast.NewString(meta.ActualModel)); err != nil {
		return adaptor.ConvertResult{}, err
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

func ModerationsHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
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
	// place of the results.
	if !hasArray(&node, "results") {
		if upstreamErr := upstreamErrorFromNode(&node); upstreamErr != nil {
			return adaptor.DoResponseResult{}, upstreamErr
		}
	}

	// The response already reports the requested model, so it can be forwarded
	// as is instead of being re-serialized.
	newData := respBody
	if !hasModel(&node, meta.OriginModel) {
		_, err = node.Set("model", ast.NewString(meta.OriginModel))
		if err != nil {
			return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
				err,
				"set_model_failed",
				http.StatusInternalServerError,
			)
		}

		newData, err = node.MarshalJSON()
		if err != nil {
			return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
				err,
				"marshal_response_body_failed",
				http.StatusInternalServerError,
			)
		}
	}

	usage := model.Usage{
		InputTokens: meta.RequestUsage.InputTokens,
		TotalTokens: meta.RequestUsage.InputTokens,
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(newData)))

	_, err = c.Writer.Write(newData)
	if err != nil {
		log.Warnf("write response body failed: %v", err)
	}

	return adaptor.DoResponseResult{Usage: usage}, nil
}
