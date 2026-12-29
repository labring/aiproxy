package openai

import (
	"context"
	"fmt"
	"strings"

	"github.com/bytedance/sonic/ast"
	"github.com/labring/aiproxy/core/common/image"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

// InlineChatImages converts remote image parts to data URLs and removes detail.
// A provider may also accept its own uploaded files, identified by filePrefix.
func InlineChatImages(ctx context.Context, node *ast.Node, filePrefix string) (bool, error) {
	changed := false

	messages := node.Get("messages")
	if messages == nil || messages.TypeSafe() != ast.V_ARRAY {
		return changed, nil
	}

	for i := 0; messages.Index(i).Exists(); i++ {
		parts := messages.Index(i).Get("content")
		if parts == nil || parts.TypeSafe() != ast.V_ARRAY {
			continue
		}

		for j := 0; parts.Index(j).Exists(); j++ {
			part := parts.Index(j)
			if kind, _ := part.Get("type").String(); kind != relaymodel.ContentTypeImageURL {
				continue
			}

			patched, err := patchImage(ctx, part.Get("image_url"), filePrefix)
			if err != nil {
				return false, err
			}

			changed = changed || patched
		}
	}

	return changed, nil
}

func patchImage(ctx context.Context, img *ast.Node, filePrefix string) (bool, error) {
	raw, err := img.Get("url").String()
	if err != nil {
		return false, fmt.Errorf("invalid image_url.url: %w", err)
	}

	data, err := imageDataURL(ctx, raw, filePrefix)
	if err != nil {
		return false, err
	}

	removed, err := img.Unset("detail")
	if err != nil || data == raw {
		return removed, err
	}

	return img.Set("url", ast.NewString(data))
}

func InlineRequestImages(
	ctx context.Context,
	chat *relaymodel.GeneralOpenAIRequest,
	filePrefix string,
) error {
	for _, msg := range chat.Messages {
		parts, _ := msg.Content.([]relaymodel.MessageContent)
		for _, part := range parts {
			if part.ImageURL == nil {
				continue
			}

			data, err := imageDataURL(ctx, part.ImageURL.URL, filePrefix)
			if err != nil {
				return err
			}

			part.ImageURL.URL = data
			part.ImageURL.Detail = ""
		}
	}

	return nil
}

func imageDataURL(ctx context.Context, raw, filePrefix string) (string, error) {
	if strings.HasPrefix(raw, "data:") || (filePrefix != "" && strings.HasPrefix(raw, filePrefix)) {
		return raw, nil
	}

	mime, data, err := image.GetImageFromURL(ctx, raw)
	if err != nil {
		return "", fmt.Errorf("convert image to base64: %w", err)
	}

	return "data:" + mime + ";base64," + data, nil
}
