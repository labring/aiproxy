package ali

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/utils"
)

const dashScopeWSReadLimit = 4 * 1024 * 1024

// doDashScopeWSRequest opens the selected channel's DashScope WebSocket using
// its proxy/TLS settings and a bounded deadline, then sends the initial task
// JSON frame from req.Body. Failed setup never leaves a connection open.
func doDashScopeWSRequest(meta *meta.Meta, req *http.Request) (*http.Response, error) {
	timeout := meta.RequestTimeout
	if timeout <= 0 {
		timeout = time.Minute
	}

	// Start the request budget before dialing so slow TCP/TLS/upgrade setup
	// cannot exceed the model timeout or extend the session deadline.
	ctx, cancel := context.WithTimeout(req.Context(), timeout)
	defer cancel()

	deadline, _ := ctx.Deadline()

	wsURL := *req.URL
	switch wsURL.Scheme {
	case "https":
		wsURL.Scheme = "wss"
	case "http":
		wsURL.Scheme = "ws"
	}

	dialer, err := newDashScopeWSDialer(meta, req)
	if err != nil {
		return nil, err
	}

	conn, resp, err := dialer.DialContext(ctx, wsURL.String(), req.Header)
	if err != nil {
		if resp != nil && resp.Body != nil {
			// Preserve upstream auth/rate-limit errors for channel monitoring
			// and retry selection; the handler also closes the rejected body.
			return nil, ErrorHanlder(resp)
		}

		return nil, err
	}

	_ = conn.SetReadDeadline(deadline)
	_ = conn.SetWriteDeadline(deadline)
	conn.SetReadLimit(dashScopeWSReadLimit)

	data, err := io.ReadAll(req.Body)
	if err == nil {
		err = conn.WriteMessage(websocket.TextMessage, data)
	}

	if err != nil {
		conn.Close()
		return nil, err
	}

	meta.Set("ws_conn", conn)

	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(nil))}, nil
}

func newDashScopeWSDialer(meta *meta.Meta, req *http.Request) (websocket.Dialer, error) {
	client, err := utils.LoadHTTPClientWithTLSConfigE(
		meta.RequestTimeout,
		meta.Channel.ProxyURL,
		meta.Channel.SkipTLSVerify,
	)
	if err != nil {
		return websocket.Dialer{}, err
	}

	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		return websocket.Dialer{}, errors.New("unsupported WebSocket HTTP transport")
	}

	// Clone synchronizes the transport's lazy HTTP/2 initialization before
	// inspecting TLS settings shared with concurrent HTTP requests.
	transport = transport.Clone()

	// HTTP transports may advertise h2. Gorilla's upgrade handshake requires
	// HTTP/1.1; clone the config so this does not alter the shared HTTP client.
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if transport.TLSClientConfig != nil {
		tlsConfig = transport.TLSClientConfig.Clone()
	}

	tlsConfig.NextProtos = []string{"http/1.1"}
	dialer := websocket.Dialer{
		Proxy:            transport.Proxy,
		NetDialContext:   transport.DialContext,
		TLSClientConfig:  tlsConfig,
		HandshakeTimeout: 10 * time.Second,
	}

	if err := configureHTTPSProxyDialer(&dialer, transport, tlsConfig, req); err != nil {
		return websocket.Dialer{}, err
	}

	return dialer, nil
}

func configureHTTPSProxyDialer(
	dialer *websocket.Dialer,
	transport *http.Transport,
	tlsConfig *tls.Config,
	req *http.Request,
) error {
	if transport.Proxy == nil {
		return nil
	}

	proxyURL, err := transport.Proxy(req)
	if err != nil {
		return err
	}

	if proxyURL == nil || !strings.EqualFold(proxyURL.Scheme, "https") {
		return nil
	}

	// Gorilla implements HTTP CONNECT but does not register HTTPS proxies.
	// Encrypt the proxy hop first, then reuse its CONNECT implementation and
	// the separate upstream TLS handshake.
	connectProxy := *proxyURL
	connectProxy.Scheme = "http"

	if connectProxy.Port() == "" {
		connectProxy.Host = net.JoinHostPort(proxyURL.Hostname(), "443")
	}

	dialer.Proxy = http.ProxyURL(&connectProxy)

	proxyTLS := tlsConfig.Clone()
	proxyTLS.ServerName = proxyURL.Hostname()

	dialer.NetDialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := transport.DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}

		encrypted := tls.Client(conn, proxyTLS)
		if err := encrypted.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, err
		}

		return encrypted, nil
	}

	return nil
}
