package openai_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const moderationsResponseBody = `{"id": "modr-1", "model": "text-moderation-latest", "results": [{"flagged": false, "categories": {"hate": false}, "category_scores": {"hate": 0.01}}]}`

func forwardModerationsResponse(
	t *testing.T,
	mt *meta.Meta,
	body string,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult) {
	t.Helper()

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/moderations",
		nil,
	)

	result, err := openai.ModerationsHandler(mt, c, resp)
	require.Nil(t, err)

	return w, result
}

func TestModerationsHandlerForwardsResponseWhenUpstreamModelMatches(t *testing.T) {
	t.Parallel()

	w, result := forwardModerationsResponse(t,
		&meta.Meta{
			OriginModel:  "text-moderation-latest",
			ActualModel:  "text-moderation-latest",
			RequestUsage: model.Usage{InputTokens: 7},
		},
		moderationsResponseBody,
	)

	assert.Equal(t, moderationsResponseBody, w.Body.String())
	assert.EqualValues(t, 7, result.Usage.InputTokens)
}

func TestModerationsHandlerRewritesModelWhenUpstreamModelDiffers(t *testing.T) {
	t.Parallel()

	w, _ := forwardModerationsResponse(t,
		&meta.Meta{OriginModel: "omni-moderation-latest", ActualModel: "text-moderation-latest"},
		moderationsResponseBody,
	)

	response := decodeResponse(t, w.Body.String())
	assert.Equal(t, "omni-moderation-latest", response["model"])
	assert.NotContains(t, w.Body.String(), "text-moderation-latest")
	assert.Len(t, response["results"], 1)
}
