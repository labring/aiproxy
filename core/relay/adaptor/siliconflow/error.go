package siliconflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

// errorResponse is the body of a failed response of the upstream: the message,
// the code and the type of the error at the top level, or the object of the
// OpenAI API.
type errorResponse struct {
	Message string          `json:"message"`
	Code    any             `json:"code"`
	Type    string          `json:"type"`
	Error   json.RawMessage `json:"error"`
}

// ErrorHandler reports a response of the upstream that failed, with its status
// and the error it sends.
func ErrorHandler(resp *http.Response) adaptor.Error {
	defer resp.Body.Close()

	responseBody, err := common.GetResponseBody(resp)
	if err != nil {
		return relaymodel.NewOpenAIError(resp.StatusCode, relaymodel.OpenAIError{
			Message: err.Error(),
			Type:    relaymodel.ErrorTypeUpstream,
			Code:    relaymodel.ErrorCodeBadResponse,
		})
	}

	message, code, typ := parseErrorResponse(resp.StatusCode, responseBody)
	statusCode, code := normalizeError(resp.StatusCode, message, code)

	return relaymodel.NewOpenAIError(statusCode, relaymodel.OpenAIError{
		Message: message,
		Code:    code,
		Type:    typ,
	})
}

func OpenAIVideoErrorHandler(resp *http.Response) adaptor.Error {
	defer resp.Body.Close()

	responseBody, err := common.GetResponseBody(resp)
	if err != nil {
		return relaymodel.NewOpenAIVideoError(resp.StatusCode, relaymodel.OpenAIVideoError{
			Detail: err.Error(),
		})
	}

	return OpenAIVideoErrorHandlerWithBody(resp.StatusCode, responseBody)
}

func OpenAIVideoErrorHandlerWithBody(statusCode int, responseBody []byte) adaptor.Error {
	message, code, _ := parseErrorResponse(statusCode, responseBody)

	statusCode, _ = normalizeError(statusCode, message, code)

	return relaymodel.NewOpenAIVideoError(statusCode, relaymodel.OpenAIVideoError{
		Detail: message,
	})
}

// errorInBody reports the error the upstream sends in the body of a response
// that succeeded, and false for the body of an answer.
func errorInBody(responseBody []byte) (adaptor.Error, bool) {
	var probe errorResponse

	if sonic.Unmarshal(bytes.TrimSpace(responseBody), &probe) != nil {
		return nil, false
	}

	if nestedMessage, _, _ := parseNestedError(
		probe.Error,
	); probe.Message == "" &&
		nestedMessage == "" {
		return nil, false
	}

	message, code, typ := parseErrorResponse(http.StatusOK, responseBody)
	if code == nil {
		code = relaymodel.ErrorCodeBadResponse
	}

	return relaymodel.NewOpenAIError(http.StatusBadGateway, relaymodel.OpenAIError{
		Message: message,
		Code:    code,
		Type:    typ,
	}), true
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

func normalizeError(statusCode int, message string, code any) (int, any) {
	if strings.Contains(message, "System is really busy") {
		statusCode = http.StatusTooManyRequests
	}

	if isUnauthorizedMessage(message) {
		statusCode = http.StatusUnauthorized
	}

	if code == nil {
		code = relaymodel.ErrorCodeBadResponse
	}

	return statusCode, code
}

func isUnauthorizedMessage(message string) bool {
	lowerMessage := strings.ToLower(message)

	return strings.Contains(lowerMessage, "api key is invalid") ||
		strings.Contains(lowerMessage, "invalid api key") ||
		strings.Contains(lowerMessage, "api key provided is invalid") ||
		strings.Contains(lowerMessage, "unauthorized")
}

// parseErrorResponse reads the error in the body of a response of the upstream
// that answered with the status code. The upstream names the message and the
// code of the error at the top level of the body, or in the object of the
// OpenAI API. A body that names no error, such as the page of a gateway, is
// the message of the failure.
func parseErrorResponse(statusCode int, body []byte) (string, any, string) {
	body = bytes.TrimSpace(body)

	var (
		message, typ string
		code         any
	)

	var er errorResponse

	if err := sonic.Unmarshal(body, &er); err == nil {
		nestedMessage, nestedCode, nestedType := parseNestedError(er.Error)

		message = firstNonEmptyString(er.Message, nestedMessage)

		code = er.Code
		if code == nil {
			code = nestedCode
		}

		typ = firstNonEmptyString(er.Type, nestedType)
	} else {
		var stringMessage string
		if err := sonic.Unmarshal(body, &stringMessage); err == nil {
			message = stringMessage
		} else {
			message = string(body)
		}
	}

	if message == "" {
		message = fmt.Sprintf("bad response status code %d", statusCode)
	}

	if typ == "" {
		typ = relaymodel.ErrorTypeUpstream
	}

	return message, normalizeErrorCode(code), typ
}

func parseNestedError(raw json.RawMessage) (string, any, string) {
	if len(raw) == 0 {
		return "", nil, ""
	}

	var message string
	if err := sonic.Unmarshal([]byte(raw), &message); err == nil {
		return message, nil, ""
	}

	var nested struct {
		Message string `json:"message"`
		Code    any    `json:"code"`
		Type    string `json:"type"`
		Error   string `json:"error"`
	}

	if err := sonic.Unmarshal([]byte(raw), &nested); err == nil {
		if nested.Message != "" {
			return nested.Message, nested.Code, nested.Type
		}

		if nested.Error != "" {
			return nested.Error, nested.Code, nested.Type
		}
	}

	return "", nil, ""
}

func normalizeErrorCode(code any) any {
	switch value := code.(type) {
	case nil:
		return nil
	case float64:
		if value == float64(int64(value)) {
			return strconv.FormatInt(int64(value), 10)
		}
		return value
	case int:
		return strconv.Itoa(value)
	case int64:
		return strconv.FormatInt(value, 10)
	default:
		return value
	}
}
