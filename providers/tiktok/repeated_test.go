package tiktok

import (
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/provider"
)

// Each record repeats the name of its chat, however long that is.
func TestLongChatName(t *testing.T) {
	long := "Chat History with " + strings.Repeat("x", 1<<19)
	for ex, tc := range map[provider.Extractor][2]string{
		userDataEx{}: {"user_data.json", `{"Direct Messages":{"` + long + `":[{}` + strings.Repeat(",{}", 99) + `]}}`},
		textEx{}:     {"Direct Messages.txt", long + ":\n" + strings.Repeat("From: a\n\n", 100)},
	} {
		if !ex.Match(tc[0]) {
			t.Fatalf("%s is not read", tc[0])
		}
		n, size := 0, 0
		err := ex.Extract(tc[0], strings.NewReader(tc[1]), func(r provider.RawRecord) error {
			n, size = n+1, size+len(r.Payload)
			return nil
		})
		if err != nil || n != 100 || size > 1<<20 {
			t.Errorf("%s: %d records of %d bytes, %v", tc[0], n, size, err)
		}
	}
}

func TestLongComment(t *testing.T) {
	lines := strings.Repeat("aaaaaaaa\n", 500_000)
	var payload int
	err := textEx{}.Extract("Comments.txt", strings.NewReader("Comment: x\n"+lines), func(r provider.RawRecord) error {
		payload = len(r.Payload)
		return nil
	})
	if err != nil || payload < len(lines) {
		t.Errorf("%d bytes, %v", payload, err)
	}
	if err := (textEx{}).Extract("Comments.txt", strings.NewReader("Comment: x\n"+lines+lines), func(provider.RawRecord) error { return nil }); err == nil {
		t.Error("a record without end is read")
	}
}

// Lines that belong to no record are none, however many there are.
func TestTextWithoutRecords(t *testing.T) {
	doc := strings.Repeat("https://www.tiktokv.com/share/video/7300000000000000000/\n\n", 160_000) + "Date: 2024-01-01 00:00:00\nLink: https://a.example/\n"
	n := 0
	err := textEx{}.Extract("Activity/Watch History.txt", strings.NewReader(doc), func(provider.RawRecord) error { n++; return nil })
	if err != nil || n != 1 {
		t.Errorf("%d records, %v", n, err)
	}
}
