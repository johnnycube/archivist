package bluesky

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/fxamacker/cbor/v2"

	"github.com/johnnycube/archivist/internal/bundle"
	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

const me, anna = "did:plc:me", "did:plc:anna"

type m = map[string]any

func encode(v any) []byte {
	b, err := cbor.CoreDetEncOptions().EncMode()
	if err != nil {
		panic(err)
	}
	out, err := b.Marshal(v)
	if err != nil {
		panic(err)
	}
	return out
}

func cidLink(d digest) cbor.Tag {
	return cbor.Tag{Number: 42, Content: append(append([]byte{0}, cidPrefix[:]...), d[:]...)}
}

func framed(parts ...[]byte) []byte {
	b := bytes.Join(parts, nil)
	return append(binary.AppendUvarint(nil, uint64(len(b))), b...)
}

func block(data []byte) []byte {
	d := sha256.Sum256(data)
	return framed(cidPrefix[:], d[:], data)
}

var carHeader = framed(encode(m{"version": 1, "roots": []any{}}))

// repo is a repository of the records by their paths; its parts can be put
// into any order.
type repo struct{ commit, nodes, records []byte }

func newRepo(records map[string]any) repo {
	var r repo
	paths := make([]string, 0, len(records))
	for p := range records {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	var entries []any
	last := ""
	for i, p := range paths {
		data := encode(records[p])
		r.records = append(r.records, block(data)...)
		shared := 0
		for shared < min(len(p), len(last)) && p[shared] == last[shared] {
			shared++
		}
		entries = append(entries, m{"p": shared, "k": []byte(p[shared:]), "v": cidLink(sha256.Sum256(data)), "t": nil})
		if last = p; i == len(paths)/2 { // two nodes
			r.nodes, entries, last = append(r.nodes, block(encode(m{"l": nil, "e": entries}))...), nil, ""
		}
	}
	root := encode(m{"l": nil, "e": append([]any{}, entries...)})
	r.nodes = append(r.nodes, block(root)...)
	r.commit = block(encode(m{"did": me, "version": 3, "rev": "3kabc", "prev": nil, "data": cidLink(sha256.Sum256(root)), "sig": []byte("signed")}))
	return r
}

func car(parts ...[]byte) []byte { return append(slices.Clone(carHeader), bytes.Join(parts, nil)...) }

func readRepo(t *testing.T, file []byte) []domain.Event {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, err := zw.Create("repo.car")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(file); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	var events []domain.Event
	im := bundle.NewImporter(New())
	_, err = im.ImportParts(context.Background(), []bundle.Part{{Name: "bluesky.zip", ReaderAt: bytes.NewReader(b.Bytes()), Size: int64(b.Len())}}, func(ev domain.Event) error {
		events = append(events, ev)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func strongRef(uri string, record any) m {
	return m{"uri": uri, "cid": digest(sha256.Sum256(encode(record))).String()}
}

func testRecords() map[string]any {
	at := func(minute int) string { return fmt.Sprintf("2024-03-04T09:%02d:00.123Z", minute) }
	first := m{
		"$type": typePost, "text": "Grüße aus der Küche #brot", "createdAt": at(1), "langs": []string{"de"},
		"facets": []m{
			{"index": m{"byteStart": 0, "byteEnd": 3}, "features": []m{{"$type": "app.bsky.richtext.facet#link", "uri": "https://example.org/a/long/address"}}},
			{"features": []m{{"$type": "app.bsky.richtext.facet#tag", "tag": "brot"}, {"$type": "app.bsky.richtext.facet#mention", "did": anna}}},
		},
		"embed": m{"$type": "app.bsky.embed.images", "images": []m{
			{"alt": "Ein Brot", "image": m{"$type": "blob", "ref": cidLink(digest{1}), "mimeType": "image/jpeg", "size": 1234}},
			{"alt": "", "image": m{}},
		}},
		"labels": m{"$type": "com.atproto.label.defs#selfLabels", "values": []m{{"val": "graphic-media"}}},
	}
	mine := strongRef("at://"+me+"/app.bsky.feed.post/3k1", first)
	other := strongRef("at://"+anna+"/app.bsky.feed.post/3k9", m{"x": 1})
	return map[string]any{
		"app.bsky.feed.post/3k1": first,
		"app.bsky.feed.post/3k2": m{"$type": typePost, "text": "and more", "createdAt": at(2), "reply": m{"root": mine, "parent": mine}},
		"app.bsky.feed.post/3k3": m{"$type": typePost, "text": "look", "createdAt": at(3), "embed": m{
			"$type":  "app.bsky.embed.recordWithMedia",
			"record": m{"$type": "app.bsky.embed.record", "record": other},
			"media":  m{"$type": "app.bsky.embed.external", "external": m{"uri": "https://example.org/", "title": "An example", "description": "of a page"}},
		}},
		"app.bsky.feed.post/3k4": m{"$type": typePost, "text": "", "createdAt": at(4), "embed": m{"$type": "app.bsky.embed.video", "video": m{"$type": "blob"}, "alt": "A cat"}},
		"app.bsky.feed.post/3k5": m{"$type": typePost, "text": "odd", "createdAt": "yesterday", "embed": m{"$type": "org.example.poll", "images": "none"}},
		"app.bsky.feed.post/3k6": m{
			"$type": typePost, "text": "old", "createdAt": at(16), "entities": []m{{"type": "link", "value": "https://example.org/old"}, {"type": "mention", "value": anna}, {"type": "hashtag", "value": "alt"}},
			"embed": m{"$type": "app.bsky.embed.gallery", "items": []m{{"alt": "A bread"}, {"alt": "A roll"}}},
		},
		"app.bsky.feed.post/3k7": m{"$type": typePost, "text": "new", "createdAt": at(17), "embed": m{
			"$type":  "app.bsky.embed.recordWithMedia",
			"record": m{"record": other}, "media": m{"$type": "app.bsky.embed.next", "x": 1},
		}},
		"app.bsky.feed.repost/3k1":         m{"$type": "app.bsky.feed.repost", "createdAt": at(5), "subject": other},
		"app.bsky.feed.like/3k1":           m{"$type": "app.bsky.feed.like", "createdAt": at(6), "subject": other},
		"app.bsky.feed.like/3k2":           m{"$type": "app.bsky.feed.like", "createdAt": at(7), "subject": strongRef("at://"+anna+"/app.bsky.feed.generator/cats", 1)},
		"app.bsky.graph.follow/3k1":        m{"$type": "app.bsky.graph.follow", "createdAt": at(8), "subject": anna},
		"app.bsky.graph.block/3k1":         m{"$type": "app.bsky.graph.block", "createdAt": at(9), "subject": "did:web:spam.example"},
		"app.bsky.graph.list/3k1":          m{"$type": typeList, "createdAt": at(10), "name": "Bakers", "purpose": "app.bsky.graph.defs#curatelist", "description": "Bread"},
		"app.bsky.graph.listitem/3k1":      m{"$type": "app.bsky.graph.listitem", "createdAt": at(11), "subject": anna, "list": "at://" + me + "/app.bsky.graph.list/3k1"},
		"app.bsky.graph.listblock/3k1":     m{"$type": "app.bsky.graph.listblock", "createdAt": at(12), "subject": "at://" + anna + "/app.bsky.graph.list/3k7"},
		"app.bsky.actor.profile/self":      m{"$type": typeProfile, "createdAt": at(13), "displayName": "Jane", "description": "Bakes."},
		"app.bsky.feed.threadgate/3k1":     m{"$type": "app.bsky.feed.threadgate", "createdAt": at(14), "post": "at://" + me + "/app.bsky.feed.post/3k1", "n": -1, "b": []byte{1}, "l": cidLink(digest{2})},
		"app.bsky.feed.like/without":       m{"$type": "app.bsky.feed.like", "createdAt": at(15)},
		"org.example.recipe/without-type":  m{"name": "Bread"},
		"org.example.recipe/not-an-object": []any{1, "two"},
	}
}

// summary is an event in one line, without its id.
func summary(ev domain.Event) string {
	at := "undated"
	if !ev.OccurredAt.IsZero() {
		at = ev.OccurredAt.Format("15:04")
	}
	s := fmt.Sprintf("%s|%s|%s|%s", strings.TrimPrefix(ev.Type, "bluesky."), at, ev.Title, ev.Body)
	for _, t := range ev.Targets {
		s += fmt.Sprintf("|%s %s", t.Relation, t.TargetURL)
	}
	delete(ev.Metadata, "preview")
	return s + "|" + fmt.Sprint(ev.Metadata)
}

func TestRepository(t *testing.T) {
	const bsky = "https://bsky.app/profile/"
	want := []string{
		"post|09:01|Post|Grüße aus der Küche #brot|map[content_warnings:[graphic-media] hashtags:[brot] images:2 languages:[de] links:[https://example.org/a/long/address] media_descriptions:[Ein Brot] mentions:[did:plc:anna] url:" + bsky + "did:plc:me/post/3k1]",
		"reply|09:02|Reply to a post|and more|replied_to " + bsky + "did:plc:me/post/3k1|map[url:" + bsky + "did:plc:me/post/3k2]",
		"post|09:03|Post|look|shared " + bsky + "did:plc:anna/post/3k9|map[link_description:of a page link_title:An example links:[https://example.org/] quoted:" + bsky + "did:plc:anna/post/3k9 url:" + bsky + "did:plc:me/post/3k3]",
		"post|09:04|Post||map[media_descriptions:[A cat] url:" + bsky + "did:plc:me/post/3k4 videos:1]",
		"post|undated|Post|odd|map[created_at:yesterday embed:{\"$type\":\"org.example.poll\",\"images\":\"none\"} url:" + bsky + "did:plc:me/post/3k5]",
		"post|09:16|Post|old|map[hashtags:[alt] images:2 links:[https://example.org/old] media_descriptions:[A bread A roll] mentions:[did:plc:anna] url:" + bsky + "did:plc:me/post/3k6]",
		"post|09:17|Post|new|shared " + bsky + "did:plc:anna/post/3k9|map[embed:{\"$type\":\"app.bsky.embed.recordWithMedia\",\"media\":{\"$type\":\"app.bsky.embed.next\",\"x\":1},\"record\":{\"record\":{\"cid\":\"bafyreibjk2zm52hfizr454i2vrctndr2q2oimlwxu36s3or2icabptr6by\",\"uri\":\"at://did:plc:anna/app.bsky.feed.post/3k9\"}}} quoted:" + bsky + "did:plc:anna/post/3k9 url:" + bsky + "did:plc:me/post/3k7]",
		"repost|09:05|Reposted a post||shared " + bsky + "did:plc:anna/post/3k9|map[]",
		"like|09:06|Liked a post||liked " + bsky + "did:plc:anna/post/3k9|map[]",
		"like|09:07|Liked a feed||liked " + bsky + "did:plc:anna/feed/cats|map[]",
		"follow|09:08|Followed did:plc:anna||followed " + bsky + "did:plc:anna|map[]",
		"block|09:09|Blocked did:web:spam.example||map[account:did:web:spam.example url:" + bsky + "did:web:spam.example]",
		"list|09:10|Created the list Bakers|Bread|map[purpose:curatelist url:" + bsky + "did:plc:me/lists/3k1]",
		"list|09:11|Added did:plc:anna to a list||map[account:did:plc:anna list:" + bsky + "did:plc:me/lists/3k1]",
		"list|09:12|Blocked the accounts of a list||map[list:" + bsky + "did:plc:anna/lists/3k7]",
		"profile|09:13|Bluesky profile · Jane|Bakes.|map[did:did:plc:me display_name:Jane url:" + bsky + "did:plc:me]",
		"unknown|09:14|Unrecognized Bluesky record||map[bytes:228 member:repo.car reason:a record of type \"app.bsky.feed.threadgate\"]",
		"unknown|09:15|Unrecognized Bluesky record||map[bytes:69 member:repo.car reason:a record of type \"app.bsky.feed.like\"]",
		"unknown|undated|Unrecognized Bluesky record||map[bytes:16 member:repo.car reason:a record of type \"\"]",
		"unknown|undated|Unrecognized Bluesky record||map[bytes:9 member:repo.car reason:not a record of the kind it is said to be]",
	}
	slices.Sort(want)
	r := newRepo(testRecords())
	var ids []string
	for name, file := range map[string][]byte{
		"index first":            car(r.commit, r.nodes, r.records),
		"records first":          car(r.records, r.nodes, r.commit),
		"commit last":            car(r.nodes, r.records, r.commit),
		"each block twice":       car(r.commit, r.records, r.records, r.nodes, r.nodes, r.records),
		"records again":          car(r.commit, r.nodes, r.records, r.records),
		"records at both ends":   car(r.commit, r.records, r.nodes, r.records),
		"index after the record": car(r.commit, r.records, r.nodes),
	} {
		t.Run(name, func(t *testing.T) {
			var got, gotIDs []string
			for _, ev := range readRepo(t, file) {
				got, gotIDs = append(got, summary(ev)), append(gotIDs, ev.ExternalID)
			}
			slices.Sort(got)
			slices.Sort(gotIDs)
			if !slices.Equal(got, want) {
				t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			if ids == nil {
				ids = gotIDs
			}
			if !slices.Equal(ids, gotIDs) || len(slices.Compact(gotIDs)) != len(want) {
				t.Errorf("ids differ with the order, or are not unique: %q", gotIDs)
			}
		})
	}
}

// The profile and the lists are the same ones in every export: when they were
// edited, and however much there is before the commit.
func TestIDsOfWhatChanges(t *testing.T) {
	records := testRecords()
	ids := func(file []byte) (out []string) {
		err := carExtractor{}.Extract("repo.car", bytes.NewReader(file), func(raw provider.RawRecord) error {
			evs, err := New().Normalize(context.Background(), raw)
			for _, ev := range evs {
				if ev.Type == "bluesky.profile" || strings.HasPrefix(ev.Title, "Created the list") {
					out = append(out, ev.ExternalID)
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(out)
		return out
	}
	r := newRepo(records)
	before := ids(car(r.commit, r.nodes, r.records))
	for _, key := range []string{"app.bsky.graph.list/3k1", "app.bsky.actor.profile/self"} {
		records[key].(m)["description"] = "edited"
	}
	r = newRepo(records)
	var posts []byte
	for i := range 70 {
		posts = append(posts, block(encode(m{"$type": typePost, "text": strings.Repeat("x", 1<<20), "a": i}))...)
	}
	for i := range 5000 { // and of the small ones that fill what is left
		posts = append(posts, block(encode(m{"$type": typePost, "a": i}))...)
	}
	after := ids(car(posts, r.records, r.nodes, r.commit))
	if want := []string{"list:did:plc:me/app.bsky.graph.list/3k1", "profile:did:plc:me"}; !slices.Equal(before, want) || !slices.Equal(after, want) {
		t.Errorf("ids = %q, then %q", before, after)
	}
}

func TestReplyBelongsToTheThread(t *testing.T) {
	r := newRepo(testRecords())
	var root, reply domain.Event
	for _, ev := range readRepo(t, car(r.commit, r.nodes, r.records)) {
		switch {
		case ev.Type == "bluesky.reply":
			reply = ev
		case ev.OccurredAt.Minute() == 1 && ev.Type == "bluesky.post":
			root = ev
		}
	}
	if root.ExternalID == "" || reply.ParentExternalID != root.ExternalID || reply.ThreadExternalID != root.ThreadExternalID || reply.Targets[0].TargetExternalID != root.ExternalID {
		t.Errorf("root %q in %q, reply to %q in %q", root.ExternalID, root.ThreadExternalID, reply.ParentExternalID, reply.ThreadExternalID)
	}
}

// What is damaged is said to be, and what follows it is read.
func TestDamagedRepository(t *testing.T) {
	post := encode(m{"$type": typePost, "text": "hi", "createdAt": "2024-03-04T09:00:00Z"})
	d := sha256.Sum256(post)
	good := block(post)
	for name, tc := range map[string]struct {
		file []byte
		want []string // the reasons, "" for the post
	}{
		"nothing":            {nil, nil},
		"no blocks":          {car(), nil},
		"no CAR":             {[]byte("\x02PK\x03\x04 something else"), []string{"not a CAR file of version 1"}},
		"version 2":          {framed(encode(m{"version": 2})), []string{"not a CAR file of version 1"}},
		"another hash":       {car(framed(cidPrefix[:], make([]byte, 32), post), good), []string{"the block does not have the hash", ""}},
		"a changed copy":     {car(framed(cidPrefix[:], d[:], post[1:]), good), []string{"the block does not have the hash", ""}},
		"a picture":          {car(framed([]byte{1, 0x55, 0x12, 0x20}, d[:], []byte("JPEG")), good), []string{"a block of 4 bytes that is no record", ""}},
		"no CID":             {car(framed([]byte("x")), good), []string{"a block of 1 bytes that is no record", ""}},
		"empty block":        {car(good, []byte{0}, good), []string{"", "the rest of the file"}},
		"no blocks at all":   {car(good, bytes.Repeat([]byte{1, 0}, 5000)), []string{"", "a block of 1 bytes that is no record", "the rest of the file"}},
		"no CBOR":            {car(block([]byte{0xff}), good), []string{"not readable", ""}},
		"too long":           {car(block(encode(strings.Repeat("x", maxBlock))), good), []string{"a block of 2097193 bytes", ""}},
		"too deep":           {car(block(append(bytes.Repeat([]byte{0x81}, 5000), 0)), good), []string{"not readable", ""}},
		"a broken index":     {car(block(encode(m{"e": []any{m{"p": 7, "k": []byte("x")}}})), good), []string{"a part of the index is damaged", ""}},
		"no more lengths":    {car(good, bytes.Repeat([]byte{0xff}, 20)), []string{"", "the rest of the file"}},
		"too many values":    {car(block(append([]byte{0x9a, 0, 4, 0, 0}, make([]byte, 1<<18)...)), good), []string{"a block of more than", ""}},
		"a big number":       {car(block(encode(m{"$type": "x", "n": cbor.Tag{Number: 2, Content: []byte{1, 2}}})), good), []string{"not readable", ""}},
		"an entry of none":   {car(block(encode(m{"e": []any{m{"p": 0, "k": []byte("x"), "v": 1}}})), good), []string{"a part of the index is damaged", ""}},
		"no number":          {car(block([]byte{0xf9, 0x7e, 0x00}), good), []string{"not readable", ""}},
		"text that is none":  {car(block([]byte{0x61, 0xff}), good), []string{"not readable", ""}},
		"a date out of time": {car(block(encode(cbor.Tag{Number: 1, Content: uint64(1 << 60)})), good), []string{"", ""}},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, ev := range readRepo(t, tc.file) {
				reason, _ := ev.Metadata["reason"].(string)
				got = append(got, reason)
			}
			slices.Sort(got)
			want := slices.Sorted(slices.Values(tc.want))
			if len(got) != len(want) {
				t.Fatalf("got %q, want %q", got, want)
			}
			for i := range want {
				if want[i] != "" && !strings.HasPrefix(got[i], want[i]) {
					t.Errorf("got %q, want %q", got, want)
				}
			}
		})
	}
}

// A file that ends early, or cannot be read, fails the import.
func TestRepositoryReadErrorIsReported(t *testing.T) {
	r := newRepo(testRecords())
	file := car(r.commit, r.nodes, r.records)
	broken := errors.New("checksum")
	discard := func(provider.RawRecord) error { return nil }
	for _, at := range []int{0, 1, len(carHeader), len(carHeader) + 1, len(carHeader) + 50, len(file)} {
		err := carExtractor{}.Extract("repo.car", io.MultiReader(bytes.NewReader(file[:at]), iotest.ErrReader(broken)), discard)
		if !errors.Is(err, broken) {
			t.Errorf("after %d bytes: %v; want the error", at, err)
		}
	}
	// Whatever is wrong with an event, it is not the end of the file.
	if err := (carExtractor{}).Extract("repo.car", bytes.NewReader(file), func(provider.RawRecord) error { return io.EOF }); !errors.Is(err, io.EOF) {
		t.Errorf("an event that is not taken: %v", err)
	}
	if err := (carExtractor{}).Extract("repo.car", bytes.NewReader(file[:len(file)-1]), discard); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("a file cut short: %v", err)
	}
}

// What waits for its path is bounded, and still all of it is imported.
func TestRepositoryHoldsABoundedAmount(t *testing.T) {
	tiny := func(i int) []byte { return block(encode(m{"$type": typePost, "a": i})) }
	// A node of 2,700 paths of a thousand bytes, which share all but the end.
	node := func(i int) []byte {
		entries := []any{}
		for j := range 2700 {
			d := sha256.Sum256(fmt.Appendf(nil, "%d %d", i, j))
			p, k := 1000, ""
			if j == 0 {
				p, k = 0, typePost+"/"+strings.Repeat("x", 1000-len(typePost)-1)
			}
			entries = append(entries, m{"p": p, "k": []byte(k), "v": cidLink(d)})
		}
		return block(encode(m{"e": entries}))
	}
	for name, tc := range map[string]struct {
		blocks int
		block  func(i int) []byte
	}{
		"long posts": {200, func(i int) []byte {
			return block(encode(m{"$type": typePost, "text": strings.Repeat("x", 1<<20), "createdAt": fmt.Sprint(i)}))
		}},
		"tiny posts": {400_000, tiny},
		"long paths": {100, node},
	} {
		t.Run(name, func(t *testing.T) {
			pr, pw := io.Pipe()
			go func() {
				_, _ = pw.Write(carHeader)
				for i := range tc.blocks {
					_, _ = pw.Write(tc.block(i))
				}
				_, _ = pw.Write(tc.block(0)[:3]) // the file ends in a block: nothing is handed on before
				_ = pw.Close()
			}()
			n, peak := 0, uint64(0)
			measure := func() {
				runtime.GC()
				var s runtime.MemStats
				runtime.ReadMemStats(&s)
				peak = max(peak, s.HeapAlloc)
			}
			err := carExtractor{}.Extract("repo.car", eofHook{pr, measure}, func(raw provider.RawRecord) error {
				if bytes.Contains(raw.Payload, []byte(`"reason"`)) {
					t.Errorf("not read: %.200s", raw.Payload)
				}
				n++
				return nil
			})
			if !errors.Is(err, io.ErrUnexpectedEOF) || peak == 0 || peak > maxHeld*3/2 {
				t.Errorf("%d records, %v, %d MB held", n, err, peak>>20)
			}
			t.Logf("%d records handed on, %d MB held", n, peak>>20)
		})
	}
}

// eofHook calls atEOF when its reader is at its end.
type eofHook struct {
	r     io.Reader
	atEOF func()
}

func (h eofHook) Read(p []byte) (int, error) {
	n, err := h.r.Read(p)
	if errors.Is(err, io.EOF) {
		h.atEOF()
	}
	return n, err
}

// Every record repeats the account, so its name is no longer than the
// protocol allows.
func TestAccountName(t *testing.T) {
	for did, want := range map[string]string{
		"did:plc:abc234": "did:plc:abc234", "did:web:example.org": "did:web:example.org",
		"did:web:" + strings.Repeat("a", maxDID): "", "\x00": "", "https://a.example": "", "did:plc:": "",
	} {
		c := carReader{emitRaw: func(provider.RawRecord) error { return nil }}
		commit := encode(m{"did": did, "sig": []byte("s")})
		d := sha256.Sum256(commit)
		if err := c.take(slices.Concat(cidPrefix[:], d[:], commit), 0); err != nil || c.did != want {
			t.Errorf("%.40q: account %.40q, %v", did, c.did, err)
		}
	}
}

// Whatever claims the CID of a record does not take its place, and no two
// reports are one.
func TestDamagedBlocksKeepTheirOwnIDs(t *testing.T) {
	rec := encode(m{"$type": "app.bsky.feed.threadgate", "post": "a"})
	d := sha256.Sum256(rec)
	node := func(k string) []byte { return block(encode(m{"e": []any{m{"p": 7, "k": []byte(k)}}})) }
	evs := readRepo(t, car(block(rec), framed(cidPrefix[:], d[:], append(rec[:len(rec)-1:len(rec)-1], 'b')),
		framed(cidPrefix[:], d[:], append(rec[:len(rec)-1:len(rec)-1], 'c')), node("a"), node("b")))
	ids := map[string]bool{}
	for _, ev := range evs {
		ids[ev.ExternalID] = true
	}
	if len(ids) != 5 || !ids["unknown:"+digest(d).String()] {
		t.Errorf("ids = %v", ids)
	}
}

func TestHostileRepository(t *testing.T) {
	entry := func(p, n int) m { return m{"p": p, "k": bytes.Repeat([]byte("x"), n), "v": cidLink(digest{1})} }
	entries := func(e m) []any { return slices.Repeat([]any{e}, 3000) }
	for name, tc := range map[string]struct {
		data []byte
		want string // the type of the event, or the reason why there is none
	}{
		"arrays":       {append([]byte{0x99, 0x4e, 0x20}, bytes.Repeat([]byte{0x80}, 20_000)...), "not a record of the kind it is said to be"},
		"long shared":  {encode(m{"e": append([]any{entry(0, maxKey-1)}, entries(entry(maxKey-1, 0))...)}), ""},
		"long key":     {encode(m{"e": []any{entry(0, 1_000_000)}}), "a part of the index is damaged"},
		"shared, huge": {encode(m{"e": []any{m{"p": uint64(1<<64 - 1), "k": []byte("abc"), "v": nil}}}), "a part of the index is damaged"},
		"empty maps":   {encode(m{"$type": typePost, "a": slices.Repeat([]any{m{"": []any{}}}, 150_000)}), "a block of more than 25000 values"},
		"maps":         {encode(m{"$type": typePost, "a": slices.Repeat([]any{m{"": []any{}}}, 8000)}), "bluesky.post"},
		"facets":       {encode(m{"$type": typePost, "facets": slices.Repeat([]any{m{"features": []m{{"tag": "a"}}}}, 4000)}), "bluesky.post"},
		"control text": {encode(m{"$type": typePost, "text": strings.Repeat("\x00", maxBlock-1000)}), "bluesky.post"},
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			got := ""
			for _, ev := range readRepo(t, car(block(tc.data))) {
				if reason, isUnknown := ev.Metadata["reason"].(string); isUnknown {
					got += reason
				} else {
					got += ev.Type
				}
			}
			if took := time.Since(start); got != tc.want || took > 20*time.Second {
				t.Errorf("%q in %v, want %q", got, took, tc.want)
			}
		})
	}
}

// Records that come to wait again and again cost no more than others.
func TestRecordsThatWaitOften(t *testing.T) {
	post := func(i int) ([]byte, []byte) {
		data := encode(m{"$type": typePost, "a": i})
		return block(data), block(encode(m{"e": []any{m{"p": 0, "k": fmt.Appendf(nil, "%s/%d", typePost, i), "v": cidLink(sha256.Sum256(data))}}}))
	}
	const posts = 60_000
	file := [][]byte{block(encode(m{"did": "did:plc:me", "sig": []byte("s")}))}
	for i := range posts {
		b, _ := post(i)
		file = append(file, b)
	}
	again := func(i, times int) {
		b, node := post(i)
		for range times {
			file = append(file, b, node)
		}
	}
	again(posts, posts)
	last, _ := post(posts)
	file = append(file, last)
	again(posts+1, 40_000)
	n, start := 0, time.Now()
	err := carExtractor{}.Extract("repo.car", bytes.NewReader(car(file...)), func(provider.RawRecord) error { n++; return nil })
	if took := time.Since(start); err != nil || n != posts+posts+1+40_000 || took > 25*time.Second {
		t.Errorf("%d records, %v, in %v", n, err, took)
	}
}

// What is no longer held does not add up in the order of what is.
func TestOrderOfWhatWaits(t *testing.T) {
	w := newWaitingRoom(maxHeld)
	for i := range 100_000 {
		d := digest{byte(i % 7)}
		w.hold(d, record{})
		w.release(d)
	}
	if len(w.order) > 2000 {
		t.Errorf("%d turns of %d records", len(w.order), len(w.held))
	}
}

// Two accounts in one archive can have the same profile, to the byte.
func TestSameProfileOfTwoAccounts(t *testing.T) {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, did := range []string{"did:plc:a", "did:plc:b"} {
		profile := encode(m{"$type": typeProfile})
		w, err := zw.Create(did[8:] + ".car")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(car(
			block(encode(m{"did": did, "sig": []byte("s")})),
			block(encode(m{"e": []any{m{"p": 0, "k": []byte(typeProfile + "/self"), "v": cidLink(sha256.Sum256(profile))}}})),
			block(profile),
		))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	var ids []string
	_, err := bundle.NewImporter(New()).ImportParts(context.Background(), []bundle.Part{{Name: "a.zip", ReaderAt: bytes.NewReader(b.Bytes()), Size: int64(b.Len())}},
		func(ev domain.Event) error { ids = append(ids, ev.ExternalID); return nil })
	if want := []string{"profile:did:plc:a", "profile:did:plc:b"}; err != nil || !slices.Equal(ids, want) {
		t.Errorf("%q, %v", ids, err)
	}
}

func FuzzExtract(f *testing.F) {
	r := newRepo(testRecords())
	f.Add(car(r.commit, r.nodes, r.records))
	f.Add(car(r.records, r.nodes, r.commit))
	f.Add(carHeader)
	// The data of blocks alone: a change to a file nearly always breaks a hash.
	for _, rec := range testRecords() {
		f.Add(encode(rec))
	}
	declared := map[string]domain.Category{}
	for _, d := range New().Descriptor().EventTypes {
		declared[d.Type] = d.Category
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, file := range [][]byte{data, car(block(data))} {
			_ = carExtractor{}.Extract("repo.car", bytes.NewReader(file), func(raw provider.RawRecord) error {
				evs, err := New().Normalize(context.Background(), raw)
				if err != nil || len(evs) != 1 || evs[0].ExternalID == "" || evs[0].Category != declared[evs[0].Type] {
					t.Errorf("%+v, %v", evs, err)
				}
				return nil
			})
		}
	})
}

func TestPlainNamesPictures(t *testing.T) {
	picture := append([]byte{0, 1, 0x55, 0x12, 0x20}, make([]byte, 32)...)
	if got := fmt.Sprint(plain(cbor.Tag{Number: 42, Content: picture})); got != "map[$link:bafkreiaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa]" {
		t.Error(got)
	}
	if got := fmt.Sprint(plain(cbor.Tag{Number: 42, Content: "x"})); got != "map[$tag:42 value:x]" {
		t.Error(got)
	}
}

func TestMatch(t *testing.T) {
	for member, want := range map[string]bool{"repo.car": true, "a/Repo.CAR": true, "__MACOSX/._repo.car": false, "chat.jsonl": false} {
		if got := (carExtractor{}).Match(member); got != want {
			t.Errorf("%s: %v", member, got)
		}
	}
}
