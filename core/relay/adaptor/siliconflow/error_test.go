//nolint:testpackage
package siliconflow

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorHandlerParsesObjectError(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Body: io.NopCloser(strings.NewReader(
			`{"message":"System is really busy, please try again later","code":20015}`,
		)),
	}

	err := ErrorHandler(resp)
	require.Equal(t, http.StatusTooManyRequests, err.StatusCode())

	data, marshalErr := err.MarshalJSON()
	require.NoError(t, marshalErr)

	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}

	require.NoError(t, json.Unmarshal(data, &body))
	require.Equal(t, "20015", body.Error.Code)
	require.Equal(t, "System is really busy, please try again later", body.Error.Message)
	require.Equal(t, "upstream_error", body.Error.Type)
}

func TestOpenAIVideoErrorHandlerParsesObjectError(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Body: io.NopCloser(strings.NewReader(
			`{"message":"System is really busy, please try again later","code":20015}`,
		)),
	}

	err := OpenAIVideoErrorHandler(resp)
	require.Equal(t, http.StatusTooManyRequests, err.StatusCode())

	data, marshalErr := err.MarshalJSON()
	require.NoError(t, marshalErr)
	require.JSONEq(
		t,
		`{"detail":"System is really busy, please try again later"}`,
		string(data),
	)
}

func TestErrorHandlerParsesJSONStringError(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusBadRequest,
		Body:       io.NopCloser(strings.NewReader(`"Api key is invalid"`)),
	}

	err := ErrorHandler(resp)
	require.Equal(t, http.StatusUnauthorized, err.StatusCode())

	data, marshalErr := err.MarshalJSON()
	require.NoError(t, marshalErr)

	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}

	require.NoError(t, json.Unmarshal(data, &body))
	require.Equal(t, "bad_response", body.Error.Code)
	require.Equal(t, "Api key is invalid", body.Error.Message)
	require.Equal(t, "upstream_error", body.Error.Type)
}

func TestErrorHandlerParsesNestedErrorObject(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusBadRequest,
		Body: io.NopCloser(strings.NewReader(
			`{"error":{"message":"Api key is invalid","code":"invalid_api_key"}}`,
		)),
	}

	err := ErrorHandler(resp)
	require.Equal(t, http.StatusUnauthorized, err.StatusCode())

	data, marshalErr := err.MarshalJSON()
	require.NoError(t, marshalErr)

	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}

	require.NoError(t, json.Unmarshal(data, &body))
	require.Equal(t, "invalid_api_key", body.Error.Code)
	require.Equal(t, "Api key is invalid", body.Error.Message)
	require.Equal(t, "upstream_error", body.Error.Type)
}

// A response of the upstream that failed is reported with its status as the
// failure of the upstream when its body names no error.
func TestErrorHandlerReportsFailedResponseItCannotRead(t *testing.T) {
	for _, tc := range []struct {
		name       string
		statusCode int
		body       string
		want       string
	}{
		{
			name:       "no body",
			statusCode: http.StatusBadGateway,
			want:       `{"error":{"code":"bad_response","message":"bad response status code 502","type":"upstream_error"}}`,
		},
		{
			name:       "the page of a gateway",
			statusCode: http.StatusBadGateway,
			body:       `<html><body>502 Bad Gateway</body></html>`,
			want:       `{"error":{"code":"bad_response","message":"<html><body>502 Bad Gateway</body></html>","type":"upstream_error"}}`,
		},
		{
			name:       "a body that carries no error",
			statusCode: http.StatusInternalServerError,
			body:       `{}`,
			want:       `{"error":{"code":"bad_response","message":"bad response status code 500","type":"upstream_error"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{
				StatusCode: tc.statusCode,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			}

			err := ErrorHandler(resp)
			require.Equal(t, tc.statusCode, err.StatusCode())

			data, marshalErr := err.MarshalJSON()
			require.NoError(t, marshalErr)
			require.JSONEq(t, tc.want, string(data))
		})
	}
}

// The error of the upstream keeps the type it names.
func TestErrorHandlerKeepsTheTypeOfTheError(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusBadRequest,
		Header:     http.Header{},
		Body: io.NopCloser(strings.NewReader(
			`{"error":{"message":"no key","code":"invalid_api_key","type":"invalid_request_error"}}`,
		)),
	}

	err := ErrorHandler(resp)
	require.Equal(t, http.StatusBadRequest, err.StatusCode())

	data, marshalErr := err.MarshalJSON()
	require.NoError(t, marshalErr)
	require.JSONEq(
		t,
		`{"error":{"code":"invalid_api_key","message":"no key","type":"invalid_request_error"}}`,
		string(data),
	)
}

// An error the upstream sends with HTTP 200 in place of the images is reported
// as one, so that the relay retries the request.
func TestImageHandlerReportsErrorWithHTTP200(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	m := meta.NewMeta(nil, mode.ImagesGenerations, "Kwai-Kolors/Kolors", coremodel.ModelConfig{})
	m.RequestUsage.InputTokens = 7

	result, err := ImageHandler(m, c, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(
			strings.NewReader(`{"code":20042,"message":"Model does not exist"}`),
		),
	})
	require.NotNil(t, err)
	require.Equal(t, http.StatusBadGateway, err.StatusCode())

	data, marshalErr := err.MarshalJSON()
	require.NoError(t, marshalErr)
	require.JSONEq(
		t,
		`{"error":{"code":"20042","message":"Model does not exist","type":"upstream_error"}}`,
		string(data),
	)

	require.Zero(t, result.Usage.TotalTokens)
	require.Empty(t, recorder.Body.String())
}

func TestImageHandlerForwardsImages(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	m := meta.NewMeta(nil, mode.ImagesGenerations, "Kwai-Kolors/Kolors", coremodel.ModelConfig{})

	result, err := ImageHandler(m, c, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(
			`{"images":[{"url":"https://example.com/1.png"}],"timings":{"inference":0.5},"seed":1}`,
		)),
	})
	require.Nil(t, err)

	var response relaymodel.ImageResponse

	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.Len(t, response.Data, 1)
	assert.Equal(t, "https://example.com/1.png", response.Data[0].URL)
	assert.EqualValues(t, 1, result.Usage.TotalTokens)
}
