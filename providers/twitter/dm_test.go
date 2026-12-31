package twitter

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/provider"
)

// What is not a message is one unknown record; the rest of the conversation
// stays.
func TestConversationAfterAnUnknownEntry(t *testing.T) {
	doc := `window.YTD.direct_messages.part0 = [{"dmConversation":{"conversationId":"1-2","messages":[
		{"messageCreate":{"id":"1"}},{"a":1,"b":2},null,{"messageCreate":{"id":"2"}}]}}]`
	var kinds []string
	err := dmExtractor{}.Extract("data/direct-messages.js", strings.NewReader(doc), func(r provider.RawRecord) error {
		kinds = append(kinds, r.Kind)
		return nil
	})
	if got := strings.Join(kinds, " "); err != nil || got != "dm unknown unknown dm" {
		t.Errorf("records = %s, %v", got, err)
	}
}

// A conversation is one record of the file and may have more values than other
// records: each message counts for itself.
func TestLongConversation(t *testing.T) {
	const messages = 120_000
	var b strings.Builder
	b.WriteString(`window.YTD.direct_messages.part0 = [{"dmConversation":{"conversationId":"1-2","messages":[{"joinConversation":{}}`)
	for i := range messages {
		fmt.Fprintf(&b, `,{"messageCreate":{"recipientId":"1","reactions":[],"urls":[],"text":"hi","mediaUrls":[],"senderId":"2","id":"%d","createdAt":"2024-01-01T00:00:00.000Z","editHistory":[]}}`, i)
	}
	b.WriteString(`]}}]`)
	n := 0
	err := dmExtractor{}.Extract("data/direct-messages.js", strings.NewReader(b.String()), func(r provider.RawRecord) error {
		if r.Kind == "dm" {
			n++
		}
		return nil
	})
	if err != nil || n != messages {
		t.Errorf("%d messages, %v", n, err)
	}
}

// What is not a conversation is kept, as long as it is no longer than others.
func TestNoConversation(t *testing.T) {
	for doc, want := range map[string]string{
		`[{"dmConversation":{"conversationId":"1-2","messages":{}}}]`: "unknown",
		`[{"dmConversation":{"conversationId":"1-2","messages":[]}}]`: "",
		`[{"dmConversation":{"conversationId":"1-2"}}]`:               "",
		`[{"conversationId":"1-2","messages":[{"a":{}}]}]`:            "dm_event",
		`[{"dmConversation":{}},null,7]`:                              "unknown unknown unknown",
		`[{"a":[1` + strings.Repeat(",1", 1_000_000) + `]}]`:          "parse JS-wrapped array: json record holds too many values (more than 1000000)",
	} {
		var got []string
		err := dmExtractor{}.Extract("", strings.NewReader("x = "+doc), func(r provider.RawRecord) error {
			got = append(got, r.Kind)
			return nil
		})
		if err != nil {
			got = append(got, err.Error())
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%.80s: %q, want %q", doc, s, want)
		}
	}
}

// The id of the conversation is read once, however many messages repeat it.
func TestLongConversationID(t *testing.T) {
	doc := `x = [{"dmConversation":{"conversationId":"` + strings.Repeat("1", 8<<20) + `","messages":[{}` + strings.Repeat(",{}", 100_000) + `]}}]`
	n, start := 0, time.Now()
	err := dmExtractor{}.Extract("", strings.NewReader(doc), func(provider.RawRecord) error { n++; return nil })
	if took := time.Since(start); err != nil || n != 100_001 || took > 20*time.Second {
		t.Errorf("%d messages, %v, in %v", n, err, took)
	}
}
