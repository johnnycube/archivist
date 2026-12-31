package catalog

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/bundle"
	"github.com/johnnycube/archivist/internal/domain"
)

// repeated is a document of n times the same text, or of numbered ones.
type repeated struct {
	before, after string
	n             int
	item          func(i int) string
}

func (r repeated) writeTo(w io.Writer) error {
	if _, err := io.WriteString(w, r.before); err != nil {
		return err
	}
	for i := range r.n {
		if _, err := io.WriteString(w, r.item(i)); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, r.after)
	return err
}

// A small archive does not make an importer hold much more than one record:
// neither with what each of many events, or files of an event, repeats nor with
// a list that goes on for the whole file.
func TestSmallArchivesTakeLittleMemory(t *testing.T) {
	const maxHeap = 30 << 20
	long := strings.Repeat("x", 1<<20)
	same := func(s string) func(int) string { return func(int) string { return s } }
	for name, tc := range map[string]struct {
		source, member string
		doc            repeated
	}{
		"participants": {"facebook", "messages/inbox/a_1/message_1.json", repeated{`{"participants":[{}`, `],"messages":[{}]}`, 2_500_000, same(",{}")}},
		"events of a Hangouts conversation": {"google", "Takeout/Hangouts/Hangouts.json", repeated{
			`{"conversations":[{"conversation":{"conversation":{"id":{"id":"` + long + `"},"name":"` + long + `"}},"events":[{}`, `]}]}`, 400, same(",{}"),
		}},
		"nodes of a ChatGPT conversation": {"chatgpt", "conversations.json", repeated{
			`[{"title":"` + long + `","conversation_id":"` + long + `","mapping":{"a":{}`, `}}]`, 400, func(i int) string { return fmt.Sprintf(`,"%d":{"message":{"content":"x"}}`, i) },
		}},
		"fields of a Discord account": {"discord", "account/user.json", repeated{`{"a":1`, `}`, 500_000, func(i int) string { return fmt.Sprintf(`,"%d":1`, i) }}},
		"points of a path": {"google", "Takeout/Location History/Timeline.json", repeated{
			`{"semanticSegments":[{"startTime":"` + long + `","timelinePath":[{}`, `]}]}`, 400, same(`,{"point":"1,1"}`),
		}},
		"files of a tweet": {"twitter", "data/tweets.js", repeated{
			`window.YTD.tweets.part0 = [{"tweet":{"id_str":"` + long + `","full_text":"x","entities":{"media":[{}`, `]}}}]`, 400, same(`,{"media_url":"https://a.example/b.jpg"}`),
		}},
		"files of a direct message": {"twitter", "data/direct-messages.js", repeated{
			`window.YTD.direct_messages.part0 = [{"dmConversation":{"conversationId":"1","messages":[{"messageCreate":{"id":"` + long + `","text":"x","mediaUrls":[""`, `]}}]}}]`, 400, same(`,"https://a.example/b.jpg"`),
		}},
		"attachments of a note": {"google", "Takeout/Keep" + strings.Repeat("d", 1000) + "/a.json", repeated{
			`{"title":"x","createdTimestampUsec":1,"attachments":[{}`, `]}`, 100_000, same(`,{"filePath":"a"}`),
		}},
		"folders of bookmarks": {"google", "Takeout/Chrome/Bookmarks.html", repeated{"", `<DT><A HREF="https://a.example/">a</A>`, 60, same("<H3>" + long[1000:] + "</H3><DL>\n")}},
		"levels of bookmarks":  {"google", "Takeout/Chrome/Bookmarks.html", repeated{"", `<DT><A HREF="https://a.example/">a</A>`, 2_000_000, same("<DL>\n")}},
		"heads of a chat":      {"whatsapp", "WhatsApp Chat with A.txt", repeated{"", "", 200, same(strings.Repeat("\u200e", 330_000) + "04.05.22, 14:03 - a: b\n")}},
	} {
		t.Run(name, func(t *testing.T) {
			var b bytes.Buffer
			zw := zip.NewWriter(&b)
			w, err := zw.Create(tc.member)
			if err != nil {
				t.Fatal(err)
			}
			if err := tc.doc.writeTo(w); err != nil {
				t.Fatal(err)
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
			p, ok := New().Bundler(tc.source)
			if !ok {
				t.Fatalf("no source %q", tc.source)
			}
			// What is alive at an event, and at the end of the file.
			events, reads, peak := 0, 0, uint64(0)
			measure := func() {
				var m runtime.MemStats
				runtime.GC()
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapAlloc)
			}
			_, err = bundle.NewImporter(p).ImportParts(context.Background(), []bundle.Part{{
				Name: "export.zip", ReaderAt: watched{bytes.NewReader(b.Bytes()), func() {
					if reads++; reads%4 == 1 {
						measure()
					}
				}}, Size: int64(b.Len()),
			}}, func(ev domain.Event) error {
				if events++; events%50 == 1 && events < 1000 {
					measure()
					runtime.KeepAlive(ev)
				}
				return nil
			})
			if err != nil || events == 0 || peak > maxHeap {
				t.Errorf("%d events, %v, %d MB alive from an archive of %d KB", events, err, peak>>20, b.Len()>>10)
			}
			t.Logf("%d events, %d MB alive", events, peak>>20)
		})
	}
}

// watched measures at each read of the archive.
type watched struct {
	*bytes.Reader
	measure func()
}

func (w watched) ReadAt(p []byte, off int64) (int, error) {
	w.measure()
	return w.Reader.ReadAt(p, off)
}
