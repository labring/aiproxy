package engine

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bytedance/sonic"
)

// DefaultTinyFishBaseURL is the TinyFish Search endpoint used when no base URL is set
const DefaultTinyFishBaseURL = "https://api.search.tinyfish.ai"

type TinyFishEngine struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

// NewTinyFishEngine creates a TinyFish engine; an empty baseURL uses DefaultTinyFishBaseURL
func NewTinyFishEngine(apiKey, baseURL string) *TinyFishEngine {
	if baseURL == "" {
		baseURL = DefaultTinyFishBaseURL
	}

	return &TinyFishEngine{
		apiKey:  apiKey,
		baseURL: strings.TrimRight(baseURL, "/"),
		client: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
}

type tinyFishResponse struct {
	Results []tinyFishResult `json:"results"`
}

type tinyFishResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

func (t *TinyFishEngine) Search(ctx context.Context, query SearchQuery) ([]SearchResult, error) {
	params := url.Values{}
	params.Set("query", strings.Join(query.Queries, " "))

	if query.Language != "" {
		params.Set("language", query.Language)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		t.baseURL+"?"+params.Encode(),
		nil,
	)
	if err != nil {
		return nil, err
	}

	req.Header.Set("X-Api-Key", t.apiKey)
	req.Header.Set("X-Tf-Client-Name", "aiproxy")

	resp, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("tinyfish search failed: %d - %s", resp.StatusCode, string(body))
	}

	var response tinyFishResponse
	if err := sonic.ConfigDefault.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("tinyfish decode: %w", err)
	}

	// TinySearch has no count param; cap results client-side.
	results := make([]SearchResult, 0, len(response.Results))
	for _, item := range response.Results {
		if query.MaxResults > 0 && len(results) >= query.MaxResults {
			break
		}

		results = append(results, SearchResult{
			Title:   item.Title,
			Link:    item.URL,
			Content: item.Snippet,
		})
	}

	return results, nil
}
