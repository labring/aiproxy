package minimax

import (
	"bytes"
	"io"
	"net/http"
	"strconv"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

type BaseResp struct {
	StatusMsg  string `json:"status_msg"`
	StatusCode int    `json:"status_code"`
}

type ErrorResponse struct {
	BaseResp *BaseResp `json:"base_resp"`
}

// errorOfBaseResp reports the error the upstream names in base_resp, in the
// format of the request. It returns nil when base_resp carries none.
func errorOfBaseResp(mt *meta.Meta, baseResp *BaseResp) adaptor.Error {
	if baseResp == nil || baseResp.StatusCode == 0 {
		return nil
	}

	statusCode := http.StatusInternalServerError
	switch baseResp.StatusCode {
	case 1008:
		statusCode = http.StatusPaymentRequired
	case 1001:
		statusCode = http.StatusRequestTimeout
	case 1004, 2049:
		statusCode = http.StatusForbidden
	case 1026, 1027, 2013, 1042:
		statusCode = http.StatusBadRequest
	case 1002, 1039, 1041, 2056:
		statusCode = http.StatusTooManyRequests
	case 1000, 1013, 1024, 1033:
		statusCode = http.StatusInternalServerError
	}

	return relaymodel.WrapperErrorWithMessage(
		mt.Mode,
		statusCode,
		baseResp.StatusMsg,
		relaymodel.WithCode(strconv.Itoa(baseResp.StatusCode)),
		relaymodel.WithType(relaymodel.ErrorTypeUpstream),
	)
}

// statusErrorHandler reports a response of the upstream that failed: the error
// it names in base_resp, or else the one the handler of the OpenAI API reads.
func statusErrorHandler(mt *meta.Meta, resp *http.Response) adaptor.Error {
	respBody, err := common.GetResponseBody(resp)

	_ = resp.Body.Close()
	if err != nil {
		return readError(mt, resp.StatusCode, err)
	}

	var result ErrorResponse
	if err := sonic.Unmarshal(respBody, &result); err == nil {
		if apiErr := errorOfBaseResp(mt, result.BaseResp); apiErr != nil {
			return apiErr
		}
	}

	resp.Body = io.NopCloser(bytes.NewReader(respBody))

	statusCode, openAIError := openai.GetError(resp)

	return openai.ErrorToClient(mt, statusCode, openAIError)
}

// TryErrorHandler reports the error the upstream sends with HTTP 200 in place
// of the answer, which it names in base_resp. It returns nil, with the body
// back on the response, when the body carries none, so the handler of the
// request reads it. A body that is not JSON is left to that handler as well.
func TryErrorHandler(mt *meta.Meta, resp *http.Response) adaptor.Error {
	respBody, err := common.GetResponseBody(resp)

	_ = resp.Body.Close()
	if err != nil {
		return readError(mt, resp.StatusCode, err)
	}

	// Only base_resp is read here: the answer beside it is decoded once, by the
	// handler of the request, so it is skipped rather than decoded.
	member, memberErr := sonic.Get(respBody, "base_resp")
	if memberErr != nil || member.TypeSafe() != ast.V_OBJECT {
		resp.Body = io.NopCloser(bytes.NewReader(respBody))

		return nil
	}

	raw, _ := member.Raw()

	var baseResp BaseResp
	if sonic.UnmarshalString(raw, &baseResp) == nil {
		if apiErr := errorOfBaseResp(mt, &baseResp); apiErr != nil {
			return apiErr
		}
	}

	resp.Body = io.NopCloser(bytes.NewReader(respBody))

	return nil
}

// readError reports a body of the upstream that could not be read. A response
// that succeeded is reported as the failure of the upstream, so that the relay
// retries the request.
func readError(mt *meta.Meta, statusCode int, err error) adaptor.Error {
	if statusCode < http.StatusBadRequest {
		statusCode = http.StatusBadGateway
	}

	return relaymodel.WrapperErrorWithMessage(
		mt.Mode,
		statusCode,
		err.Error(),
		relaymodel.WithCode(relaymodel.ErrorCodeBadResponse),
		relaymodel.WithType(relaymodel.ErrorTypeUpstream),
	)
}
