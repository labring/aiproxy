//nolint:testpackage
package baidu

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

func TestConvertRequestSystemMessage(t *testing.T) {
	user := relaymodel.Message{Role: "user", Content: "hello"}
	assistant := relaymodel.Message{Role: "assistant", Content: "hi"}
	system := relaymodel.Message{Role: "system", Content: "be helpful"}
	developer := relaymodel.Message{Role: "developer", Content: "be brief"}

	for _, tc := range []struct {
		name     string
		messages []relaymodel.Message
		system   string
		want     []relaymodel.Message
	}{
		{"leading system", []relaymodel.Message{system, user}, "be helpful", []relaymodel.Message{user}},
		{"middle system", []relaymodel.Message{user, system, assistant}, "be helpful", []relaymodel.Message{user, assistant}},
		{"trailing system", []relaymodel.Message{user, system}, "be helpful", []relaymodel.Message{user}},
		{"no system", []relaymodel.Message{user, assistant}, "", []relaymodel.Message{user, assistant}},
		{"developer", []relaymodel.Message{developer, user}, "be brief", []relaymodel.Message{user}},
		{
			"all system and developer",
			[]relaymodel.Message{system, user, developer, assistant, system, user},
			"be helpful\nbe brief\nbe helpful",
			[]relaymodel.Message{user, assistant, user},
		},
		{
			"empty instructions",
			[]relaymodel.Message{{Role: "system"}, user, {Role: "developer", Content: ""}, assistant},
			"",
			[]relaymodel.Message{user, assistant},
		},
		{
			"empty instruction between",
			[]relaymodel.Message{system, {Role: "system"}, developer, user},
			"be helpful\nbe brief",
			[]relaymodel.Message{user},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(relaymodel.GeneralOpenAIRequest{Messages: tc.messages})
			if err != nil {
				t.Fatal(err)
			}

			req := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/",
				strings.NewReader(string(body)),
			)

			result, err := ConvertRequest(&meta.Meta{ActualModel: "ernie"}, req)
			if err != nil {
				t.Fatal(err)
			}

			var got ChatRequest
			if err := json.NewDecoder(result.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}

			if got.System != tc.system {
				t.Errorf("system = %q, want %q", got.System, tc.system)
			}

			if !reflect.DeepEqual(got.Messages, tc.want) {
				t.Errorf("messages = %#v, want %#v", got.Messages, tc.want)
			}
		})
	}
}

func TestConvertRequestStop(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop any
		want []string
	}{
		{"string", "END", []string{"END"}},
		{"array", []any{"a", "b"}, []string{"a", "b"}},
		{"mixed array", []any{"a", 1, "b"}, []string{"a", "b"}},
		{"absent", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(relaymodel.GeneralOpenAIRequest{
				Messages: []relaymodel.Message{{Role: "user", Content: "hello"}},
				Stop:     tc.stop,
			})
			if err != nil {
				t.Fatal(err)
			}

			req := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/",
				strings.NewReader(string(body)),
			)

			result, err := ConvertRequest(&meta.Meta{ActualModel: "ernie"}, req)
			if err != nil {
				t.Fatal(err)
			}

			var got ChatRequest
			if err := json.NewDecoder(result.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(got.Stop, tc.want) {
				t.Errorf("stop = %#v, want %#v", got.Stop, tc.want)
			}
		})
	}
}

func TestConvertRequestArrayContent(t *testing.T) {
	body := `{"messages":[
		{"role":"system","content":[{"type":"text","text":"be helpful"}]},
		{"role":"user","content":[{"type":"text","text":"hello"},{"type":"text","text":"world"}]},
		{"role":"assistant","reasoning_content":"thinking","content":[{"type":"text","text":"hi"}]},
		{"role":"user","content":"bye\n"}
	]}`

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/",
		strings.NewReader(body),
	)

	result, err := ConvertRequest(&meta.Meta{ActualModel: "ernie"}, req)
	if err != nil {
		t.Fatal(err)
	}

	var got ChatRequest
	if err := json.NewDecoder(result.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}

	want := []relaymodel.Message{
		{Role: "user", Content: "hello\nworld"},
		{Role: "assistant", ReasoningContent: "thinking", Content: "hi"},
		{Role: "user", Content: "bye\n"},
	}

	if got.System != "be helpful" {
		t.Errorf("system = %q, want %q", got.System, "be helpful")
	}

	if !reflect.DeepEqual(got.Messages, want) {
		t.Errorf("messages = %#v, want %#v", got.Messages, want)
	}
}
