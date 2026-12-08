package xai

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

// errorResponse is the body of a failed response of the upstream. The API
// names the message of the error as a string, with its code beside it, and on
// other endpoints as the object of the OpenAI API.
type errorResponse struct {
	Error json.RawMessage `json:"error"`
	Code  any             `json:"code"`
}

// GetError reads the error of a response of the upstream.
func GetError(resp *http.Response) (int, relaymodel.OpenAIError) {
	defer resp.Body.Close()

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return resp.StatusCode, relaymodel.OpenAIError{
			Message: err.Error(),
			Type:    relaymodel.ErrorTypeUpstream,
			Code:    relaymodel.ErrorCodeBadResponse,
		}
	}

	return GetErrorWithBody(resp.StatusCode, respBody)
}

// GetErrorWithBody reads the error in the body of a response of the upstream
// that answered with the status code. A body that carries no error is reported
// as the failure of the upstream.
func GetErrorWithBody(statusCode int, respBody []byte) (int, relaymodel.OpenAIError) {
	openAIError := relaymodel.OpenAIError{
		Type:  relaymodel.ErrorTypeUpstream,
		Code:  relaymodel.ErrorCodeBadResponse,
		Param: strconv.Itoa(statusCode),
	}

	var errResponse errorResponse

	switch err := sonic.Unmarshal(respBody, &errResponse); {
	case err != nil:
		// A body that is not JSON, such as the page of a gateway, is the
		// message of the failure.
		openAIError.Message = conv.BytesToString(respBody)
	case len(errResponse.Error) > 0 && errResponse.Error[0] == '{':
		var nested relaymodel.OpenAIError

		if err := sonic.Unmarshal(errResponse.Error, &nested); err == nil {
			openAIError = nested
		}
	default:
		var message string

		if err := sonic.Unmarshal(errResponse.Error, &message); err == nil {
			openAIError.Message = message
			openAIError.Code = errResponse.Code
			openAIError.Param = ""
		}
	}

	if openAIError.Message == "" {
		openAIError.Message = fmt.Sprintf("bad response status code %d", statusCode)
	}

	if openAIError.Type == "" {
		openAIError.Type = relaymodel.ErrorTypeUpstream
	}

	if strings.Contains(openAIError.Message, "Incorrect API key provided") {
		statusCode = http.StatusUnauthorized
	}

	return statusCode, openAIError
}

// ErrorHandler reports a response of the upstream that failed in the format of
// the request.
func ErrorHandler(mt *meta.Meta, resp *http.Response) adaptor.Error {
	statusCode, openAIError := GetError(resp)

	return openai.ErrorToClient(mt, statusCode, openAIError)
}
