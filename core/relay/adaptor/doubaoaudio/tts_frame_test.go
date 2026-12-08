//nolint:testpackage
package doubaoaudio

import (
	"encoding/binary"
	"testing"
)

// A frame of the upstream is read by position, so one that is too short for
// its type is refused instead of being read past its end.
func TestParseResponseRefusesShortFrames(t *testing.T) {
	cases := map[string][]byte{
		"header only":       {0x01, 0xb1, 0x00, 0x00},
		"no audio payload":  {0x01, 0xb1},
		"short error frame": {0x01, 0xf1, 0x00, 0x00, 1, 2, 3},
	}

	for name, frame := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parseResponse(frame); err == nil {
				t.Fatalf("expected an error for %x", frame)
			}
		})
	}
}

// A well-formed audio frame is read the way it always was.
func TestParseResponseReadsAudioFrame(t *testing.T) {
	audio := []byte{1, 2, 3, 4}
	frame := make([]byte, 0, 4+4+4+len(audio))
	// version 0, header of one 4-byte word, no message compression
	frame = append(frame, 0x01, 0xb1, 0x00, 0x00)
	// sequence number of the frame
	frame = binary.BigEndian.AppendUint32(frame, 1)
	// size of the audio
	frame = binary.BigEndian.AppendUint32(frame, 4)
	frame = append(frame, audio...)

	resp, err := parseResponse(frame)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if string(resp.Audio) != string(audio) {
		t.Fatalf("audio payload mismatch: %x", resp.Audio)
	}
}
