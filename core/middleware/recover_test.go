//nolint:testpackage
package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common/notify"
	"github.com/stretchr/testify/require"
)

// panicNotifier keeps the messages the notifier was asked to send.
type panicNotifier struct {
	mu       sync.Mutex
	messages []string
}

func (n *panicNotifier) Notify(_ notify.Level, _, message string) {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.messages = append(n.messages, message)
}

func (n *panicNotifier) NotifyThrottle(
	_ notify.Level,
	_ string,
	_ time.Duration,
	_, message string,
) {
	n.Notify(notify.LevelError, "", message)
}

func TestGinRecoveryHandlerHidesTheKeyOfTheQuery(t *testing.T) {
	// Only a debug server writes the request in the report of a panic.
	previousMode, previousWriter := gin.Mode(), gin.DefaultWriter

	gin.SetMode(gin.DebugMode)

	gin.DefaultWriter = io.Discard

	t.Cleanup(func() {
		gin.SetMode(previousMode)

		gin.DefaultWriter = previousWriter
	})

	notifier := &panicNotifier{}
	notify.SetDefaultNotifier(notifier)
	t.Cleanup(func() { notify.SetDefaultNotifier(&notify.StdNotifier{}) })

	engine := gin.New()
	engine.Use(GinRecoveryHandler)
	engine.GET("/api/test-embedmcp/:id/sse", func(*gin.Context) { panic("the handler failed") })

	response := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/api/test-embedmcp/demo/sse?key=the-admin-key&model=m",
		nil,
	)
	engine.ServeHTTP(response, request)

	require.Equal(t, http.StatusInternalServerError, response.Code)

	notifier.mu.Lock()
	messages := notifier.messages
	notifier.mu.Unlock()

	require.Len(t, messages, 1)
	require.Contains(t, messages[0], "the handler failed")
	require.NotContains(t, messages[0], "the-admin-key")
	require.Contains(t, messages[0], "?key=<set>&model=m")
}
