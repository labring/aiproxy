package anthropic_test

import (
	"testing"

	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/stretchr/testify/assert"
)

// A delta carries neither a usage nor an error, so it is forwarded as
// received. The usage of a later event is still applied on top of the one the
// stream started with.
func TestClaudeStreamHandlerAppliesUsageReportedAfterDeltas(t *testing.T) {
	t.Parallel()

	const messageDelta = `data: {"type": "message_delta", "delta": {"stop_reason": "end_turn"}, "usage": {"output_tokens": 5}}`

	w, result := forwardClaudeStream(t,
		&meta.Meta{OriginModel: "claude-sonnet-4-5", ActualModel: "claude-sonnet-4-5"},
		claudeMessageStart, claudeContentDelta, messageDelta,
	)

	assert.Equal(t,
		"event: message_start\n"+claudeMessageStart+"\n\n"+
			"event: content_block_delta\n"+claudeContentDelta+"\n\n"+
			"event: message_delta\n"+messageDelta+"\n\n",
		w.Body.String(),
	)
	assert.Equal(t, "msg_1", result.UpstreamID)
	assert.EqualValues(t, 10, result.Usage.InputTokens)
	assert.EqualValues(t, 5, result.Usage.OutputTokens)
}

// Until a usage arrives the content of the stream is still read, so that the
// completion tokens can be counted when the upstream reports none.
func TestClaudeStreamHandlerCountsContentWhenNoUsageIsReported(t *testing.T) {
	t.Parallel()

	mt := &meta.Meta{
		OriginModel:  "claude-sonnet-4-5",
		ActualModel:  "claude-sonnet-4-5",
		RequestUsage: model.Usage{InputTokens: 7},
	}

	_, result := forwardClaudeStream(t, mt, claudeContentDelta)

	assert.EqualValues(t, 7, result.Usage.InputTokens)
	assert.EqualValues(
		t,
		openai.CountTokenText("hi", "claude-sonnet-4-5"),
		result.Usage.OutputTokens,
	)
}
