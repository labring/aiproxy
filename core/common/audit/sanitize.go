// Package audit keeps a request of the admin API as it may be written to an
// audit log: whatever grants access to something is replaced by a marker
// before any of it is stored.
package audit

import (
	"maps"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/bytedance/sonic/ast"
	"github.com/labring/aiproxy/core/common"
)

const (
	// Set marks a value that was sent and was not kept.
	Set = "<set>"
	// Empty marks a sensitive value that was sent empty.
	Empty = "<empty>"
	// Oversized marks a body that was too long to be kept.
	Oversized = "<oversized>"
	// Cut marks the end of a body that was kept in part.
	Cut = "<cut>"
)

// secretNames are the keys whose value is never kept, whatever they hold.
var secretNames = map[string]struct{}{
	"ak":            {},
	"authorization": {},
	"credentials":   {},
	"dsn":           {},
	"headers":       {},
	"key":           {},
	"params":        {},
	"passwd":        {},
	"password":      {},
	"secret":        {},
	"sk":            {},
	"token":         {},
}

// secretParts are the parts a key can carry anywhere.
var secretParts = []string{
	"authorization", "credential", "passwd", "password", "secret",
}

// secretSuffixes and secretPrefixes are the parts a key can carry at its end
// and at its start. A key that merely holds one of them, like keyword, names
// something else.
var (
	secretSuffixes = []string{"_adc", "header", "headers", "key", "keys", "token", "tokens"}
	secretPrefixes = []string{"key_", "token_"}
)

// IsSecret reports whether the value of a key is never kept.
func IsSecret(key string) bool {
	key = strings.ToLower(key)

	if _, ok := secretNames[key]; ok {
		return true
	}

	for _, part := range secretParts {
		if strings.Contains(key, part) {
			return true
		}
	}

	for _, part := range secretSuffixes {
		if strings.HasSuffix(key, part) {
			return true
		}
	}

	for _, part := range secretPrefixes {
		if strings.HasPrefix(key, part) {
			return true
		}
	}

	return false
}

// urlNames are the keys whose value is an address: the address is kept, what
// it carries to authenticate or select is not.
var urlNames = map[string]struct{}{
	"base_url":   {},
	"github_url": {},
	"proxy_url":  {},
	"url":        {},
}

// SanitizeQuery returns the query of a request as it may be kept, cut down
// to limit bytes. The admin key travels in the key parameter as well as a
// channel filter, so its value is never kept either.
func SanitizeQuery(values url.Values, limit int) string {
	var out strings.Builder

	for _, key := range slices.Sorted(maps.Keys(values)) {
		for _, value := range values[key] {
			if out.Len() > 0 {
				out.WriteString("&")
			}

			out.WriteString(url.QueryEscape(key))
			out.WriteString("=")

			if IsSecret(key) {
				if value == "" {
					value = Empty
				} else {
					value = Set
				}
			} else {
				value = url.QueryEscape(value)
			}

			out.WriteString(value)
		}
	}

	return common.TruncateByRune(out.String(), limit)
}

// SanitizeJSON returns a JSON body as it may be kept: compact, with the
// values that grant access replaced by markers, and no longer than limit
// bytes. A longer body is cut and ends with Cut. A body that is not JSON
// yields an empty string.
func SanitizeJSON(body []byte, limit int) string {
	return sanitize(body, limit, false)
}

// SanitizeOptions returns the body of an option update as it may be kept. The
// keys of its top-level object name options, so none of them is read as the
// name of a credential.
func SanitizeOptions(body []byte, limit int) string {
	return sanitize(body, limit, true)
}

func sanitize(body []byte, limit int, namesKeys bool) string {
	node, err := common.GetValidatedJSONNode(body)
	if err != nil {
		return ""
	}

	kept := redacted(&node, namesKeys)

	out, err := kept.MarshalJSON()
	if err != nil {
		return ""
	}

	return cut(out, limit)
}

// cut keeps the start of a sanitized body, and marks it when it had to be
// cut. Cutting it is safe: nothing that grants access is left in it.
func cut(body []byte, limit int) string {
	if len(body) <= limit {
		return string(body)
	}

	room := limit - len(Cut) - 1
	if room <= 0 {
		return Cut
	}

	return string(common.TruncateBytesByRune(body, room)) + " " + Cut
}

// redacted copies a node without the values that are not kept. Only the keys
// of the top-level object can be names; below it a key marks a value that is
// not kept.
func redacted(node *ast.Node, namesKeys bool) ast.Node {
	switch node.TypeSafe() {
	case ast.V_OBJECT:
		return redactedObject(node, namesKeys)
	case ast.V_ARRAY:
		return redactedArray(node)
	default:
		return *node
	}
}

func redactedObject(node *ast.Node, namesKeys bool) ast.Node {
	members, err := node.MapUseNode()
	if err != nil {
		return ast.NewString(Set)
	}

	keys := make([]string, 0, len(members))

	for key := range members {
		keys = append(keys, key)
	}

	sort.Strings(keys)

	pairs := make([]ast.Pair, 0, len(keys))

	for _, key := range keys {
		value := members[key]

		switch {
		case namesKeys:
			value = redacted(&value, false)
		case IsSecret(key):
			value = ast.NewString(secretMarker(&value))
		case isAddress(key):
			value = redactedAddress(&value)
		default:
			value = redacted(&value, false)
		}

		pairs = append(pairs, ast.Pair{Key: key, Value: value})
	}

	return ast.NewObject(pairs)
}

func redactedArray(node *ast.Node) ast.Node {
	members, err := node.ArrayUseNode()
	if err != nil {
		return ast.NewArray(nil)
	}

	items := make([]ast.Node, 0, len(members))

	for i := range members {
		items = append(items, redacted(&members[i], false))
	}

	return ast.NewArray(items)
}

func isAddress(key string) bool {
	_, ok := urlNames[strings.ToLower(key)]

	return ok
}

// secretMarker tells whether a sensitive value was sent empty or not, which is
// all an audit keeps of it.
func secretMarker(value *ast.Node) string {
	switch value.TypeSafe() {
	case ast.V_NULL:
		return Empty
	case ast.V_STRING:
		s, err := value.String()
		if err == nil && s == "" {
			return Empty
		}
	case ast.V_OBJECT, ast.V_ARRAY:
		// The members of a value are counted once it is read as a whole.
		_ = value.Load()

		if length, err := value.Len(); err == nil && length == 0 {
			return Empty
		}
	}

	return Set
}

// redactedAddress keeps the scheme, host and path of an address, and drops
// its user information, query and fragment: a proxy password, an API key or a
// session in the query would otherwise be kept.
func redactedAddress(value *ast.Node) ast.Node {
	address, err := value.String()
	if err != nil {
		return *value
	}

	parsed, err := url.Parse(address)
	if err != nil {
		return ast.NewString(Set)
	}

	if parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == "" {
		return *value
	}

	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""

	return ast.NewString(parsed.String())
}
