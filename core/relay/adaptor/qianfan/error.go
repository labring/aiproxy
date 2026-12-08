package qianfan

import (
	"net/http"

	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
)

// ErrorHandler reports a response of the upstream that failed in the format of
// the request.
func ErrorHandler(mt *meta.Meta, resp *http.Response) adaptor.Error {
	statusCode, openAIError := openai.GetError(resp)
	if openAIError.Code == "system_unsafe" ||
		openAIError.Type == "unsafe_request" {
		statusCode = http.StatusBadRequest
	}

	return openai.ErrorToClient(mt, statusCode, openAIError)
}
