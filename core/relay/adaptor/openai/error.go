package openai

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

// errorResponse is the body of a response of the upstream that carries an
// error. Some upstreams send the code and the message of the error in place of
// the object.
type errorResponse struct {
	Error   relaymodel.OpenAIError `json:"error"`
	Code    any                    `json:"code"`
	Message string                 `json:"message"`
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
// that answered with the status code. A body that carries no error of the
// OpenAI API is reported as the failure of the upstream, and so is an error
// the upstream sent without a type.
func GetErrorWithBody(statusCode int, respBody []byte) (int, relaymodel.OpenAIError) {
	openAIError := relaymodel.OpenAIError{
		Type:  relaymodel.ErrorTypeUpstream,
		Code:  relaymodel.ErrorCodeBadResponse,
		Param: strconv.Itoa(statusCode),
	}

	var errResponse errorResponse

	err := sonic.Unmarshal(respBody, &errResponse)

	switch {
	case err != nil:
		// A body that is not JSON, such as the page of a gateway, is the
		// message of the failure.
		openAIError.Message = conv.BytesToString(respBody)
	case errResponse.Error.Message != "":
		// OpenAI format error, so we override the default one
		openAIError = errResponse.Error
	}

	if openAIError.Message == "" {
		openAIError.Message = fmt.Sprintf("bad response status code %d", statusCode)
	}

	if openAIError.Type == "" {
		openAIError.Type = relaymodel.ErrorTypeUpstream
	}

	if code, ok := openAIError.Code.(int64); ok && code >= 400 && code < 600 {
		statusCode = int(code)
	}

	if strings.HasPrefix(openAIError.Message, "tools is not supported in this model.") {
		statusCode = http.StatusBadRequest
	}

	return statusCode, openAIError
}

// errorInBody reads the error an upstream sent in the body of a response that
// succeeded, which some OpenAI-compatible upstreams do: as {"error":{...}}, or
// as the code and the message of the error without the object. It reports false
// for the body of an answer.
func errorInBody(statusCode int, respBody []byte) (relaymodel.OpenAIError, bool) {
	var body errorResponse

	if sonic.Unmarshal(respBody, &body) != nil {
		return relaymodel.OpenAIError{}, false
	}

	openAIError := relaymodel.OpenAIError{
		Type:  relaymodel.ErrorTypeUpstream,
		Code:  relaymodel.ErrorCodeBadResponse,
		Param: strconv.Itoa(statusCode),
	}

	switch {
	case body.Error.Message != "" || body.Error.Code != nil:
		if body.Error.Message != "" {
			openAIError = body.Error
		} else {
			openAIError.Message = "upstream returned an error in a 200 response"
		}

		if openAIError.Type == "" {
			openAIError.Type = relaymodel.ErrorTypeUpstream
		}
	case body.Message != "" && body.Code != nil && body.Code != float64(0) && body.Code != "0":
		openAIError.Message = body.Message
	default:
		return relaymodel.OpenAIError{}, false
	}

	return openAIError, true
}

// upstreamErrorFromBytes reports the error an upstream sent in the body of a
// response that succeeded to an OpenAI client. It returns nil for the body of
// an answer.
func upstreamErrorFromBytes(raw []byte) adaptor.Error {
	openAIError, ok := errorInBody(http.StatusOK, raw)
	if !ok {
		return nil
	}

	return OpenAIError(http.StatusBadGateway, openAIError)
}

// upstreamErrorFromNode reports the error an upstream sent in the body of a
// response that succeeded to an OpenAI client. It returns nil for the body of
// an answer.
func upstreamErrorFromNode(node *ast.Node) adaptor.Error {
	raw, err := node.Raw()
	if err != nil {
		return nil
	}

	return upstreamErrorFromBytes([]byte(raw))
}

// ErrorHandler reports a response of the upstream that failed to an OpenAI
// client.
func ErrorHandler(resp *http.Response) adaptor.Error {
	statusCode, openAIError := GetError(resp)

	return OpenAIError(statusCode, openAIError)
}

// ErrorHandlerWithBody reports the error in the body of a response of the
// upstream that answered with the status code to an OpenAI client.
func ErrorHandlerWithBody(statusCode int, respBody []byte) adaptor.Error {
	statusCode, openAIError := GetErrorWithBody(statusCode, respBody)

	return OpenAIError(statusCode, openAIError)
}

// OpenAIError reports an error of the upstream to an OpenAI client.
func OpenAIError(statusCode int, e relaymodel.OpenAIError) adaptor.Error {
	return relaymodel.NewOpenAIError(statusCode, e)
}

// ErrorToClient reports an error of the upstream in the format of the request.
func ErrorToClient(mt *meta.Meta, statusCode int, e relaymodel.OpenAIError) adaptor.Error {
	switch mt.Mode {
	case mode.Anthropic:
		return ClaudeError(statusCode, e)
	case mode.Gemini:
		return GeminiError(statusCode, e)
	default:
		return OpenAIError(statusCode, e)
	}
}

// ClaudeErrorHandler reports a response of the upstream that failed to a
// Claude client.
func ClaudeErrorHandler(resp *http.Response) adaptor.Error {
	statusCode, openAIError := GetError(resp)

	return ClaudeError(statusCode, openAIError)
}

// ClaudeError reports an error of the upstream to a Claude client. The Claude
// API names its errors like the OpenAI API does, so the error keeps its type.
func ClaudeError(statusCode int, e relaymodel.OpenAIError) adaptor.Error {
	return relaymodel.NewAnthropicError(statusCode, relaymodel.AnthropicError{
		Type:    claudeType(e.Type),
		Message: e.Message,
	})
}

// claudeType returns the type an error of the OpenAI API takes in the format of
// the Claude API.
func claudeType(typ string) string {
	if typ == "server_error" {
		return "api_error"
	}

	return typ
}

// GeminiErrorHandler reports a response of the upstream that failed to a
// Gemini client.
func GeminiErrorHandler(resp *http.Response) adaptor.Error {
	statusCode, openAIError := GetError(resp)

	return GeminiError(statusCode, openAIError)
}

// GeminiError reports an error of the upstream to a Gemini client. The status
// of the Gemini API is the one the type of the error names.
func GeminiError(statusCode int, e relaymodel.OpenAIError) adaptor.Error {
	return relaymodel.NewGeminiError(statusCode, relaymodel.GeminiError{
		Message: e.Message,
		Status:  geminiStatus(statusCode, e.Type),
		Code:    statusCode,
	})
}

// geminiStatus returns the status of the Gemini API for an error of the OpenAI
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

// VideoErrorHandler reports a response of the upstream that failed to an
// OpenAI client of the video API.
func VideoErrorHandler(resp *http.Response) adaptor.Error {
	defer resp.Body.Close()

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return relaymodel.NewOpenAIVideoError(resp.StatusCode, relaymodel.OpenAIVideoError{
			Detail: err.Error(),
		})
	}

	return VideoErrorHandlerWithBody(resp.StatusCode, respBody)
}

