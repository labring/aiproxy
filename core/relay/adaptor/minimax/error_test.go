package minimax_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/minimax"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func serve(
	t *testing.T,
	m mode.Mode,
	statusCode int,
	body string,
) (*httptest.ResponseRecorder, adaptor.Error) {
	t.Helper()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	mt := meta.NewMeta(nil, m, "abab-6.5s", model.ModelConfig{})
	mt.RequestUsage.InputTokens = 7

	_, err := (&minimax.Adaptor{}).DoResponse(mt, nil, c, &http.Response{
		StatusCode: statusCode,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	})

	return recorder, err
}

// The upstream names an error it sends with HTTP 200 in base_resp. It is
// reported in the format of the request.
func TestAdaptorReportsBaseRespErrorInTheFormatOfTheRequest(t *testing.T) {
	t.Parallel()

	for format, tc := range map[string]struct {
		mode mode.Mode
		want string
	}{
		"openai": {
			mode: mode.ChatCompletions,
			want: `{"error":{"code":"1002","message":"too fast","type":"upstream_error"}}`,
		},
		"gemini": {
			mode: mode.Gemini,
			want: `{"error":{"code":429,"message":"too fast","status":"upstream_error"}}`,
		},
	} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()

			recorder, err := serve(
				t,
				tc.mode,
				http.StatusOK,
				`{"base_resp":{"status_code":1002,"status_msg":"too fast"}}`,
			)
			require.NotNil(t, err)
			assert.Equal(t, http.StatusTooManyRequests, err.StatusCode())

			reported, marshalErr := err.MarshalJSON()
			require.NoError(t, marshalErr)
			assert.JSONEq(t, tc.want, string(reported))

			assert.Empty(t, recorder.Body.String())
		})
	}
}

// A response of the upstream that failed is reported with its status as the
// failure of the upstream, whatever its body: the page of a gateway, or no
// body at all.
func TestAdaptorReportsFailedResponseItCannotRead(t *testing.T) {
	t.Parallel()

	for format, tc := range map[string]struct {
		mode       mode.Mode
		page, none string
	}{
		"openai": {
			mode: mode.ChatCompletions,
			page: `{"error":{"code":"bad_response","message":"<html><body>502 Bad Gateway</body></html>","type":"upstream_error","param":"502"}}`,
			none: `{"error":{"code":"bad_response","message":"bad response status code 502","type":"upstream_error","param":"502"}}`,
		},
		"gemini": {
			mode: mode.Gemini,
			page: `{"error":{"code":502,"message":"<html><body>502 Bad Gateway</body></html>","status":"upstream_error"}}`,
			none: `{"error":{"code":502,"message":"bad response status code 502","status":"upstream_error"}}`,
		},
	} {
		for _, body := range []struct {
			name string
			body string
			want string
		}{
			{name: "with the page of a gateway", body: "<html><body>502 Bad Gateway</body></html>", want: tc.page},
			{name: "with no body", want: tc.none},
		} {
			t.Run(format+" "+body.name, func(t *testing.T) {
				t.Parallel()

				recorder, err := serve(t, tc.mode, http.StatusBadGateway, body.body)
				require.NotNil(t, err)
				assert.Equal(t, http.StatusBadGateway, err.StatusCode())

				reported, marshalErr := err.MarshalJSON()
				require.NoError(t, marshalErr)
				assert.JSONEq(t, body.want, string(reported))

				assert.Empty(t, recorder.Body.String())
			})
		}
	}
}
