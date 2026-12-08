package anthropic

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

// GetError reads the error of a response of the upstream. The failure to read
// the response is reported as the failure of the upstream, with the status it
// answered with.
func GetError(resp *http.Response) (int, relaymodel.AnthropicError) {
	defer resp.Body.Close()

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return reportedError(resp.StatusCode, relaymodel.AnthropicError{
			Type:    relaymodel.ErrorTypeUpstream,
			Message: err.Error(),
		})
	}

	return GetErrorWithBody(resp.StatusCode, respBody)
}

// GetErrorWithBody reads the error in the body of a response of the upstream
// that answered with the status code. A body that carries no error, such as
// the page a gateway answers with, is the message of the error.
func GetErrorWithBody(statusCode int, respBody []byte) (int, relaymodel.AnthropicError) {
	e, isJSON := parseError(respBody)
	if !isJSON || e.Error == (relaymodel.AnthropicError{}) {
		e.Error = relaymodel.AnthropicError{Message: string(respBody)}
	}

	return reportedError(statusCode, e.Error)
}

// parseError reads the body of a response of the upstream as the error it
// carries, and reports whether the body is JSON.
func parseError(respBody []byte) (relaymodel.AnthropicErrorResponse, bool) {
	var e relaymodel.AnthropicErrorResponse

	return e, sonic.Unmarshal(respBody, &e) == nil
}

// reportedError returns an error of the upstream as the proxy reports it: with
// the status it is answered with, a message, and the type of a failure of the
// upstream when the upstream named none.
func reportedError(statusCode int, e relaymodel.AnthropicError) (int, relaymodel.AnthropicError) {
	statusCode = errorStatus(statusCode, e)

	if e.Message == "" {
		e.Message = fmt.Sprintf("bad response status code %d", statusCode)
	}

	if e.Type == "" {
		e.Type = relaymodel.ErrorTypeUpstream
	}

	return statusCode, e
}

// errorStatus returns the status an error of the API is reported with: the one
// the upstream answered with, or the one its type calls for when it arrives
// with none. Two of its errors are reported with another status than the one
// they arrive with:
//
// status 400 {"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance
// is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase
// credits."}}
// status 529 {Message:Overloaded Type:overloaded_error Param:}
func errorStatus(statusCode int, e relaymodel.AnthropicError) int {
	switch {
	case strings.Contains(e.Message, "balance is too low"):
		return http.StatusPaymentRequired
	case e.Type == "overloaded_error" || strings.Contains(e.Message, "Overloaded"):
		return http.StatusTooManyRequests
	case statusCode >= http.StatusBadRequest:
		return statusCode
	}

	return errorTypeStatus(e.Type)
}

// errorTypeStatus returns the status an error of the API is reported with from
// its type.
func errorTypeStatus(typ string) int {
	switch typ {
	case "authentication_error":
		return http.StatusUnauthorized
	case "permission_error":
		return http.StatusForbidden
	case "not_found_error":
		return http.StatusNotFound
	case "request_too_large":
		return http.StatusRequestEntityTooLarge
	case "rate_limit_error":
		return http.StatusTooManyRequests
	case "api_error":
		return http.StatusInternalServerError
	}

	return http.StatusBadRequest
}

// errorInBody reports the error that the upstream sent in the body of a
// response with HTTP 200: an error of the API, {"type":"error","error":{...}},
// or the error of a gateway in front of it, {"error":{...}}. An error of the
// API is reported with the status its type calls for, and the error of a
// gateway as the failure of the upstream. It returns nil for a body that
// carries no error and for a body that is not JSON.
func errorInBody(respBody []byte) (int, *relaymodel.AnthropicError) {
	e, isJSON := parseError(respBody)
	if !isJSON {
		return 0, nil
	}

	// An error of the API arrives with no status, and the error of a gateway is
	// the failure of the upstream.
	statusCode := http.StatusBadGateway
	switch {
	case e.Type == "error":
		statusCode = http.StatusOK
	case e.Error == (relaymodel.AnthropicError{}):
		return 0, nil
	}

	statusCode, reported := reportedError(statusCode, e.Error)

	return statusCode, &reported
}

// ResponseError reads the error the upstream sent in the body of a response
// with HTTP 200, which was read into response. An answer is a message, so the
// body of any other response is read as an error: looking for the error in the
// text of an answer costs a scan of the whole body.
func ResponseError(
	respBody []byte,
	response *relaymodel.ClaudeResponse,
) (int, *relaymodel.AnthropicError) {
	if response.Type == relaymodel.ClaudeTypeMessage {
		return 0, nil
	}

	return errorInBody(respBody)
}

