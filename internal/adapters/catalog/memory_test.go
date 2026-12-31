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
// neither with what each of many events repeats nor with a list that goes on
// for the whole file.
func TestSmallArchivesTakeLittleMemory(t *testing.T) {
	const maxHeap = 50 << 20
	long := strings.Repeat("x", 1<<20)
	same := func(s string) func(int) string { return func(int) string { return s } }
	for name, tc := range map[string]struct {
		source, member string
		doc            repeated
	}{
		"participants": {"facebook", "messages/inbox/a_1/message_1.json", repeated{`{"participants":[{}`, `],"messages":[{}]}`, 4_000_000, same(",{}")}},
		"events of a Hangouts conversation": {"google", "Takeout/Hangouts/Hangouts.json", repeated{
			`{"conversations":[{"conversation":{"conversation":{"id":{"id":"` + long + `"},"name":"` + long + `"}},"events":[{}`, `]}]}`, 400, same(",{}"),
		}},
		"nodes of a ChatGPT conversation": {"chatgpt", "conversations.json", repeated{
			`[{"title":"` + long + `","conversation_id":"` + long + `","mapping":{"a":{}`, `}}]`, 400, func(i int) string { return fmt.Sprintf(`,"%d":{"message":{"content":"x"}}`, i) },
		}},
		"fields of a Discord account": {"discord", "account/user.json", repeated{`{"a":1`, `}`, 1_500_000, func(i int) string { return fmt.Sprintf(`,"%d":1`, i) }}},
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
			events, peak := 0, uint64(0)
			measure := func() {
				var m runtime.MemStats
				runtime.GC()
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapAlloc)
			}
			_, err = bundle.NewImporter(p).ImportParts(context.Background(), []bundle.Part{{
				Name: "export.zip", ReaderAt: watched{bytes.NewReader(b.Bytes()), measure}, Size: int64(b.Len()),
			}}, func(domain.Event) error {
				if events++; events%100 == 1 && events < 1000 {
					measure()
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
