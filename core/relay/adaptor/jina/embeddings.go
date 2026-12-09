package jina

import (
	"net/http"
	"strings"

	"github.com/bytedance/sonic/ast"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
)

func ConvertEmbeddingsRequest(
	meta *meta.Meta,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	return openai.ConvertEmbeddingsRequest(meta, req, true, func(node *ast.Node) (bool, error) {
		changed := false

		encodingFormat, _ := node.Get("encoding_format").StrictString()
		if encodingFormat == "base64" && !node.Get("embedding_type").Exists() {
			if _, err := node.Set("embedding_type", ast.NewString("base64")); err != nil {
				return false, err
			}

			changed = true
		}

		if _, err := node.Unset("encoding_format"); err != nil {
			return false, err
		}

		inputChanged, err := patchEmbeddingsInput(node)
		if err != nil {
			return false, err
		}

		return changed || inputChanged || encodingFormat != "", nil
	})
}

func patchEmbeddingsInput(node *ast.Node) (bool, error) {
	inputNode := node.Get("input")
	if !inputNode.Exists() {
		return false, nil
	}

	switch inputNode.TypeSafe() {
	case ast.V_STRING:
		text, err := inputNode.String()
		if err != nil {
			return false, err
		}

		*inputNode = ast.NewArray([]ast.Node{newJinaTextInput(text)})

		return true, nil
	case ast.V_ARRAY:
		changed := false

		err := inputNode.ForEach(func(_ ast.Sequence, item *ast.Node) bool {
			itemChanged, itemErr := patchEmbeddingsInputItem(item)
			if itemErr != nil {
				return false
			}

			changed = changed || itemChanged

			return true
		})
		if err != nil {
			return false, err
		}

		return changed, nil
	default:
		return false, nil
	}
}

func patchEmbeddingsInputItem(item *ast.Node) (bool, error) {
	switch item.TypeSafe() {
	case ast.V_STRING:
		text, err := item.String()
		if err != nil {
			return false, err
		}

		*item = newJinaTextInput(text)

		return true, nil
	case ast.V_OBJECT:
		imageURL, ok, err := openAIImageURL(item)
		if err != nil {
			return false, err
		}

		if ok {
			*item = newJinaImageInput(imageURL)
			return true, nil
		}

		imageNode := item.Get("image")
		if imageNode.Exists() && imageNode.TypeSafe() == ast.V_STRING {
			image, err := imageNode.String()
			if err != nil {
				return false, err
			}

			normalizedImage := normalizeJinaImage(image)
			if normalizedImage != image || item.Get("type").Exists() {
				*item = newJinaImageInput(normalizedImage)
				return true, nil
			}

			return false, nil
		}

		textNode := item.Get("text")
		if textNode.Exists() && textNode.TypeSafe() == ast.V_STRING && item.Get("type").Exists() {
			text, err := textNode.String()
			if err != nil {
				return false, err
			}

			*item = newJinaTextInput(text)

			return true, nil
		}

		return false, nil
	default:
		return false, nil
	}
}

func openAIImageURL(item *ast.Node) (string, bool, error) {
	typeNode := item.Get("type")
	if typeNode.Exists() {
		contentType, err := typeNode.String()
		if err != nil {
			return "", false, err
		}

		if contentType != "image_url" {
			return "", false, nil
		}
	}

	imageURLNode := item.Get("image_url")
	if !imageURLNode.Exists() || imageURLNode.TypeSafe() != ast.V_OBJECT {
		return "", false, nil
	}

	urlNode := imageURLNode.Get("url")
	if !urlNode.Exists() || urlNode.TypeSafe() != ast.V_STRING {
		return "", false, nil
	}

	imageURL, err := urlNode.String()
	if err != nil {
		return "", false, err
	}

	return imageURL, true, nil
}

func newJinaTextInput(text string) ast.Node {
	return ast.NewObject([]ast.Pair{
		ast.NewPair("text", ast.NewString(text)),
	})
}

func newJinaImageInput(image string) ast.Node {
	return ast.NewObject([]ast.Pair{
		ast.NewPair("image", ast.NewString(normalizeJinaImage(image))),
	})
}

func normalizeJinaImage(image string) string {
	if !strings.HasPrefix(image, "data:image/") {
		return image
	}

	_, base64Data, ok := strings.Cut(image, ";base64,")
	if !ok {
		return image
	}

	if base64Data == "" {
		return image
	}

	return base64Data
}
