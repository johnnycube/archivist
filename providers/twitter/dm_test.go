package twitter

import (
	"strings"
	"testing"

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
