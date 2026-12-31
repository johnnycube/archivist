//go:build !race

// The race detector makes these twenty times slower, minutes in all, and has
// nothing to find in them; "make cover" runs them.

package catalog

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"testing"
	"time"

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
	const maxHeap = 64 << 20
	long := strings.Repeat("x", 1<<20)
	same := func(s string) func(int) string { return func(int) string { return s } }
	for name, tc := range map[string]struct {
		source, member string
		doc            repeated
		refused        bool
		maxMB          uint64 // if not maxHeap
	}{
		"participants": {source: "facebook", member: "messages/inbox/a_1/message_1.json", doc: repeated{`{"participants":[{}`, `],"messages":[{}]}`, 2_500_000, same(",{}")}},
		"events of a Hangouts conversation": {source: "google", member: "Takeout/Hangouts/Hangouts.json", doc: repeated{
			`{"conversations":[{"conversation":{"conversation":{"id":{"id":"` + long + `"},"name":"` + long + `"}},"events":[{}`, `]}]}`, 400, same(",{}"),
		}},
		"nodes of a ChatGPT conversation": {source: "chatgpt", member: "conversations.json", doc: repeated{
			`[{"title":"` + long + `","conversation_id":"` + long + `","mapping":{"a":{}`, `}}]`, 400, func(i int) string { return fmt.Sprintf(`,"%d":{"message":{"content":"x"}}`, i) },
		}},
		"fields of a Discord account": {source: "discord", member: "account/user.json", doc: repeated{`{"a":1`, `}`, 500_000, func(i int) string { return fmt.Sprintf(`,"%d":1`, i) }}},
		"points of a path": {source: "google", member: "Takeout/Location History/Timeline.json", doc: repeated{
			`{"semanticSegments":[{"startTime":"` + long + `","timelinePath":[{}`, `]}]}`, 400, same(`,{"point":"1,1"}`),
		}},
		"files of a tweet": {source: "twitter", member: "data/tweets.js", doc: repeated{
			`window.YTD.tweets.part0 = [{"tweet":{"id_str":"` + long + `","full_text":"x","entities":{"media":[{}`, `]}}}]`, 400, same(`,{"media_url":"https://a.example/b.jpg"}`),
		}},
		"files of a direct message": {source: "twitter", member: "data/direct-messages.js", doc: repeated{
			`window.YTD.direct_messages.part0 = [{"dmConversation":{"conversationId":"1","messages":[{"messageCreate":{"id":"` + long + `","text":"x","mediaUrls":[""`, `]}}]}}]`, 400, same(`,"https://a.example/b.jpg"`),
		}},
		"attachments of a note": {source: "google", member: "Takeout/Keep" + strings.Repeat("d", 1000) + "/a.json", doc: repeated{
			`{"title":"x","createdTimestampUsec":1,"attachments":[{}`, `]}`, 100_000, same(`,{"filePath":"a"}`),
		}},
		"folders of bookmarks":       {source: "google", member: "Takeout/Chrome/Bookmarks.html", doc: repeated{"", `<DT><A HREF="https://a.example/">a</A>`, 60, same("<H3>" + long[1000:] + "</H3><DL>\n")}},
		"a text outside of a record": {source: "snapchat", member: "json/friends.json", doc: repeated{`{"a":"`, `"}`, 24 << 20, same("<")}, refused: true, maxMB: 150},
		"a name of an account":       {source: "discord", member: "account/user.json", doc: repeated{`{"a":"`, `"}`, 24 << 20, same("<")}, maxMB: 150},
		"files of a Discord message": {source: "discord", member: "messages/c1/messages.json", doc: repeated{
			`[{"ID":1,"Timestamp":"2024-01-01 00:00:00","Contents":"x","Attachments":"`, `"}]`, 8 << 20, same("a "),
		}, maxMB: 150},
		"lines of a status": {source: "mastodon", member: "outbox.json", doc: repeated{
			`{"orderedItems":[{"id":"https://a.example/1","type":"Create","object":{"id":"https://a.example/1","type":"Note","content":"&`, `"}}]}`, 1_800_000, same(`\nb\n\n`),
		}, maxMB: 320},
		"a long path": {source: "google", member: "Takeout/Location History/Timeline.json", doc: repeated{
			`{"semanticSegments":[{"startTime":"` + strings.Repeat("x", 500) + `","timelinePath":[{}`, `]}]}`, 400_000, same(`,{"point":"1,1"}`),
		}, maxMB: 150},
		"a time that is none": {source: "twitter", member: "data/direct-messages.js", doc: repeated{
			`window.YTD.direct_messages.part0 = [{"dmConversation":{"conversationId":"1","messages":[{"messageCreate":{"id":"1","text":"x","createdAt":"`, `"}}]}}]`, 16 << 10, same(long[:1<<10]),
		}, maxMB: 180},
		"lines of a comment": {source: "tiktok", member: "Activity/Comments.txt", doc: repeated{"Comment: x\n", "", 200, same(long[1:] + "\n")}, refused: true},
		"no UTF-8 in a review": {source: "google", member: "Takeout/Maps (your places)/Reviews.json", doc: repeated{
			`{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"date":"2024-01-01T00:00:00Z","location":{"name":"`, `"}}}]}`, 5 << 10, same(strings.Repeat("\xff", 1<<10)),
		}, maxMB: 160},
		"no UTF-8 in a message": {source: "chatgpt", member: "conversations.json", doc: repeated{
			`[{"conversation_id":"c","mapping":{"a":{"message":{"id":"a","author":{"role":"user"},"content":{"content_type":"text","parts":["`, `"]}}}}}]`, 5 << 10, same(strings.Repeat("\xff", 1<<10)),
		}, maxMB: 160},
		"no UTF-8, too long": {source: "chatgpt", member: "conversations.json", doc: repeated{
			`[{"conversation_id":"c","title":"`, `"}]`, 6 << 10, same(strings.Repeat("\xff", 1<<10)),
		}, refused: true},
		"the tweet replied to": {source: "twitter", member: "data/tweets.js", doc: repeated{
			`window.YTD.tweets.part0 = [{"tweet":{"id_str":"1","full_text":"x","in_reply_to_status_id_str":"`, `"}}]`, 16 << 10, same(long[:1<<10]),
		}, maxMB: 160},
		"reactions to a direct message": {source: "twitter", member: "data/direct-messages.js", doc: repeated{
			`window.YTD.direct_messages.part0 = [{"dmConversation":{"conversationId":"1","messages":[{"messageCreate":{"id":"1","text":"x","reactions":[{}` + strings.Repeat(",{}", 985_000) + `],"editHistory":["`, `"]}}]}}]`, 48, func(i int) string {
				if i%16 == 15 {
					return `","`
				}
				return long
			},
		}, maxMB: 600},
		"reactions to a message": {source: "instagram", member: "your_instagram_activity/messages/inbox/a_1/message_1.json", doc: repeated{
			`{"participants":[],"messages":[{"sender_name":"a","timestamp_ms":1,"content":"x","reactions":[{}`, `]}]}`, 985_000, same(",{}"),
		}, maxMB: 300},
		"fields of a post in a collection": {source: "instagram", member: "your_instagram_activity/saved/saved_collections.json", doc: repeated{
			`[{"title":"Collection","string_map_data":{"Name":{"value":"R"},"Creation Time":{"timestamp":1}}},{"string_map_data":{"A":{"value":"a","href":"h"}`, `}}]`, 110_000, func(i int) string {
				return fmt.Sprintf(`,"%s%6d":{"value":"v%d","href":"w%d","timestamp":%d}`, long[:500], i, i, i, i+1)
			},
		}, maxMB: 500},
		"a collection without a clear name": {source: "instagram", member: "your_instagram_activity/saved/saved_collections.json", doc: repeated{
			`[{"title":"C","string_map_data":{"":{}`, `}}]`, 4, func(i int) string {
				return fmt.Sprintf(`,"%d":{"value":"%s"}`, i, strings.Repeat("\x7f", 15<<20))
			},
		}, maxMB: 500},
		"posts of a labelled collection": {source: "instagram", member: "your_instagram_activity/saved/saved_collections.json", doc: repeated{
			`[{"x":1,"label_values":[{"label":"Name","value":"R"},{"title":"Media","dict":[{}`, `]}]}]`, 970_000, same(",{}"),
		}, maxMB: 400},
		"values of a purchase": {source: "google", member: "Takeout/Google Play Store/Purchase History.json", doc: repeated{
			`[{"purchaseHistory":{"purchaseTime":"2024-01-01T00:00:00Z","doc":{"title":"x"},"a":[{}`, `]}}]`, 990_000, same(",{}"),
		}, maxMB: 150},
		"a long value of a purchase": {source: "google", member: "Takeout/Google Play Store/Purchase History.json", doc: repeated{
			`[{"purchaseHistory":{"purchaseTime":"2024-01-01T00:00:00Z","doc":{"title":"x"},"a":"`, `"}}]`, 10 << 10, same(strings.Repeat("<", 1<<10)),
		}, maxMB: 150},
		"names in a purchase": {source: "google", member: "Takeout/Google Play Store/Purchase History.json", doc: repeated{
			`[{"purchaseHistory":{"purchaseTime":"2024-01-01T00:00:00Z","doc":{"title":"x"},"` + long + `":{"` + long + `":{"a":1`, `}}}}]`, 300_000, func(i int) string { return fmt.Sprintf(`,"%d":1`, i) },
		}, maxMB: 150},
		"small messages of Claude": {source: "claude", member: "conversations.json", doc: repeated{
			`[{"chat_messages":[{"text":"x"}`, `]}]`, 990_000, same(",{" + strings.Repeat(" ", 60) + "}"),
		}, maxMB: 450},
		"small nodes of ChatGPT": {source: "chatgpt", member: "conversations.json", doc: repeated{
			`[{"conversation_id":"` + strings.Repeat("x", 500) + `","mapping":{"a":{}`, `}}]`, 100_000, func(i int) string { return fmt.Sprintf(`,"%d":{"message":{"content":"x"}}`, i) },
		}, maxMB: 250},
		"a long name of a list": {source: "spotify", member: "MyData/Playlist1.json", doc: repeated{
			`{"playlists":[{"name":"` + strings.Repeat(long, 16) + `","items":[{}`, `]}]}`, 10, same(`,{}`),
		}, maxMB: 150},
		"levels of bookmarks": {source: "google", member: "Takeout/Chrome/Bookmarks.html", doc: repeated{"", `<DT><A HREF="https://a.example/">a</A>`, 2_000_000, same("<DL>\n")}},
		"heads of a chat":     {source: "whatsapp", member: "WhatsApp Chat with A.txt", doc: repeated{"", "", 200, same(strings.Repeat("\u200e", 330_000) + "04.05.22, 14:03 - a: b\n")}},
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
			// What is alive at any time, with a tenth of garbage.
			defer debug.SetGCPercent(debug.SetGCPercent(10))
			runtime.GC()
			sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
			metrics.Read(sample)
			before := sample[0].Value.Uint64() // the cases themselves
			stop, peaks := make(chan struct{}), make(chan uint64)
			go func() {
				peak := uint64(0)
				for {
					select {
					case <-stop:
						peaks <- peak
						return
					case <-time.After(time.Millisecond):
						metrics.Read(sample)
						peak = max(peak, sample[0].Value.Uint64())
					}
				}
			}()
			events := 0
			_, err = bundle.NewImporter(p).ImportParts(context.Background(), []bundle.Part{{
				Name: "export.zip", ReaderAt: bytes.NewReader(b.Bytes()), Size: int64(b.Len()),
			}}, func(domain.Event) error { events++; return nil })
			close(stop)
			peak := <-peaks
			peak -= min(before, peak)
			limit := uint64(maxHeap)
			if tc.maxMB > 0 {
				limit = tc.maxMB << 20
			}
			if (err != nil) != tc.refused || events == 0 && !tc.refused || peak > limit {
				t.Errorf("%d events, %v, %d MB alive from an archive of %d KB", events, err, peak>>20, b.Len()>>10)
			}
			t.Logf("%d events, %d MB alive", events, peak>>20)
		})
	}
}
