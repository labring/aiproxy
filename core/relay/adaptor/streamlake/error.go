package streamlake

import (
	"net/http"
	"strings"

	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
)

// ErrorHandler reports a response of the upstream that failed in the format of
// the request. The upstream answers a request that comes too soon with HTTP
// 400, which is a rate limit.
func ErrorHandler(mt *meta.Meta, resp *http.Response) adaptor.Error {
	statusCode, openAIError := openai.GetError(resp)

	switch {
	case strings.Contains(openAIError.Message, "Request rate increased too quickl"):
		statusCode = http.StatusTooManyRequests
		openAIError.Type = "rate_limit_error"
	case openAIError.Code == "system_unsafe" || openAIError.Type == "unsafe_request":
		statusCode = http.StatusBadRequest
	}

	return openai.ErrorToClient(mt, statusCode, openAIError)
}
