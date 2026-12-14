package model

import (
	"strings"

	"github.com/labring/aiproxy/core/common"
)

// MaxBanReasonLength is the longest ban reason a group or a token keeps.
const MaxBanReasonLength = 255

// statusUpdate returns the columns written with the status of a group or a
// token: one that gets disabled keeps the ban reason it is given, one that
// gets enabled again has none.
func statusUpdate(status int, banReason string) map[string]any {
	if status == GroupStatusEnabled || status == TokenStatusEnabled {
		banReason = ""
	}

	return map[string]any{
		"status":     status,
		"ban_reason": common.TruncateByRune(strings.TrimSpace(banReason), MaxBanReasonLength),
	}
}
