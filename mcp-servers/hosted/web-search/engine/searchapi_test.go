//nolint:testpackage
package engine

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func newSearchAPITestEngine(t *testing.T, status int, body string) *SearchAPIEngine {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)

	return NewSearchAPIEngine("test-key", server.URL)
}

func TestNewSearchAPIEngineDefaultBaseURL(t *testing.T) {
	t.Parallel()

	e := NewSearchAPIEngine("key", "")
	require.Equal(t, "https://www.searchapi.io/api/v1/search", e.baseURL)
}

func TestSearchAPIEngineRequest(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"":      "engine=google&q=aiproxy+mcp",
		"en":    "engine=google&lr=lang_en&q=aiproxy+mcp",
		"zh":    "engine=google&lr=lang_zh-CN&q=aiproxy+mcp",
		"zh-TW": "engine=google&lr=lang_zh-TW&q=aiproxy+mcp",
	}

	for language, want := range tests {
		t.Run("language "+language, func(t *testing.T) {
			t.Parallel()

			var gotPath, gotQuery, gotAuth string

			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
					gotAuth = r.Header.Get("Authorization")
					_, _ = w.Write([]byte(`{"search_metadata":{"status":"Success"}}`))
				}),
			)
			defer server.Close()

			_, err := NewSearchAPIEngine("test-key", server.URL+"/search/").Search(
				t.Context(),
				SearchQuery{Queries: []string{"aiproxy", "mcp"}, Language: language},
			)
			require.NoError(t, err)
			require.Equal(t, "/search", gotPath)
			require.Equal(t, want, gotQuery)
			require.Equal(t, "Bearer test-key", gotAuth)
		})
	}
}

func TestSearchAPIEngineResults(t *testing.T) {
	t.Parallel()

	const image = "data:image/png;base64,AAAA"

	e := newSearchAPITestEngine(t, http.StatusOK, fmt.Sprintf(`{
		"search_metadata":{"status":"Success"},
		"knowledge_graph":{"image":%[1]q},
		"organic_results":[
			{"title":"no link","snippet":"s"},
			{"title":"a","link":"https://a.example","domain":"a.example","snippet":"sa",
				"favicon":%[1]q,"thumbnail":%[1]q,"sitelinks":{"inline":[{"image":%[1]q}]}},
			{"title":"b","link":"https://www.google.com/goto?url=x","domain":"b.example","snippet":"sb"},
			{"title":"c","link":"https://www.google.com/goto?url=y","snippet":"sc"},
			{"title":"d","link":"https://d.example","snippet":"sd"}]}`, image))

	results, err := e.Search(t.Context(), SearchQuery{Queries: []string{"q"}, MaxResults: 3})
	require.NoError(t, err)
	require.Equal(t, []SearchResult{
		{Title: "a", Link: "https://a.example", Content: "sa"},
		{Title: "b (b.example)", Link: "https://www.google.com/goto?url=x", Content: "sb"},
		{Title: "c", Link: "https://www.google.com/goto?url=y", Content: "sc"},
	}, results)
	require.NotContains(t, fmt.Sprint(results), "data:image")

	results, err = e.Search(t.Context(), SearchQuery{Queries: []string{"q"}})
	require.NoError(t, err)
	require.Len(t, results, 4)
}

func TestSearchAPIEngineNoResults(t *testing.T) {
	t.Parallel()

	e := newSearchAPITestEngine(t, http.StatusOK, `{"search_metadata":{"status":"Success"},
		"error":"Google didn't return any results."}`)

	results, err := e.Search(t.Context(), SearchQuery{Queries: []string{"q"}})
	require.NoError(t, err)
	require.Empty(t, results)
}

func TestSearchAPIEngineErrors(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		status int
		body   string
		want   string
	}{
		"http error": {http.StatusUnauthorized, `{"error":"secret detail"}`, "401"},
		"not json":   {http.StatusOK, `<html>`, "decode"},
		"no status": {
			http.StatusOK,
			`{"error":"Google didn't return any results."}`,
			"did not finish",
		},
		"other error": {
			http.StatusOK,
			`{"search_metadata":{"status":"Success"},"error":"secret detail"}`,
			"returned an error",
		},
		"rows without links": {
			http.StatusOK,
			`{"search_metadata":{"status":"Success"},"organic_results":[{"title":"a"}]}`,
			"without links",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := newSearchAPITestEngine(t, tt.status, tt.body).
				Search(t.Context(), SearchQuery{Queries: []string{"q"}})
			require.ErrorContains(t, err, tt.want)
			require.NotContains(t, err.Error(), "secret detail")
			require.NotContains(t, err.Error(), "test-key")
		})
	}
}
