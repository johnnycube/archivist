package google

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

// A conversation is one record of the file and may have more values than other
// records: each event counts for itself. In both layouts.
func TestLongHangoutsConversation(t *testing.T) {
	const events = 50_000
	var list strings.Builder
	for i := range events {
		if i > 0 {
			list.WriteByte(',')
		}
		fmt.Fprintf(&list, `{"event_id":"e%d","sender_id":{"gaia_id":"1","chat_id":"1"},"timestamp":"1468515874000000","event_type":"REGULAR_CHAT_MESSAGE","self_event_state":{"user_id":{"gaia_id":"1","chat_id":"1"},"notification_level":"RING"},"chat_message":{"message_content":{"segment":[{"type":"TEXT","text":"hi","formatting":{"bold":false,"italics":false}}]}}}`, i)
	}
	const info = `{"id":{"id":"c"},"participant_data":[{"id":{"chat_id":"1"},"fallback_name":"Alice"},{"id":{"chat_id":"2"},"fallback_name":"Bob"}]}`
	for layout, doc := range map[string]string{
		"current": `{"conversation":{"conversation_id":{"id":"c"},"conversation":` + info + `},"events":[` + list.String() + `]}`,
		"older":   `{"conversation_id":{"id":"c"},"response_header":{},"conversation_state":{"conversation_id":{"id":"c"},"conversation":` + info + `,"event":[` + list.String() + `]}}`,
	} {
		n := 0
		err := hangoutsEx{}.Extract("Hangouts.json", strings.NewReader(`{"conversations":[`+doc+`]}`), func(r provider.RawRecord) error {
			if n++; n < events {
				return nil
			}
			evs, err := New().Normalize(context.Background(), r)
			if err != nil || len(evs) != 1 || evs[0].Actor != "Alice" || evs[0].Title != "Hangouts with Alice, Bob" || evs[0].ThreadExternalID != "g.hangouts:c" {
				t.Errorf("%s: %+v, %v", layout, evs, err)
			}
			return nil
		})
		if err != nil || n != events {
			t.Errorf("%s: %d events, %v", layout, n, err)
		}
	}
}

// A long path goes on in parts, and its events are the same as those of the
// whole.
func TestLongPathIsTheSameInParts(t *testing.T) {
	var points strings.Builder
	points.WriteString(`{"point":"nowhere"}`)
	for i := range 2500 {
		fmt.Fprintf(&points, `,{"point":"50.%04d°, 14.0°","durationMinutesOffsetFromStartTime":"%d"}`, i, i%7)
	}
	for key, start := range map[string]string{"timelinePath": `"2024-01-02T03:04:05Z"`, "TimelinePath": `"no time"`} {
		segment := `{"startTime":` + start + `,"endTime":"2024-01-02T05:04:05Z","visit":{"topCandidate":{"placeLocation":"geo:50.1,14.2"}},"` + key + `":[` + points.String() + `]}`
		read := func(raws ...json.RawMessage) string {
			var out []domain.Event
			for _, raw := range raws {
				evs, err := New().Normalize(context.Background(), rec("semantic_segment", raw))
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, evs...)
			}
			b, err := json.Marshal(out)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		var parts []json.RawMessage
		if err := splitSegment(json.RawMessage(segment), func(p json.RawMessage) error { parts = append(parts, p); return nil }); err != nil {
			t.Fatal(err)
		}
		if len(parts) != 3 || read(parts...) != read(json.RawMessage(segment)) {
			t.Errorf("start %s: %d parts, not the events of the whole", start, len(parts))
		}
	}
}

// The start of a segment is read once, however many parts repeat it.
func TestLongStartOfALongPath(t *testing.T) {
	for name, start := range map[string]string{"no time": strings.Repeat("x", 8<<20), "a time": strings.Repeat(" ", 8<<20) + "2024-01-02T03:04:05Z"} {
		segment := `{"startTime":"` + start + `","timelinePath":[{}` + strings.Repeat(`,{"point":"1,1","durationMinutesOffsetFromStartTime":"1"}`, 2500) + `]}`
		size := 0
		err := splitSegment(json.RawMessage(segment), func(p json.RawMessage) error {
			size += len(p)
			evs, err := New().Normalize(context.Background(), rec("semantic_segment", p))
			if err != nil || len(evs) == 0 || evs[0].OccurredAt.IsZero() != (name == "no time") {
				t.Errorf("%s: %d events, %v", name, len(evs), err)
			}
			return err
		})
		if err != nil || size > 1<<20 {
			t.Errorf("%s: parts of %d bytes, %v", name, size, err)
		}
	}
}

// The column is the one with the name, else the first that has it in its name,
// and one of many is found as fast.
func TestColumns(t *testing.T) {
	row := map[string]string{"\ufeffVideo-ID": " 1 ", "a video id": "2", "Parent comment ID": "3", "b comment id": "4", "c comment id": "5", "a": "", "z": "x", "y": "x "}
	for want, got := range map[string]string{
		"1": field(row, "video id"), "4": field(row, "comment id", "parent", "top"), "3": field(row, "parent comment id"), "": field(row, "price"),
		"x": sniff(row, func(v string) bool { return v == "x" }),
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	for i := range 1024 {
		row[fmt.Sprintf("c%d", i)] = ""
	}
	if n := testing.AllocsPerRun(10, func() { _ = field(row, "comment text") }); n > 100 {
		t.Errorf("%v allocations for a column of 1024", n)
	}
}
