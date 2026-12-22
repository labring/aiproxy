package audit_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/common/audit"
	"github.com/stretchr/testify/require"
)

func TestSanitizeJSONKeepsAllButTheSecrets(t *testing.T) {
	body := []byte(`{
		"name": "openai",
		"type": 1,
		"key": "sk-live-123",
		"key_hash": "abc",
		"empty_key": "",
		"null_token": null,
		"configs": {
			"region": "us",
			"sk": "the-sk",
			"ak": "the-ak",
			"vertex_ai_adc": "the-adc",
			"api_version": "v1"
		},
		"model_mapping": {"gpt": "gpt-4o"},
		"proxy_url": "http://user:pass@proxy.example.com:8080",
		"base_url": "https://api.example.com/v1",
		"url": "https://mcp.example.com/sse?token=abc#frag",
		"github_url": "https://github.com/aiproxy/aiproxy",
		"headers": {"Authorization": "Bearer x"},
		"params": {"token": "y"},
		"items": [{"key": "k1", "name": "first"}, {"key": "", "name": "second"}],
		"models": ["a", "b"],
		"quota": 0,
		"flag": true
	}`)

	kept := audit.SanitizeJSON(body, 4096)

	require.JSONEq(t, `{
		"name": "openai",
		"type": 1,
		"key": "<set>",
		"key_hash": "<set>",
		"empty_key": "<empty>",
		"null_token": "<empty>",
		"configs": {
			"region": "us",
			"sk": "<set>",
			"ak": "<set>",
			"vertex_ai_adc": "<set>",
			"api_version": "v1"
		},
		"model_mapping": {"gpt": "gpt-4o"},
		"proxy_url": "http://proxy.example.com:8080",
		"base_url": "https://api.example.com/v1",
		"url": "https://mcp.example.com/sse",
		"github_url": "https://github.com/aiproxy/aiproxy",
		"headers": "<set>",
		"params": "<set>",
		"items": [{"key": "<set>", "name": "first"}, {"key": "<empty>", "name": "second"}],
		"models": ["a", "b"],
		"quota": 0,
		"flag": true
	}`, kept)

	for _, secret := range []string{
		"sk-live-123", "abc", "the-sk", "the-ak", "the-adc",
		"user:pass", "token=abc", "Bearer x", "#frag",
	} {
		require.NotContains(t, kept, secret)
	}
}

func TestSanitizeJSONKeepsAnAddressThatCarriesNothing(t *testing.T) {
	kept := audit.SanitizeJSON([]byte(`{"base_url": "https://api.example.com/v1?x=1"}`), 4096)

	// The query is dropped even when it carries no credential: which one does
	// cannot be told.
	require.JSONEq(t, `{"base_url": "https://api.example.com/v1"}`, kept)
}

func TestSanitizeJSONKeepsTopLevelArrays(t *testing.T) {
	kept := audit.SanitizeJSON([]byte(`[{"name":"a","key":"k1"},{"name":"b","key":"k2"}]`), 4096)

	require.JSONEq(t, `[{"name":"a","key":"<set>"},{"name":"b","key":"<set>"}]`, kept)
}

func TestSanitizeJSONCutsTheBody(t *testing.T) {
	names := make([]string, 0, 600)

	for range 600 {
		names = append(names, `"model-with-a-long-name-`+strings.Repeat("x", 20)+`"`)
	}

	body := `{"key": "the-key", "models": [` + strings.Join(names, ",") + `]}`

	kept := audit.SanitizeJSON([]byte(body), 4096)

	require.Len(t, kept, 4096)
	require.True(t, strings.HasPrefix(kept, `{"key":"<set>","models":["model-with`))
	require.True(t, strings.HasSuffix(kept, " <cut>"))

	// A limit too small for any of the body leaves the mark alone.
	require.Equal(t, "<cut>", audit.SanitizeJSON([]byte(`{"key": "the-key"}`), 6))

	require.NotContains(t, kept, "the-key")
}

func TestSanitizeOptionsKeepsTheNamesOfTheOptions(t *testing.T) {
	// The key names the option here, and the names of a batch are the keys of
	// the object itself.
	require.JSONEq(t,
		`{"key": "LogStorageHours", "value": "0"}`,
		audit.SanitizeOptions([]byte(`{"key": "LogStorageHours", "value": "0"}`), 4096),
	)
	require.JSONEq(t,
		`{"LogStorageHours": "0", "RetryTimes": "3"}`,
		audit.SanitizeOptions([]byte(`{"LogStorageHours": "0", "RetryTimes": "3"}`), 4096),
	)

	// Below the names, a credential is still left out.
	require.JSONEq(t,
		`{"key": "Notify", "value": {"password": "<set>", "address": "smtp.example.com"}}`,
		audit.SanitizeOptions(
			[]byte(
				`{"key": "Notify", "value": {"password": "smtp-password", "address": "smtp.example.com"}}`,
			),
			4096,
		),
	)
}

func TestSanitizeJSONOfABodyThatIsNotJSON(t *testing.T) {
	require.Empty(t, audit.SanitizeJSON([]byte(`not json`), 4096))
	require.Empty(t, audit.SanitizeJSON([]byte(`{"key": "k"`), 4096))
	require.Empty(t, audit.SanitizeJSON(nil, 4096))
}

func TestSanitizeQuery(t *testing.T) {
	values := url.Values{
		"key":     {"sk-admin-or-channel"},
		"keyword": {"openai & azure"},
		"page":    {"2"},
		"token":   {""},
		"status":  {"1", "2"},
	}

	kept := audit.SanitizeQuery(values, 512)

	require.Equal(t,
		"key=<set>&keyword=openai+%26+azure&page=2&status=1&status=2&token=<empty>",
		kept,
	)
}

func TestSanitizeQueryOfNoQuery(t *testing.T) {
	require.Empty(t, audit.SanitizeQuery(url.Values{}, 512))
	require.Empty(t, audit.SanitizeQuery(nil, 512))
}

func TestSanitizeQueryCutsTheQuery(t *testing.T) {
	values := url.Values{"keyword": {strings.Repeat("k", 1000)}}

	kept := audit.SanitizeQuery(values, 64)

	require.Len(t, kept, 64)
}

func TestIsSecret(t *testing.T) {
	for _, key := range []string{
		"keyword", "name", "model", "models", "quota", "subnets", "expired_at",
		"base_url", "model_mapping", "region", "api_version",
	} {
		require.False(t, audit.IsSecret(key), key)
	}

	for _, key := range []string{
		"key", "Key", "key_hash", "api_key", "x-api-key", "access_key", "sk", "ak",
		"token", "access_token", "refresh_token", "client_secret", "secret",
		"password", "authorization", "headers", "http_headers", "params", "dsn",
		"vertex_ai_adc",
	} {
		require.True(t, audit.IsSecret(key), key)
	}
}