// StreamEventError reports an event of a stream that the proxy could not
// convert to a Claude client: an event that is not valid JSON, or an error the
// upstream sent as an event, which is the only valid event the conversion
// fails on.
func StreamEventError(data []byte) adaptor.Error {
	var event relaymodel.ClaudeStreamResponse

	if err := sonic.Unmarshal(data, &event); err != nil {
		return relaymodel.WrapperAnthropicError(
			err,
			"unmarshal_response",
			http.StatusInternalServerError,
		)
	}

	statusCode, e := GetErrorWithBody(http.StatusOK, data)

	return relaymodel.NewAnthropicError(statusCode, e)
}

// ErrorHandler reports a response of the upstream that failed to a Claude
// client.
func ErrorHandler(resp *http.Response) adaptor.Error {
	statusCode, e := GetError(resp)

	return relaymodel.NewAnthropicError(statusCode, e)
}

// OpenAIErrorHandler reports a response of the upstream that failed to an
// OpenAI client.
func OpenAIErrorHandler(resp *http.Response) adaptor.Error {
	statusCode, e := GetError(resp)

	return OpenAIError(statusCode, e)
}

// OpenAIErrorHandlerWithBody reports the error in the body of a response of
// the upstream that answered with the status code to an OpenAI client.
func OpenAIErrorHandlerWithBody(statusCode int, respBody []byte) adaptor.Error {
	statusCode, e := GetErrorWithBody(statusCode, respBody)

	return OpenAIError(statusCode, e)
}

// OpenAIError reports an error of the upstream to an OpenAI client. The OpenAI
// API names its errors like the Claude API does, so the error keeps its type.
func OpenAIError(statusCode int, e relaymodel.AnthropicError) adaptor.Error {
	return relaymodel.NewOpenAIError(statusCode, relaymodel.OpenAIError{
		Code:    e.Type,
		Message: e.Message,
		Type:    e.Type,
	})
}

// GeminiErrorHandler reports a response of the upstream that failed to a
// Gemini client.
func GeminiErrorHandler(resp *http.Response) adaptor.Error {
	statusCode, e := GetError(resp)

	return GeminiError(statusCode, e)
}

// GeminiErrorHandlerWithBody reports the error in the body of a response of
// the upstream that answered with the status code to a Gemini client.
func GeminiErrorHandlerWithBody(statusCode int, respBody []byte) adaptor.Error {
	statusCode, e := GetErrorWithBody(statusCode, respBody)

	return GeminiError(statusCode, e)
}

// GeminiError reports an error of the upstream to a Gemini client.
func GeminiError(statusCode int, e relaymodel.AnthropicError) adaptor.Error {
	return relaymodel.NewGeminiError(statusCode, relaymodel.GeminiError{
		Message: e.Message,
		Status:  geminiStatus(statusCode, e.Type),
		Code:    statusCode,
	})
}

// geminiStatus returns the status of the Gemini API for an error of the Claude
// API: the one its type names, or else the one of the status it is reported
// with. An error the upstream sent without a type is the failure of the
// upstream, as it is for every client format.
func geminiStatus(statusCode int, typ string) string {
	if typ == relaymodel.ErrorTypeUpstream {
		return typ
	}

	switch typ {
	case "invalid_request_error", "request_too_large":
		return "INVALID_ARGUMENT"
	case "authentication_error":
		return "UNAUTHENTICATED"
	case "permission_error":
		return "PERMISSION_DENIED"
	case "not_found_error":
		return "NOT_FOUND"
	case "rate_limit_error":
		return "RESOURCE_EXHAUSTED"
	case "overloaded_error":
		return "UNAVAILABLE"
	}

	switch statusCode {
	case http.StatusBadRequest:
		return "INVALID_ARGUMENT"
	case http.StatusUnauthorized:
		return "UNAUTHENTICATED"
	case http.StatusForbidden:
		return "PERMISSION_DENIED"
	case http.StatusNotFound:
		return "NOT_FOUND"
	case http.StatusTooManyRequests:
		return "RESOURCE_EXHAUSTED"
	case http.StatusBadGateway, http.StatusServiceUnavailable:
		return "UNAVAILABLE"
	}

	if statusCode >= http.StatusInternalServerError {
		return "INTERNAL"
	}

	return "UNKNOWN"
}
