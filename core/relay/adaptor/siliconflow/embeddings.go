package siliconflow

import (
	"strings"

	"github.com/bytedance/sonic/ast"
	"github.com/labring/aiproxy/core/relay/meta"
)

func isVLEmbeddingModel(meta *meta.Meta) bool {
	if meta == nil {
		return false
	}

	if vision, ok := meta.ModelConfig.SupportVision(); ok && vision {
		return true
	}

	return isVLEmbeddingModelName(meta.OriginModel) ||
		isVLEmbeddingModelName(meta.ActualModel)
}

func isVLEmbeddingModelName(modelName string) bool {
	modelName = strings.ToLower(modelName)
	return strings.Contains(modelName, "multimodal") ||
		strings.Contains(modelName, "vision") ||
		(strings.Contains(modelName, "vl") && strings.Contains(modelName, "embedding"))
}

func patchVLEmbeddingsInput(node *ast.Node) (bool, error) {
	inputNode := node.Get("input")
	if !inputNode.Exists() {
		return false, nil
	}

	switch inputNode.TypeSafe() {
	case ast.V_ARRAY:
		changed := false

		err := inputNode.ForEach(func(_ ast.Sequence, item *ast.Node) bool {
			itemChanged, itemErr := patchVLEmbeddingsInputItem(item)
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
	case ast.V_OBJECT:
		return patchVLEmbeddingsInputItem(inputNode)
	default:
		return false, nil
	}
}

func patchVLEmbeddingsInputItem(item *ast.Node) (bool, error) {
	if item.TypeSafe() != ast.V_OBJECT {
		return false, nil
	}

	imageURL, ok, err := openAIEmbeddingImageURL(item)
	if err != nil {
		return false, err
	}

	if ok {
		*item = newVLEmbeddingImageInput(imageURL)
		return true, nil
	}

	typeNode := item.Get("type")
	if !typeNode.Exists() {
		return false, nil
	}

	contentType, err := typeNode.String()
	if err != nil {
		return false, err
	}

	switch contentType {
	case "text":
		textNode := item.Get("text")
		if textNode.Exists() && textNode.TypeSafe() == ast.V_STRING {
			text, err := textNode.String()
			if err != nil {
				return false, err
			}

			*item = newVLEmbeddingTextInput(text)

			return true, nil
		}
	case "image":
		imageNode := item.Get("image")
		if imageNode.Exists() && imageNode.TypeSafe() == ast.V_STRING {
			image, err := imageNode.String()
			if err != nil {
				return false, err
			}

			*item = newVLEmbeddingImageInput(image)

			return true, nil
		}
	}

	return false, nil
}

func openAIEmbeddingImageURL(item *ast.Node) (string, bool, error) {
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

func newVLEmbeddingTextInput(text string) ast.Node {
	return ast.NewObject([]ast.Pair{
		ast.NewPair("text", ast.NewString(text)),
	})
}

func newVLEmbeddingImageInput(image string) ast.Node {
	return ast.NewObject([]ast.Pair{
		ast.NewPair("image", ast.NewString(image)),
	})
}