// VideoErrorHandlerWithBody reports the error in the body of a response of the
// upstream that answered with the status code to an OpenAI client of the video
// API.
func VideoErrorHandlerWithBody(statusCode int, respBody []byte) adaptor.Error {
	statusCode, openAIError := GetVideoErrorWithBody(statusCode, respBody)

	return relaymodel.NewOpenAIVideoError(statusCode, openAIError)
}

func streamReadError(mt *meta.Meta, err error) adaptor.Error {
	return relaymodel.WrapperErrorWithMessage(
		mt.Mode,
		http.StatusBadGateway,
		err.Error(),
		relaymodel.WithType(relaymodel.ErrorTypeUpstream),
	)
}

// streamCutError reports the read that ended a stream before the [DONE] or
// the finish_reason that closes its answer: the read failure itself, or a
// clean EOF, which is a stream the upstream cut. A stream that sent nothing
// is reported as an empty one by the caller, and one that already failed
// reported its own error.
func streamCutError(readErr error, finished, started, failed bool) error {
	if readErr != nil {
		return readErr
	}

	if !started || finished || failed {
		return nil
	}

	return errors.New("stream ended before [DONE]")
}

// responseStreamCutError reports the read that ended a Responses API stream
// before its terminal event (response.completed, response.incomplete, or
// response.done): the read failure itself, or a clean EOF, which is a stream
// the upstream cut. A stream that sent nothing is reported as an empty one by
// the caller, and one that already failed reported its own error.
func responseStreamCutError(readErr error, ended, started, failed bool) error {
	if ended || failed {
		return nil
	}

	if readErr != nil {
		return readErr
	}

	if !started {
		return nil
	}

	return errors.New("response stream ended before completion")
}

func GetVideoErrorWithBody(statusCode int, respBody []byte) (int, relaymodel.OpenAIVideoError) {
	openAIError := relaymodel.OpenAIVideoError{}

	err := sonic.Unmarshal(respBody, &openAIError)
	if err != nil {
		openAIError.Detail = string(respBody)

		return statusCode, openAIError
	}

	return statusCode, openAIError
}
