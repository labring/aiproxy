package utils

import (
	"io"

	"github.com/bytedance/sonic"
)

var toolArgumentsJSON = sonic.Config{UseNumber: true}.Froze()

// UnmarshalToolArguments decodes the JSON string of a tool call's arguments.
// Numbers are kept as json.Number so that re-encoding them for another protocol
// does not round large integers through float64.
func UnmarshalToolArguments(arguments string, v any) error {
	return toolArgumentsJSON.UnmarshalFromString(arguments, v)
}

// NewToolResponseDecoder decodes a response body whose tool calls carry their
// arguments as a JSON object, keeping numbers as UnmarshalToolArguments does.
func NewToolResponseDecoder(r io.Reader) sonic.Decoder {
	return toolArgumentsJSON.NewDecoder(r)
}

// UnmarshalToolResponse is NewToolResponseDecoder for a single stream chunk.
func UnmarshalToolResponse(data []byte, v any) error {
	return toolArgumentsJSON.Unmarshal(data, v)
}
