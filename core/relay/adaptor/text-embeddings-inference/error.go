package textembeddingsinference

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/relay/adaptor"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

// RerankErrorResponse is the body of a failed response of the rerank endpoint:
// the message of the error and its type.
type RerankErrorResponse struct {
	Error     string `json:"error"`
	ErrorType string `json:"error_type"`
}

// EmbeddingsErrorResponse is the body of a failed response of the embeddings
// endpoint: the message of the error and its type.
type EmbeddingsErrorResponse struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

func RerankErrorHandler(resp *http.Response) adaptor.Error {
	defer resp.Body.Close()

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return failedResponse(resp.StatusCode, err.Error())
	}

	var errResp RerankErrorResponse

	if err := sonic.Unmarshal(respBody, &errResp); err == nil && errResp.Error != "" {
		return upstreamError(resp.StatusCode, errResp.Error, errResp.ErrorType)
	}

	return failedResponse(resp.StatusCode, conv.BytesToString(respBody))
}

func EmbeddingsErrorHandler(resp *http.Response) adaptor.Error {
	defer resp.Body.Close()

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return failedResponse(resp.StatusCode, err.Error())
	}

	var errResp EmbeddingsErrorResponse

	if err := sonic.Unmarshal(respBody, &errResp); err == nil && errResp.Message != "" {
		return upstreamError(resp.StatusCode, errResp.Message, errResp.Type)
	}

	return failedResponse(resp.StatusCode, conv.BytesToString(respBody))
}

// upstreamError reports the error of the upstream: its message, with the type
// the upstream gives it as the code.
func upstreamError(statusCode int, message, errorType string) adaptor.Error {
	code := any(errorType)
	if errorType == "" {
		code = relaymodel.ErrorCodeBadResponse
	}

	return relaymodel.NewOpenAIError(statusCode, relaymodel.OpenAIError{
		Message: message,
		Type:    relaymodel.ErrorTypeUpstream,
		Code:    code,
	})
}

// failedResponse reports a response that failed with a body that names no
// error, which the upstream sends in another format or not at all: the body is
// the message of the failure, and without one it is the status.
func failedResponse(statusCode int, body string) adaptor.Error {
	body = strings.TrimSpace(body)
	if body == "" {
		body = fmt.Sprintf("bad response status code %d", statusCode)
	}

	return relaymodel.NewOpenAIError(statusCode, relaymodel.OpenAIError{
		Message: body,
		Type:    relaymodel.ErrorTypeUpstream,
		Code:    relaymodel.ErrorCodeBadResponse,
	})
}
