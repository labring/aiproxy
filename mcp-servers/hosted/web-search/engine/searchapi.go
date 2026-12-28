package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bytedance/sonic"
)

// DefaultSearchAPIBaseURL is the SearchApi endpoint used when no base URL is set
const DefaultSearchAPIBaseURL = "https://www.searchapi.io/api/v1/search"

// SearchAPIEngine returns Google web results from https://www.searchapi.io/docs/google
type SearchAPIEngine struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

// NewSearchAPIEngine creates a SearchApi engine; an empty baseURL uses DefaultSearchAPIBaseURL
func NewSearchAPIEngine(apiKey, baseURL string) *SearchAPIEngine {
	if baseURL == "" {
		baseURL = DefaultSearchAPIBaseURL
	}

	return &SearchAPIEngine{
		apiKey:  apiKey,
		baseURL: strings.TrimRight(baseURL, "/"),
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

type searchAPIResponse struct {
	SearchMetadata struct {
		Status string `json:"status"`
	} `json:"search_metadata"`
	Error          string            `json:"error"`
	OrganicResults []searchAPIResult `json:"organic_results"`
}

type searchAPIResult struct {
	Title   string `json:"title"`
	Link    string `json:"link"`
	Domain  string `json:"domain"`
	Snippet string `json:"snippet"`
}

func (s *SearchAPIEngine) Search(ctx context.Context, query SearchQuery) ([]SearchResult, error) {
	params := url.Values{}
	params.Set("engine", "google")
	params.Set("q", strings.Join(query.Queries, " "))

	if query.Language != "" {
		params.Set("lr", "lang_"+searchAPILanguage(query.Language))
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		s.baseURL+"?"+params.Encode(),
		nil,
	)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Authorization", "Bearer "+s.apiKey)

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("searchapi search failed: %d", resp.StatusCode)
	}

	var response searchAPIResponse
	if err := sonic.ConfigDefault.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("searchapi decode: %w", err)
	}

	return response.results(query.MaxResults)
}

// results maps the rows with a link. A 200 can still carry a failed search, so only a
// finished one may come back empty.
func (r searchAPIResponse) results(maxResults int) ([]SearchResult, error) {
	if r.SearchMetadata.Status != "Success" {
		return nil, errors.New("searchapi search did not finish")
	}

	if r.Error != "" && !strings.Contains(r.Error, "didn't return any results") {
		return nil, errors.New("searchapi search returned an error")
	}

	// The API has no count parameter; cap results client-side.
	results := make([]SearchResult, 0, len(r.OrganicResults))
	for _, item := range r.OrganicResults {
		if maxResults > 0 && len(results) >= maxResults {
			break
		}

		if item.Link == "" {
			continue
		}

		results = append(results, SearchResult{
			Title:   item.title(),
			Link:    item.Link,
			Content: item.Snippet,
		})
	}

	if len(results) == 0 && len(r.OrganicResults) > 0 {
		return nil, errors.New("searchapi returned results without links")
	}

	return results, nil
}

// title adds the site when the link is a Google redirect, which hides it.
func (r searchAPIResult) title() string {
	if r.Domain == "" || !strings.HasPrefix(r.Link, "https://www.google.com/goto?") {
		return r.Title
	}

	return fmt.Sprintf("%s (%s)", r.Title, r.Domain)
}

// searchAPILanguage maps "zh", which Google's lr parameter does not know, to "zh-CN".
func searchAPILanguage(language string) string {
	if strings.EqualFold(language, "zh") {
		return "zh-CN"
	}

	return language
}
