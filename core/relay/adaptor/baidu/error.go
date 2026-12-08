package baidu

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

// https://cloud.baidu.com/doc/WENXINWORKSHOP/s/tlmyncueh

// ErrorHandler reports the error the upstream names with error_code, which it
// sends in the body of a response that failed or of one that succeeded. The
// code names the status of the failure.
func ErrorHandler(baiduError *Error) adaptor.Error {
	switch baiduError.ErrorCode {
	case 13, 14, 100, 110:
		return upstreamError(http.StatusUnauthorized, baiduError)
	case 17, 19, 111:
		return upstreamError(http.StatusForbidden, baiduError)
	case 336001, 336002, 336003,
		336005, 336006, 336007,
		336008, 336103, 336104,
		336106, 336118, 336122,
		336123, 336221, 337006,
		337008, 337009:
		return upstreamError(http.StatusBadRequest, baiduError)
	case 4, 18, 336117, 336501, 336502,
		336503, 336504, 336505,
		336507:
		return upstreamError(http.StatusTooManyRequests, baiduError)
	}

	return upstreamError(http.StatusInternalServerError, baiduError)
}

// upstreamError reports an error of the upstream: the status its code names,
// the code, and the message.
func upstreamError(statusCode int, baiduError *Error) adaptor.Error {
	return relaymodel.NewOpenAIError(statusCode, relaymodel.OpenAIError{
		Message: baiduError.ErrorMsg,
		Type:    relaymodel.ErrorTypeUpstream,
		Code:    "upstream_" + strconv.Itoa(baiduError.ErrorCode),
	})
}

// failedResponse reports a response of the upstream that failed: the error it
// names with error_code, or else the body it sent, which it wrote in another
// format or not at all.
func failedResponse(resp *http.Response) adaptor.Error {
	defer resp.Body.Close()

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return relaymodel.NewOpenAIError(resp.StatusCode, relaymodel.OpenAIError{
			Message: err.Error(),
			Type:    relaymodel.ErrorTypeUpstream,
			Code:    relaymodel.ErrorCodeBadResponse,
		})
	}

	var baiduError Error

	if err := sonic.Unmarshal(respBody, &baiduError); err == nil && baiduError.ErrorCode != 0 {
		return ErrorHandler(&baiduError)
	}

	message := strings.TrimSpace(string(respBody))
	if message == "" {
		message = fmt.Sprintf("bad response status code %d", resp.StatusCode)
	}

	return relaymodel.NewOpenAIError(resp.StatusCode, relaymodel.OpenAIError{
		Message: message,
		Type:    relaymodel.ErrorTypeUpstream,
		Code:    relaymodel.ErrorCodeBadResponse,
	})
}
