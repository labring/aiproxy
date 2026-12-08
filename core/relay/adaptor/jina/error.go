package jina

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

// Detail is an error of a validation of the upstream, which names its location,
// its message and its type. The location names the field and the index of the
// value, so it holds strings and numbers.
type Detail struct {
	Loc  []any  `json:"loc"`
	Msg  string `json:"msg"`
	Type string `json:"type"`
}

// ErrorHandler reports a response of the upstream that failed. The rerank API
// names the error in detail, as a message or as the errors of a validation. A
// body that names none, which the upstream sends in another format or not at
// all, is the message of the failure.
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

	detail, err := errorDetail(respBody)
	if err != nil {
		return failedResponse(resp.StatusCode, respBody)
	}

	return relaymodel.NewOpenAIError(resp.StatusCode, relaymodel.OpenAIError{
		Message: detail.Msg,
		Type:    detail.Type,
		Code:    resp.StatusCode,
	})
}

// failedResponse reports a response that names no detail: the body is the
// message of the failure, or else its status.
func failedResponse(statusCode int, body []byte) adaptor.Error {
	message := strings.TrimSpace(string(body))
	if message == "" {
		message = fmt.Sprintf("bad response status code %d", statusCode)
	}

	return relaymodel.NewOpenAIError(statusCode, relaymodel.OpenAIError{
		Message: message,
		Type:    relaymodel.ErrorTypeUpstream,
		Code:    relaymodel.ErrorCodeBadResponse,
	})
}

// errorResponse is the body of a failed response of the upstream: it names the
// error in detail, as a message or as the errors of a validation.
type errorResponse struct {
	Detail json.RawMessage `json:"detail"`
}

// errWithoutDetail is reported for a body that names no detail.
var errWithoutDetail = errors.New("the body names no detail")

// errorDetail reads the message and the type the upstream names in detail. It
// reports errWithoutDetail for a body that names none.
func errorDetail(respBody []byte) (Detail, error) {
	var body errorResponse

	if err := sonic.Unmarshal(respBody, &body); err != nil {
		return Detail{}, err
	}

	detail := bytes.TrimSpace(body.Detail)
	if len(detail) == 0 {
		return Detail{}, errWithoutDetail
	}

	read := Detail{Msg: "unknown error", Type: relaymodel.ErrorTypeUpstream}

	switch detail[0] {
	case '"':
		_ = sonic.UnmarshalString(string(detail), &read.Msg)
	case '[':
		var details []Detail

		if err := sonic.Unmarshal(detail, &details); err == nil && len(details) > 0 {
			if details[0].Msg != "" {
				read.Msg = details[0].Msg
			}

			if details[0].Type != "" {
				read.Type = details[0].Type
			}
		}
	}

	return read, nil
}
