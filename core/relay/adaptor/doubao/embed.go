package doubao

import (
	"github.com/bytedance/sonic/ast"
	"github.com/labring/aiproxy/core/relay/meta"
)

func patchEmbeddingsVisionInput(node *ast.Node) (bool, error) {
	inputNode := node.Get("input")
	if !inputNode.Exists() {
		return false, nil
	}

	switch inputNode.TypeSafe() {
	case ast.V_ARRAY:
		changed := false

		err := inputNode.ForEach(func(_ ast.Sequence, item *ast.Node) bool {
			switch item.TypeSafe() {
			case ast.V_STRING:
				text, err := item.String()
				if err != nil {
					return false
				}

				*item = ast.NewObject([]ast.Pair{
					ast.NewPair("type", ast.NewString("text")),
					ast.NewPair("text", ast.NewString(text)),
				})

				changed = true

				return true
			case ast.V_OBJECT:
				textNode := item.Get("text")
				if textNode.Exists() && textNode.TypeSafe() == ast.V_STRING {
					_, err := item.Set("type", ast.NewString("text"))
					if err == nil {
						changed = true
					}

					return err == nil
				}

				imageNode := item.Get("image")
				if imageNode.Exists() && imageNode.TypeSafe() == ast.V_STRING {
					imageURL, err := imageNode.String()
					if err != nil {
						return false
					}

					if setEmbeddingVisionURLItem(item, "image", "image_url", imageURL) == nil {
						changed = true
						return true
					}

					return false
				}

				videoNode := item.Get("video")
				if videoNode.Exists() && videoNode.TypeSafe() == ast.V_STRING {
					videoURL, err := videoNode.String()
					if err != nil {
						return false
					}

					if setEmbeddingVisionURLItem(item, "video", "video_url", videoURL) == nil {
						changed = true
						return true
					}

					return false
				}

				if item.Get("image_url").Exists() {
					_, err := item.Set("type", ast.NewString("image_url"))
					if err == nil {
						changed = true
					}

					return err == nil
				}

				if item.Get("video_url").Exists() {
					_, err := item.Set("type", ast.NewString("video_url"))
					if err == nil {
						changed = true
					}

					return err == nil
				}

				return true
			default:
				return false
			}
		})
		if err != nil {
			return false, err
		}

		return changed, nil
	case ast.V_STRING:
		inputText, err := inputNode.String()
		if err != nil {
			return false, err
		}

		if _, err = node.Set("input", ast.NewArray([]ast.Node{
			ast.NewObject([]ast.Pair{
				ast.NewPair("type", ast.NewString("text")),
				ast.NewPair("text", ast.NewString(inputText)),
			}),
		})); err != nil {
			return false, err
		}

		return true, nil
	default:
		return false, nil
	}
}

func setEmbeddingVisionURLItem(
	item *ast.Node,
	sourceKey string,
	targetKey string,
	url string,
) error {
	_, err := item.Unset(sourceKey)
	if err != nil {
		return err
	}

	_, err = item.Set("type", ast.NewString(targetKey))
	if err != nil {
		return err
	}

	_, err = item.Set(targetKey, ast.NewObject([]ast.Pair{
		ast.NewPair("url", ast.NewString(url)),
	}))

	return err
}

func embeddingPreHandler(_ *meta.Meta, node *ast.Node) (bool, error) {
	return patchEmbeddingsVisionResponse(node)
}

func patchEmbeddingsVisionResponse(node *ast.Node) (bool, error) {
	dataNode := node.Get("data")
	if !dataNode.Exists() {
		return false, nil
	}

	switch dataNode.TypeSafe() {
	case ast.V_ARRAY:
		return false, nil
	case ast.V_OBJECT:
		embeddingNode := dataNode.Get("embedding")
		if !embeddingNode.Exists() {
			return false, nil
		}

		if _, err := dataNode.Set("object", ast.NewString("embedding")); err != nil {
			return false, err
		}

		if _, err := dataNode.Set("index", ast.NewNumber("0")); err != nil {
			return true, err
		}

		_, err := node.Set("data", ast.NewArray([]ast.Node{*dataNode}))

		return true, err
	default:
		return false, nil
	}
}
