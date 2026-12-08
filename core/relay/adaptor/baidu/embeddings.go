package baidu

import (
	"net/http"
	"strconv"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

type EmbeddingsResponse struct {
	*Error
	Usage relaymodel.ChatUsage `json:"usage"`
}

// errorOfNode reports the business error the body of a response carries at
// its top level, in the fields of Error.
func errorOfNode(node *ast.Node) *Error {
	errorCode, err := node.Get("error_code").Int64()
	if err != nil || errorCode == 0 {
		return nil
	}

	errorMsg, _ := node.Get("error_msg").String()

	return &Error{
		ErrorMsg:  errorMsg,
		ErrorCode: int(errorCode),
	}
}

// usageOfNode reads the usage member the way the struct of the response does.
func usageOfNode(node *ast.Node) (relaymodel.ChatUsage, error) {
	var usage relaymodel.ChatUsage

	usageNode := node.Get("usage")
	if usageNode == nil || usageNode.TypeSafe() == ast.V_NULL {
		return usage, nil
	}

	usageRaw, err := usageNode.Raw()
	if err != nil {
		return usage, err
	}

	return usage, sonic.UnmarshalString(usageRaw, &usage)
}

func EmbeddingsHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	defer resp.Body.Close()

	log := common.GetLogger(c)

	body, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIErrorWithMessage(
			err.Error(),
			nil,
			http.StatusInternalServerError,
		)
	}

	// One validated parse serves the error check, the usage and the rewrite:
	// the members the body keeps are re-serialized as they were received.
	node, err := common.GetValidatedJSONNode(body)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIErrorWithMessage(
			err.Error(),
			nil,
			http.StatusInternalServerError,
		)
	}

	if baiduError := errorOfNode(&node); baiduError != nil {
		return adaptor.DoResponseResult{}, ErrorHandler(baiduError)
	}

	usage, err := usageOfNode(&node)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIErrorWithMessage(
			err.Error(),
			nil,
			http.StatusInternalServerError,
		)
	}

	_, _ = node.Set("model", ast.NewString(meta.OriginModel))
	_, _ = node.Set("object", ast.NewString("list"))

	data, err := node.MarshalJSON()
	if err != nil {
		return adaptor.DoResponseResult{
			Usage: usage.ToModelUsage(),
		}, relaymodel.WrapperOpenAIErrorWithMessage(
			err.Error(),
			nil,
			http.StatusInternalServerError,
		)
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(data)))

	_, err = c.Writer.Write(data)
	if err != nil {
		log.Warnf("write response body failed: %v", err)
	}

	return adaptor.DoResponseResult{Usage: usage.ToModelUsage()}, nil
}
