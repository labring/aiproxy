//nolint:testpackage
package engine

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewTinyFishEngineDefaultBaseURL(t *testing.T) {
	t.Parallel()

	e := NewTinyFishEngine("key", "")
	require.Equal(t, "https://api.search.tinyfish.ai", e.baseURL)
}

func TestTinyFishEngineSearch(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "test-key" ||
			r.URL.Query().Get("query") != "aiproxy mcp" ||
			r.URL.Query().Get("language") != "en" {
			http.Error(w, "unexpected request: "+r.URL.RawQuery, http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"query":"aiproxy mcp","results":[
			{"position":1,"title":"a","url":"https://a.example","snippet":"sa"},
			{"position":2,"title":"b","url":"https://b.example","snippet":"sb"}]}`))
	}))
	defer server.Close()

	e := NewTinyFishEngine("test-key", server.URL)

	results, err := e.Search(
		t.Context(),
		SearchQuery{Queries: []string{"aiproxy", "mcp"}, MaxResults: 1, Language: "en"},
	)
	require.NoError(t, err)
	require.Equal(
		t,
		[]SearchResult{{Title: "a", Link: "https://a.example", Content: "sa"}},
		results,
	)
}

func TestTinyFishEngineSearchError(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
	}))
	defer server.Close()

	e := NewTinyFishEngine("bad", server.URL)

	_, err := e.Search(t.Context(), SearchQuery{Queries: []string{"q"}, MaxResults: 5})
	require.ErrorContains(t, err, "401")
}

func TestTinyFishEngineSearchNoCapNoLanguage(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("language") {
			http.Error(w, "unexpected language", http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[
			{"title":"a","url":"https://a.example","snippet":"sa"},
			{"title":"b","url":"https://b.example","snippet":"sb"}]}`))
	}))
	defer server.Close()

	e := NewTinyFishEngine("k", server.URL)

	results, err := e.Search(t.Context(), SearchQuery{Queries: []string{"q"}})
	require.NoError(t, err)
	require.Len(t, results, 2)
}
