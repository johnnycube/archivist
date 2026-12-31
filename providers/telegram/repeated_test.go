package telegram

import (
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/provider"
)

// Every message repeats the name of its chat, however long that is.
func TestLongChatName(t *testing.T) {
	long := strings.Repeat("x", 1<<20)
	doc := `{"name":"` + long + `","type":"` + long + `","id":"` + long + `","messages":[{"id":1}` + strings.Repeat(`,{"id":2}`, 99) + `]}`
	n, size := 0, 0
	err := New().Extractors()[0].Extract("result.json", strings.NewReader(doc), func(r provider.RawRecord) error {
		n, size = n+1, size+len(r.Payload)
		return nil
	})
	if err != nil || n != 100 || size > 1<<20 {
		t.Errorf("%d messages of %d bytes, %v", n, size, err)
	}
}

// A section that is only shown in part may hold a long text.
func TestLongTextOfAnotherSection(t *testing.T) {
	doc := `{"about":"` + strings.Repeat("a", 2<<20) + `","other":{"note":"` + strings.Repeat("b", 2<<20) + `"},"chats":{"list":[{"name":"n","type":"t","id":1,"messages":[{"id":1}]}]}}`
	var kinds []string
	err := New().Extractors()[0].Extract("result.json", strings.NewReader(doc), func(r provider.RawRecord) error {
		kinds = append(kinds, r.Kind)
		return nil
	})
	if got := strings.Join(kinds, " "); err != nil || !strings.Contains(got, "message") {
		t.Errorf("%s, %v", got, err)
	}
}
