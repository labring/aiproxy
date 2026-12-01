//nolint:testpackage
package baidu

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

func TestRerankHandlerResults(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rerank", nil)

	const body = `{"id":"rerank-1","results":[{"index":1,"relevance_score":0.75,"document":"second"},{"index":0,"relevance_score":0.25}],"usage":{"total_tokens":12}}`

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	_, handlerErr := RerankHandler(nil, c, resp)
	if handlerErr != nil {
		t.Fatalf("rerank failed: %v", handlerErr)
	}

	var got struct {
		relaymodel.RerankResponse

		Legacy []struct {
			Document string `json:"document"`
		} `json:"result"`
	}

	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode rerank response: %v", err)
	}

	if len(got.Results) != 2 {
		t.Fatalf("got %d results, want 2", len(got.Results))
	}

	first := got.Results[0]
	if first.Document == nil || first.Document.Text != "second" ||
		first.Index != 1 || first.RelevanceScore != 0.75 {
		t.Errorf("first result = %+v, document = %+v", first, first.Document)
	}

	second := got.Results[1]
	if second.Document != nil || second.Index != 0 || second.RelevanceScore != 0.25 {
		t.Errorf("second result = %+v, document = %+v", second, second.Document)
	}

	if len(got.Legacy) != 2 || got.Legacy[0].Document != "second" {
		t.Errorf("legacy result = %+v", got.Legacy)
	}

	if got.ID != "rerank-1" || got.Meta.Tokens == nil || got.Meta.Tokens.InputTokens != 12 {
		t.Errorf("id = %q, tokens = %+v", got.ID, got.Meta.Tokens)
	}
}
