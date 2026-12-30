package tokendance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/utils"
)

var _ adaptor.Balancer = (*Adaptor)(nil)

func (a *Adaptor) GetBalance(channel *model.Channel) (float64, error) {
	baseURL := channel.BaseURL
	if baseURL == "" {
		baseURL = a.DefaultBaseURL()
	}

	// Portal and Gateway share an origin. Keep any reverse proxy prefix.
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return 0, errors.New("invalid TokenDance gateway URL")
	}

	prefix, ok := strings.CutSuffix(strings.TrimRight(u.Path, "/"), "/gateway/v1")
	if !ok {
		return 0, errors.New("TokenDance balance requires a /gateway/v1 base URL")
	}

	u.Path = prefix + "/portal/api/v1/user/balance"

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, err
	}

	req.Header.Set("Authorization", "Bearer "+channel.Key)

	client, err := utils.LoadHTTPClientWithTLSConfigE(0, channel.ProxyURL, channel.SkipTLSVerify)
	if err != nil {
		return 0, err
	}

	// The transport is shared. Only this account request must refuse redirects.
	accountClient := http.Client{
		Transport: client.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	resp, err := accountClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("TokenDance balance returned HTTP %d", resp.StatusCode)
	}

	var result struct {
		Balance struct {
			MicroYuan *int64 `json:"balance"`
		} `json:"balance"`
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return 0, err
	}

	if sonic.Unmarshal(body, &result) != nil || result.Balance.MicroYuan == nil {
		return 0, errors.New("invalid TokenDance balance response")
	}

	return float64(*result.Balance.MicroYuan) / 1_000_000, nil
}
