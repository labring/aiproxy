package ollama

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

// errorResponse is the body of a response of the upstream that carries an
// error: its message.
type errorResponse struct {
	Error string `json:"error"`
}

// responseError converts an error reported inside a 200 response body.
func responseError(message string) adaptor.Error {
	return relaymodel.WrapperOpenAIErrorWithMessage(
		message,
		relaymodel.ErrorCodeBadResponse,
		http.StatusBadGateway,
		relaymodel.ErrorTypeUpstream,
	)
}

// ErrorHandler reports a response of the upstream that failed, with its
// status. A body that names no error, such as the page of a gateway, is the
// message of the failure.
func ErrorHandler(resp *http.Response) adaptor.Error {
	defer resp.Body.Close()

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return relaymodel.NewOpenAIError(resp.StatusCode, relaymodel.OpenAIError{
			Message: err.Error(),
			Type:    relaymodel.ErrorTypeUpstream,
			Code:    relaymodel.ErrorCodeBadResponse,
		})
	}

	var er errorResponse

	message := ""
	if sonic.Unmarshal(respBody, &er) == nil {
		message = er.Error
	}

	// A body that is not JSON, such as the page of a gateway, is the message of
	// the failure; without one the status names it.
	message = firstNonEmpty(
		message,
		strings.TrimSpace(conv.BytesToString(respBody)),
		fmt.Sprintf("bad response status code %d", resp.StatusCode),
	)

	return relaymodel.NewOpenAIError(resp.StatusCode, relaymodel.OpenAIError{
		Message: message,
		Type:    relaymodel.ErrorTypeUpstream,
		Code:    relaymodel.ErrorCodeBadResponse,
	})
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}

	return ""
}
