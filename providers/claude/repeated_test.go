package claude

import (
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/provider"
)

// Every message repeats the name of its conversation, and every document that
// of its project, however long they are.
func TestLongNames(t *testing.T) {
	long := strings.Repeat("x", 1<<20)
	for _, tc := range []struct {
		ex  provider.Extractor
		doc string
		max int
	}{
		{convExtractor{}, `[{"name":"` + long + `","model":"` + long + `","chat_messages":[{"text":"a"}` + strings.Repeat(`,{"text":"a"}`, 99) + `]}]`, 2 << 20},
		{convExtractor{}, `[{"uuid":"` + long + `","chat_messages":[{"text":"a"}` + strings.Repeat(`,{"text":"a"}`, 99) + `]}]`, 2 << 20},
		{projectExtractor{}, `[{"uuid":"` + long + `","name":"` + long + `","docs":[{}` + strings.Repeat(`,{}`, 99) + `]}]`, 4 << 20},
	} {
		n, size := 0, 0
		err := tc.ex.Extract("", strings.NewReader(tc.doc), func(r provider.RawRecord) error {
			n, size = n+1, size+len(r.Payload)
			return nil
		})
		if err != nil || n < 100 || size > tc.max {
			t.Errorf("%.12s: %d records of %d bytes, %v", tc.doc, n, size, err)
		}
	}
}
