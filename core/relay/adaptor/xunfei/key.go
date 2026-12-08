package xunfei

import (
	"errors"
	"strings"

	"github.com/labring/aiproxy/core/relay/adaptor"
)

var _ adaptor.KeyValidator = (*Adaptor)(nil)

// ValidateKey accepts the key in either documented shape: app_id:api_key, or
// app_id|app_token. The key is sent to the upstream as it was configured, so
// either separator only tells the parts of the key apart.
func (a *Adaptor) ValidateKey(key string) error {
	if strings.ContainsAny(key, ":|") {
		return nil
	}

	return errors.New("invalid key format")
}
