package openai_test

import (
	"testing"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertMessagesToInputItemsToolOutput(t *testing.T) {
	const imageURL = "data:image/png;base64,aGVsbG8="

	tests := []struct {
		name    string
		content any
		want    string
	}{
		{
			name:    "string",
			content: "done",
			want:    `"done"`,
		},
		{
			name: "typed text and image parts",
			content: []relaymodel.MessageContent{
				{Type: relaymodel.ContentTypeText, Text: "screenshot"},
				{
					Type:     relaymodel.ContentTypeImageURL,
					ImageURL: &relaymodel.ImageURL{URL: imageURL},
				},
			},
			want: `[{"type":"input_text","text":"screenshot"},` +
				`{"type":"input_image","image_url":"` + imageURL + `"}]`,
		},
		{
			name: "decoded image part",
			content: []any{
				map[string]any{
					"type":      "image_url",
					"image_url": map[string]any{"url": imageURL, "detail": "high"},
				},
			},
			want: `[{"type":"input_image","image_url":"` + imageURL + `","detail":"high"}]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items := openai.ConvertMessagesToInputItems([]relaymodel.Message{{
				Role:       relaymodel.RoleTool,
				ToolCallID: "call_1",
				Content:    tt.content,
			}})
			require.Len(t, items, 1)

			data, err := sonic.Marshal(items[0])
			require.NoError(t, err)

			var got struct {
				Output any `json:"output"`
			}
			require.NoError(t, sonic.Unmarshal(data, &got))

			var want any
			require.NoError(t, sonic.UnmarshalString(tt.want, &want))
			assert.Equal(t, want, got.Output)
		})
	}
}
