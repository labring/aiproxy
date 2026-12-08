package gemini

import (
	"fmt"
	"net/http"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

// GetError reads the error of a response of the upstream.
func GetError(resp *http.Response) (int, relaymodel.GeminiError) {
	defer resp.Body.Close()

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return resp.StatusCode, relaymodel.GeminiError{
			Message: err.Error(),
			Status:  relaymodel.ErrorTypeUpstream,
			Code:    resp.StatusCode,
		}
	}

	return resp.StatusCode, parseGeminiError(resp.StatusCode, respBody)
}

// ErrorHandler reports a response of the upstream that failed to a Gemini
// client.
func ErrorHandler(resp *http.Response) adaptor.Error {
	statusCode, e := GetError(resp)

	return GeminiError(statusCode, e)
}

// ErrorHandlerWithBody reports the error in the body of a response of the
// upstream that answered with the status code to a Gemini client.
func ErrorHandlerWithBody(statusCode int, respBody []byte) adaptor.Error {
	return GeminiError(statusCode, parseGeminiError(statusCode, respBody))
}

// OpenAIErrorHandler reports a response of the upstream that failed to an
// OpenAI client.
func OpenAIErrorHandler(resp *http.Response) adaptor.Error {
	statusCode, e := GetError(resp)

	return OpenAIError(statusCode, e)
}

// ClaudeErrorHandler reports a response of the upstream that failed to a
// Claude client.
func ClaudeErrorHandler(resp *http.Response) adaptor.Error {
	statusCode, e := GetError(resp)

	return ClaudeError(statusCode, e)
}

// OpenAIVideoErrorHandler reports a response of the upstream that failed to an
// OpenAI client of the video API.
func OpenAIVideoErrorHandler(resp *http.Response) adaptor.Error {
	defer resp.Body.Close()

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return relaymodel.NewOpenAIVideoError(resp.StatusCode, relaymodel.OpenAIVideoError{
			Detail: err.Error(),
		})
	}

	return OpenAIVideoErrorHandlerWithBody(resp.StatusCode, respBody)
}

// OpenAIVideoErrorHandlerWithBody reports the error in the body of a response
// of the upstream that answered with the status code to an OpenAI client of
// the video API.
func OpenAIVideoErrorHandlerWithBody(statusCode int, respBody []byte) adaptor.Error {
	return relaymodel.NewOpenAIVideoError(statusCode, relaymodel.OpenAIVideoError{
		Detail: parseGeminiError(statusCode, respBody).Message,
	})
}

// GeminiError reports an error of the upstream to a Gemini client.
func GeminiError(statusCode int, e relaymodel.GeminiError) adaptor.Error {
	return relaymodel.NewGeminiError(statusCode, e)
}

// OpenAIError reports an error of the upstream to an OpenAI client. The code
// of the error is the status of the Gemini API it names.
func OpenAIError(statusCode int, e relaymodel.GeminiError) adaptor.Error {
	err := relaymodel.OpenAIError{
		Message: e.Message,
		Type:    errorType(statusCode, e.Status),
	}

	if e.Status != "" {
		err.Code = e.Status
	}

	return relaymodel.NewOpenAIError(statusCode, err)
}

// ClaudeError reports an error of the upstream to a Claude client.
func ClaudeError(statusCode int, e relaymodel.GeminiError) adaptor.Error {
	return relaymodel.NewAnthropicError(statusCode, relaymodel.AnthropicError{
		Type:    errorType(statusCode, e.Status),
		Message: e.Message,
	})
}

// errorType returns the type an error of the Gemini API takes in the format of
// the OpenAI and Claude APIs, which name their errors alike: the one its
// status names, or else the one of the status it is reported with.
func errorType(statusCode int, status string) string {
	if status == relaymodel.ErrorTypeUpstream {
		return status
	}

	switch status {
	case "INVALID_ARGUMENT", "FAILED_PRECONDITION", "OUT_OF_RANGE":
		return "invalid_request_error"
	case "UNAUTHENTICATED":
		return "authentication_error"
	case "PERMISSION_DENIED":
		return "permission_error"
	case "NOT_FOUND":
		return "not_found_error"
	case "RESOURCE_EXHAUSTED":
		return "rate_limit_error"
	case "UNAVAILABLE":
		return "overloaded_error"
	}

	switch statusCode {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return "invalid_request_error"
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusRequestEntityTooLarge:
		return "request_too_large"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	}

	if statusCode >= http.StatusInternalServerError {
		return "api_error"
	}

	return "invalid_request_error"
}

// errorWithoutStatus returns an error the upstream sent in a response with
// HTTP 200, in its body or as a chunk of its stream: it is reported with the
// status it carries, or else as the failure of the upstream.
func errorWithoutStatus(e relaymodel.GeminiError) (int, relaymodel.GeminiError) {
	if e.Code < http.StatusBadRequest || e.Code > 599 {
		e.Code = http.StatusBadGateway
	}

	if e.Message == "" {
		e.Message = e.Status
	}

	return e.Code, e
}

func convertRequestError(meta *meta.Meta, message string) adaptor.Error {
	if meta == nil {
		return relaymodel.WrapperOpenAIErrorWithMessage(
			message,
			"invalid_request_error",
			http.StatusBadRequest,
		)
	}

	return relaymodel.WrapperErrorWithMessage(
		meta.Mode,
		http.StatusBadRequest,
		message,
		relaymodel.WithCode("invalid_request_error"),
	)
}

// parseGeminiError reads the body of a response of the upstream as the error
// it carries. A body that carries none, such as the page a gateway answers
// with, is the message of an error the upstream is reported to have failed
// with.
func parseGeminiError(statusCode int, respBody []byte) relaymodel.GeminiError {
	body := relaymodel.GeminiError{
		Message: string(respBody),
		Status:  relaymodel.ErrorTypeUpstream,
		Code:    statusCode,
	}

	var errResponse relaymodel.GeminiErrorResponse

	if sonic.Unmarshal(respBody, &errResponse) != nil {
		if body.Message == "" {
			body.Message = fmt.Sprintf("bad response status code %d", statusCode)
		}

		return body
	}

	e := errResponse.Error
	if e.Message == "" {
		e.Message = body.Message
	}

	if e.Message == "" {
		e.Message = fmt.Sprintf("bad response status code %d", statusCode)
	}

	if e.Code == 0 {
		e.Code = statusCode
	}

	return e
}

// readError converts a failure to read the upstream stream (for example a
// dropped connection) into an upstream error.
func readError(meta *meta.Meta, err error) adaptor.Error {
	return relaymodel.WrapperError(
		meta.Mode,
		http.StatusBadGateway,
		err,
		relaymodel.WithType(relaymodel.ErrorTypeUpstream),
	)
}

// streamFinished reports whether a chunk of a Gemini stream ends the answer of
// a candidate: a read failure after it leaves the answer complete.
func streamFinished(response *relaymodel.GeminiChatResponse) bool {
	for _, candidate := range response.Candidates {
		if candidate != nil && candidate.FinishReason != "" {
			return true
		}
	}

	return false
}
