package google

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/provider"
)

// A bookmark names the folders it is in, down to a level nobody uses, and the
// levels below that do not confuse the ones above.
func TestBookmarkFolders(t *testing.T) {
	link := `<DT><A HREF="https://a.example/">a</A>` + "\n"
	deep := maxBookmarkFolders + 5
	doc := "<DL>\n<DT><H3>A</H3>\n<DL>\n<DT><H3>B</H3>\n<DL>\n" + link +
		strings.Repeat("<DT><H3>C</H3>\n<DL>\n", deep) + link + strings.Repeat("</DL>\n", deep) + link + "</DL>\n" + link
	var got []string
	err := bookmarksEx{}.Extract("", strings.NewReader(doc), func(r provider.RawRecord) error {
		var b bookmark
		if err := json.Unmarshal(r.Payload, &b); err != nil {
			return err
		}
		got = append(got, b.Folder)
		return nil
	})
	want := []string{"A/B", "A/B" + strings.Repeat("/C", maxBookmarkFolders-3), "A/B", "A"}
	if err != nil || strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("folders = %q, %v", got, err)
	}
}
