package utils

import "github.com/bytedance/sonic"

var toolArgumentsJSON = sonic.Config{UseNumber: true}.Froze()

// UnmarshalToolArguments decodes the JSON string of a tool call's arguments.
// Numbers are kept as json.Number so that re-encoding them for another protocol
// does not round large integers through float64.
func UnmarshalToolArguments(arguments string, v any) error {
	return toolArgumentsJSON.UnmarshalFromString(arguments, v)
}
