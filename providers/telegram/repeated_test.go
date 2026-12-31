package telegram

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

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

// Many entities of one message are read in one go.
func TestManyEntities(t *testing.T) {
	const n = 200_000
	var b strings.Builder
	b.WriteString(`{"chat":{"id":"1"},"message":{"id":1,"type":"message","text":"","text_entities":[{"type":"plain","text":"a"}`)
	for i := range n {
		fmt.Fprintf(&b, `,{"type":"mention","text":"@%d"},{"type":"link","text":"https://a.example/%d"}`, i, i)
	}
	b.WriteString(`]}}`)
	start := time.Now()
	evs, err := New().Normalize(context.Background(), provider.RawRecord{Kind: "message", Payload: []byte(b.String())})
	if took := time.Since(start); err != nil || len(evs) != 1 || took > 20*time.Second {
		t.Fatalf("%d events, %v, in %v", len(evs), err, took)
	}
	links, _ := evs[0].Metadata["links"].([]string)
	mentions, _ := evs[0].Metadata["mentions"].([]string)
	if len(links) != n || len(mentions) != n || !strings.HasPrefix(evs[0].Body, "a@0https://a.example/0@1") {
		t.Errorf("%d links, %d mentions, %.40s", len(links), len(mentions), evs[0].Body)
	}
}
