package tokendance_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labring/aiproxy/core/internal/testutil"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/tokendance"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetBalance(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		status  int
		body    string
		want    float64
		wantErr bool
	}{
		{"CNY", 200, `{"balance":{"balance":162811,"credits":58000000}}`, 0.162811, false},
		{"zero", 200, `{"balance":{"balance":0}}`, 0, false},
		{"missing", 200, `{"balance":{}}`, 0, true},
		{"null", 200, `{"balance":{"balance":null}}`, 0, true},
		{"malformed", 200, `{"balance":`, 0, true},
		{"unauthorized", 401, `{"balance":{"balance":42}}`, 0, true},
		{"redirect", 307, "", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			upstream := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					assert.Equal(t, http.MethodGet, r.Method)
					assert.Equal(t, "/prefix/portal/api/v1/user/balance", r.URL.RequestURI())
					assert.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))

					if tc.status == http.StatusTemporaryRedirect {
						w.Header().Set("Location", "/other")
					}

					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.body)
				}),
			)
			t.Cleanup(upstream.Close)
			proxy, requests := testutil.NewHTTPProxy(t, upstream, false)
			got, err := (&tokendance.Adaptor{}).GetBalance(&model.Channel{
				BaseURL:  "http://balance.invalid/prefix/gateway/v1/",
				Key:      "test-key",
				ProxyURL: proxy.URL,
			})

			assert.Len(t, requests, 1)

			if tc.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.InDelta(t, tc.want, got, 1e-9)
		})
	}
}

func TestDefaultBalanceEndpoint(t *testing.T) {
	t.Parallel()

	upstream := httptest.NewTLSServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "tokendance.space", r.Host)
			assert.Equal(t, "/portal/api/v1/user/balance", r.URL.Path)

			_, _ = io.WriteString(w, `{"balance":{"balance":1250000}}`)
		}),
	)
	t.Cleanup(upstream.Close)
	proxy, _ := testutil.NewHTTPProxy(t, upstream, false)
	got, err := (&tokendance.Adaptor{}).GetBalance(&model.Channel{
		Key: "test-key", ProxyURL: proxy.URL, SkipTLSVerify: true,
	})
	require.NoError(t, err)
	assert.InDelta(t, 1.25, got, 1e-9)
}

func TestInvalidBalanceEndpoint(t *testing.T) {
	t.Parallel()

	for _, baseURL := range []string{
		"/gateway/v1",
		"https://example.invalid/v1",
		"https://example.invalid/gateway/v1?token=secret",
		"https://user:secret@example.invalid/gateway/v1",
	} {
		_, err := (&tokendance.Adaptor{}).GetBalance(&model.Channel{BaseURL: baseURL})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "secret")
	}
}
