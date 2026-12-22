package openai_test

import (
	"bytes"
	"context"
	"mime"
	"mime/multipart"
	"net/http"
	"testing"

	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertSTTRequestForwardsFormValues(t *testing.T) {
	t.Parallel()

	var body bytes.Buffer

	writer := multipart.NewWriter(&body)
	for _, field := range [][2]string{
		{"model", "alias"},
		{"response_format", "verbose_json"},
		{"timestamp_granularities[]", "word"},
		{"timestamp_granularities[]", "segment"},
	} {
		require.NoError(t, writer.WriteField(field[0], field[1]))
	}

	require.NoError(t, writer.Close())

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1/audio/transcriptions",
		&body,
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", writer.FormDataContentType())

	m := &meta.Meta{ActualModel: "whisper-1"}

	result, err := openai.ConvertSTTRequest(m, req)
	require.NoError(t, err)

	_, params, err := mime.ParseMediaType(result.Header.Get("Content-Type"))
	require.NoError(t, err)

	form, err := multipart.NewReader(result.Body, params["boundary"]).ReadForm(1 << 20)
	require.NoError(t, err)

	assert.Equal(t, map[string][]string{
		"model":                     {"whisper-1"},
		"response_format":           {"verbose_json"},
		"timestamp_granularities[]": {"word", "segment"},
	}, form.Value)
	assert.Equal(t, "verbose_json", m.GetString(openai.MetaResponseFormat))
}
