//nolint:testpackage
package cache

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/meta"
)

func TestDoResponseCacheHitWithoutContentType(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)

	tests := []struct {
		name            string
		header          map[string][]string
		wantContentType string
		wantCustom      string
	}{
		{
			name:   "nil header map",
			header: nil,
		},
		{
			name:       "missing Content-Type header",
			header:     map[string][]string{"X-Custom": {"value"}},
			wantCustom: "value",
		},
		{
			name:   "empty Content-Type slice",
			header: map[string][]string{"Content-Type": {}},
		},
		{
			name:            "present Content-Type header",
			header:          map[string][]string{"Content-Type": {"application/json"}},
			wantContentType: "application/json",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(rec)
			ctx.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/chat/completions",
				nil,
			)

			m := &meta.Meta{}
			m.Set(pluginConfigCacheKey, &Config{
				Enable:            true,
				AddCacheHitHeader: true,
			})
			setCacheHit(m, &Item{
				Body:   []byte(`{"ok":true}`),
				Header: tc.header,
				Usage:  model.Usage{TotalTokens: 10},
			})

			c := &Cache{}

			res, err := c.DoResponse(m, nil, ctx, nil, nil)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if res.Usage.TotalTokens != 10 {
				t.Fatalf("got usage %d, want 10", res.Usage.TotalTokens)
			}

			if got := rec.Body.String(); got != `{"ok":true}` {
				t.Fatalf("got body %q, want %q", got, `{"ok":true}`)
			}

			if got := rec.Header().Get("Content-Type"); got != tc.wantContentType {
				t.Fatalf("got Content-Type %q, want %q", got, tc.wantContentType)
			}

			if got := rec.Header().Get("X-Custom"); got != tc.wantCustom {
				t.Fatalf("got X-Custom %q, want %q", got, tc.wantCustom)
			}

			if got := rec.Header().Get(cacheHeader); got != "hit" {
				t.Fatalf("got %s %q, want %q", cacheHeader, got, "hit")
			}

			if got := rec.Header().Get("Content-Length"); got != "11" {
				t.Fatalf("got Content-Length %q, want %q", got, "11")
			}
		})
	}
}
