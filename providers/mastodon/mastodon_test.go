package mastodon

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/archivetest"
	"github.com/johnnycube/archivist/internal/bundle"
	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

const ada = "https://social.example/users/ada"

// stored are the media the last importFixture put into the blob store.
var stored map[string]bool

func importFixture(t testing.TB) ([]domain.Event, *domain.Coverage) {
	t.Helper()
	zipPath := filepath.Join(t.TempDir(), "archive.zip")
	if err := archivetest.ZipDir("testdata", zipPath); err != nil {
		t.Fatal(err)
	}
	var events []domain.Event
	stored = map[string]bool{}
	im := bundle.NewImporter(New())
	im.PutBlob = func(key, _ string, _ int64, r io.Reader) error {
		stored[key] = true
		_, err := io.Copy(io.Discard, r)
		return err
	}
	cov, err := im.ImportZip(context.Background(), zipPath, func(ev domain.Event) error {
		events = append(events, ev)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return events, cov
}

func byID(t *testing.T, events []domain.Event, id string) domain.Event {
	t.Helper()
	for _, ev := range events {
		if ev.ExternalID == id {
			return ev
		}
	}
	t.Fatalf("no event %q", id)
	return domain.Event{}
}

func TestImportMastodon(t *testing.T) {
	events, cov := importFixture(t)
	want := map[string]int{
		"mastodon.post":     4, // 101, 103 (unlisted, CW), 104 (followers), 106 (poll)
		"mastodon.reply":    2, // 102, 107
		"mastodon.direct":   1,
		"mastodon.boost":    1,
		"mastodon.like":     2,
		"mastodon.bookmark": 1,
		"mastodon.profile":  1,
		"mastodon.unknown":  1, // the Delete activity
	}
	if fmt.Sprint(cov.PerType) != fmt.Sprint(want) {
		t.Errorf("PerType = %v, want %v", cov.PerType, want)
	}
	// The four documents are mapped; the three images are media, not events,
	// stored under the keys the events carry.
	if cov.Mapped != 4 || cov.Generic != 0 || cov.MediaStored != 3 || cov.Duplicates != 0 {
		t.Errorf("mapped/generic/media/duplicates = %d/%d/%d/%d, want 4/0/3/0", cov.Mapped, cov.Generic, cov.MediaStored, cov.Duplicates)
	}
	keys := 0
	for _, ev := range events {
		for _, m := range ev.Media {
			keys++
			if !stored[m.BlobKey] {
				t.Errorf("%s names media %q, which was not stored (stored: %v)", ev.ExternalID, m.BlobKey, stored)
			}
		}
	}
	if keys != 3 {
		t.Errorf("%d media on the events, want 3", keys)
	}
	for _, ev := range events {
		if strings.Contains(ev.Title, "@context") {
			t.Errorf("the JSON-LD context became an event: %+v", ev)
		}
	}
}

func TestStatuses(t *testing.T) {
	events, _ := importFixture(t)

	post := byID(t, events, "status:"+ada+"/statuses/101")
	wantBody := "Hello fediverse! Reading https://example.org/a-long/article with @bob #caturday\n\nTea & biscuits\nafterwards."
	if post.Type != "mastodon.post" || post.Body != wantBody || post.Title != "Post" || post.Actor != "@ada@social.example" ||
		!post.OccurredAt.Equal(time.Date(2024, 3, 1, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("post = %+v\nbody %q", post, post.Body)
	}
	if len(post.Media) != 1 || post.Media[0].BlobKey != "media_attachments/files/111/222/333/original/cat.png" || post.Media[0].MIME != "image/png" || post.Media[0].URL != "" {
		t.Errorf("media = %+v", post.Media)
	}
	md := post.Metadata
	if md["visibility"] != "public" || md["url"] != "https://social.example/@ada/101" || md["language"] != "en" ||
		fmt.Sprint(md["hashtags"]) != "[caturday]" || fmt.Sprint(md["mentions"]) != "[@bob@other.example]" ||
		fmt.Sprint(md["links"]) != "[https://example.org/a-long/article]" || fmt.Sprint(md["media_descriptions"]) != "[A cat on a keyboard]" {
		t.Errorf("metadata = %v", md)
	}
	if post.ThreadExternalID != "tag:social.example,2024-03-01:objectId=101:objectType=Conversation" || post.ParentExternalID != "" || len(post.Targets) != 0 {
		t.Errorf("thread/parent/targets = %q %q %v", post.ThreadExternalID, post.ParentExternalID, post.Targets)
	}

	reply := byID(t, events, "status:"+ada+"/statuses/102")
	bobs := "https://other.example/users/bob/statuses/9001"
	if reply.Type != "mastodon.reply" || reply.Title != "Reply to a post on other.example" || reply.ParentExternalID != "status:"+bobs ||
		len(reply.Targets) != 1 || reply.Targets[0] != (domain.Target{Relation: domain.RelationRepliedTo, TargetSource: "mastodon", TargetExternalID: "status:" + bobs, TargetURL: bobs}) {
		t.Errorf("reply = %+v", reply)
	}
	// A reply to one's own post is threaded under it.
	own := byID(t, events, "status:"+ada+"/statuses/107")
	if own.ParentExternalID != post.ExternalID || own.ThreadExternalID != post.ThreadExternalID || own.Metadata["edited_at"] != "2024-03-08T15:05:00Z" {
		t.Errorf("reply to own post = %+v", own)
	}

	cw := byID(t, events, "status:"+ada+"/statuses/103")
	if cw.Title != "CW: Spoilers" || cw.Metadata["visibility"] != "unlisted" || cw.Metadata["sensitive"] != true || cw.Metadata["content_warning"] != "Spoilers" {
		t.Errorf("post with a warning = %+v", cw)
	}
	if got := byID(t, events, "status:"+ada+"/statuses/104"); got.Metadata["visibility"] != "private" || got.Type != "mastodon.post" || got.Metadata["sensitive"] != nil {
		t.Errorf("followers-only post = %+v", got)
	}
	dm := byID(t, events, "status:"+ada+"/statuses/105")
	if dm.Type != "mastodon.direct" || dm.Category != domain.CategoryMessage || dm.Title != "Direct message" || dm.Body != "@bob a private word." {
		t.Errorf("direct message = %+v", dm)
	}
	poll := byID(t, events, "status:"+ada+"/statuses/106")
	if poll.Title != "Poll" || poll.Body != "Tabs or spaces?\n\n• Tabs (3)\n• Spaces (4)" ||
		fmt.Sprint(poll.Metadata["poll"]) != "map[ends_at:2024-03-07T14:00:00Z multiple:false options:[map[name:Tabs votes:3] map[name:Spaces votes:4]] voters:7]" {
		t.Errorf("poll = %+v\nbody %q", poll, poll.Body)
	}
}

func TestBoostsLikesBookmarksProfile(t *testing.T) {
	events, _ := importFixture(t)

	boosted := "https://other.example/users/bob/statuses/9002"
	boost := byID(t, events, "boost:"+ada+"/statuses/108/activity")
	if boost.Type != "mastodon.boost" || boost.Title != "Boosted a post on other.example" || boost.Body != "" ||
		!boost.OccurredAt.Equal(time.Date(2024, 3, 9, 16, 0, 0, 0, time.UTC)) || boost.Metadata["visibility"] != "public" ||
		len(boost.Targets) != 1 || boost.Targets[0].Relation != domain.RelationShared || boost.Targets[0].TargetURL != boosted {
		t.Errorf("boost = %+v", boost)
	}

	like := byID(t, events, "like:https://third.example/users/eve/statuses/5")
	if like.Type != "mastodon.like" || like.Category != domain.CategoryReaction || !like.OccurredAt.IsZero() || like.Title != "Liked a post on third.example" ||
		like.Targets[0].Relation != domain.RelationLiked || like.Targets[0].TargetExternalID != "status:https://third.example/users/eve/statuses/5" {
		t.Errorf("like = %+v", like)
	}
	// The same status bookmarked is another event.
	mark := byID(t, events, "bookmark:https://third.example/users/eve/statuses/5")
	if mark.Type != "mastodon.bookmark" || mark.Category != domain.CategorySave || mark.Targets[0].Relation != domain.RelationSaved {
		t.Errorf("bookmark = %+v", mark)
	}

	profile := byID(t, events, "profile:"+ada)
	if profile.Title != "Mastodon profile · Ada L." || profile.Body != "Engines, analytical & otherwise." || profile.Actor != "@ada@social.example" ||
		!profile.OccurredAt.Equal(time.Date(2022, 11, 5, 0, 0, 0, 0, time.UTC)) ||
		fmt.Sprint(profile.Metadata["fields"]) != "[map[name:Web value:ada.example]]" || profile.Metadata["url"] != "https://social.example/@ada" {
		t.Errorf("profile = %+v", profile)
	}
	if len(profile.Media) != 2 || profile.Media[0].BlobKey != "avatar.png" || profile.Media[1].BlobKey != "header.png" {
		t.Errorf("profile media = %+v", profile.Media)
	}
	for _, v := range profile.Metadata {
		if strings.Contains(fmt.Sprint(v), "PUBLIC KEY") {
			t.Errorf("the key material is in the metadata: %v", v)
		}
	}

	var unknown *domain.Event
	for i := range events {
		if events[i].Type == "mastodon.unknown" {
			unknown = &events[i]
		}
	}
	if unknown == nil || unknown.Metadata["reason"] != `activity of type "Delete"` || unknown.Metadata["member"] != "outbox.json" {
		t.Errorf("unknown = %+v", unknown)
	}
}

// An import run twice gives the same ids: events are upserted on them.
func TestIDsAreStable(t *testing.T) {
	first, _ := importFixture(t)
	second, _ := importFixture(t)
	ids := func(evs []domain.Event) string {
		var out []string
		for _, ev := range evs {
			out = append(out, ev.ExternalID)
		}
		return strings.Join(out, "\n")
	}
	if ids(first) != ids(second) || len(first) != 13 {
		t.Errorf("ids differ between two imports, or %d events (want 13)", len(first))
	}
	seen := map[string]bool{}
	for _, ev := range first {
		if seen[ev.ExternalID] {
			t.Errorf("id used twice: %s", ev.ExternalID)
		}
		seen[ev.ExternalID] = true
	}
}

func TestNormalizeShapesOtherSoftwareWrites(t *testing.T) {
	p := New()
	one := func(kind, payload string) domain.Event {
		t.Helper()
		evs, err := p.Normalize(context.Background(), provider.RawRecord{Kind: kind, Payload: []byte(payload), Member: "export/outbox.json"})
		if err != nil || len(evs) != 1 {
			t.Fatalf("Normalize(%s) = %v, %v", payload, evs, err)
		}
		return evs[0]
	}
	// to as one string, the object's addressing missing, the reply target an
	// object, a remote attachment, a file beside a document in a folder.
	ev := one("activity", `{"type":"Create","published":"2024-01-02T03:04:05.678Z","to":"as:Public","object":{"id":"https://x.example/n/1","type":"Note","content":"plain text",
		"inReplyTo":{"id":"https://y.example/n/2"},"attachment":[{"type":"Document","url":"https://cdn.example/a.jpg","mediaType":"image/jpeg"},{"type":"Document","url":"media/b.png"},
		{"type":"Document","url":"javascript:alert(1)"},{"type":"Document","url":"../../etc/passwd"}]}}`)
	if ev.Type != "mastodon.reply" || ev.Body != "plain text" || ev.Metadata["visibility"] != "public" || ev.ParentExternalID != "status:https://y.example/n/2" ||
		!ev.OccurredAt.Equal(time.Date(2024, 1, 2, 3, 4, 5, 678000000, time.UTC)) || ev.ThreadExternalID != "status:https://x.example/n/1" {
		t.Errorf("event = %+v", ev)
	}
	want := []domain.Media{{URL: "https://cdn.example/a.jpg", MIME: "image/jpeg"}, {BlobKey: "export/media/b.png"}, {BlobKey: "export/etc/passwd"}}
	if fmt.Sprint(ev.Media) != fmt.Sprint(want) {
		t.Errorf("media = %+v, want %+v", ev.Media, want)
	}
	// One object where Mastodon writes a list, text only per language, a
	// date nobody can read, a file behind a bucket's name, a file type the
	// importer does not know as media.
	odd := one("activity", `{"type":"Create","actor":"https://x.example/users/a","published":"1 March 2024","to":["https://x.example/users/followers"],
		"object":{"id":"https://x.example/n/3","content":null,"contentMap":{"de":"<p>Hallo</p>","en":"<p>Hello</p>"},
		"attachment":{"type":"Document","url":"/bucket/media_attachments/files/1/original/song.flac","mediaType":"audio/flac"},
		"tag":{"type":"Hashtag","name":"#one"},"oneOf":{"name":"only","replies":{"totalItems":1}}}}`)
	if odd.Type != "mastodon.direct" || odd.Body != "Hallo\n\n• only (1)" || odd.Metadata["language"] != "de" || odd.Metadata["published"] != "1 March 2024" || !odd.OccurredAt.IsZero() ||
		fmt.Sprint(odd.Metadata["hashtags"]) != "[one]" || len(odd.Media) != 1 || odd.Media[0].BlobKey != "media_attachments/files/1/original/song.flac" {
		t.Errorf("event = %+v\nbody %q", odd, odd.Body)
	}
	// Text only in the second language, and more than one: none is lost.
	multi := one("activity", `{"type":"Create","actor":"https://x.example/users/a/","to":["https://x.example/users/a/followers"],
		"object":{"id":"https://x.example/n/4","content":"","contentMap":{"de":"","en":"<p>Hello</p>","fr":"<p>Salut</p>"},
		"oneOf":[{"name":""}],"anyOf":[{"name":"both","replies":{"totalItems":2}}]}}`)
	if multi.Body != "Hello\n\n• both (2)" || multi.Metadata["language"] != "en" || fmt.Sprint(multi.Metadata["other_languages"]) != "map[fr:Salut]" ||
		multi.Metadata["visibility"] != "private" || multi.Metadata["poll"].(map[string]any)["multiple"] != true {
		t.Errorf("event = %+v\nbody %q", multi, multi.Body)
	}
	// The same unreadable entry in two lists is two events.
	ua, ub := one("like", `42`), one("bookmark", `42`)
	if ua.Type != "mastodon.unknown" || ub.Type != "mastodon.unknown" || ua.ExternalID == ub.ExternalID {
		t.Errorf("ids %q and %q", ua.ExternalID, ub.ExternalID)
	}
	p2 := New()
	for member, want := range map[string]bool{
		"media_attachments/files/1/original/song.flac": true, "export/media_attachments/files/2/small/x.bin": true,
		"avatar.png": true, "export/header.webp": true, "outbox.json": false, "notes/avatar_history.txt": false,
		"avatar": true, "avatars.txt": false, "xmedia_attachments/a.png": false, "a/b/header.json": false,
	} {
		if got := p2.IsAttachment(member); got != want {
			t.Errorf("IsAttachment(%q) = %v, want %v", member, got, want)
		}
	}
	// A link that is no web address is not offered as one.
	like := one("like", `"javascript:alert(1)"`)
	if like.Type != "mastodon.like" || like.Targets[0].TargetURL != "" || like.Title != "Liked a post" {
		t.Errorf("like of a non-web URI = %+v", like)
	}
	for kind, payload := range map[string]string{
		"activity": `{"type":"Create","object":{"type":"Note","content":"no id"}}`,
		"like":     `{"no":"id"}`,
		"bookmark": `42`,
		"profile":  `[]`,
		"other":    `{}`,
	} {
		if got := one(kind, payload); got.Type != "mastodon.unknown" || got.ExternalID == "" {
			t.Errorf("%s %s = %+v; want mastodon.unknown", kind, payload, got)
		}
	}
}

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{
		"":                                "",
		"  no markup  ":                   "no markup",
		"<p>one</p><p>two</p>":            "one\n\ntwo",
		"<p>a<br>b<br/>c</p>":             "a\nb\nc",
		"<p>x &lt;script&gt; &amp; y</p>": "x <script> & y",
		"<p>a</p><script>alert(1)</script><style>p{}</style><p>b</p>":                "a\n\nb",
		"<ul><li>one</li><li>two</li></ul>":                                          "• one\n• two",
		"<p>a</p><script/><p>b</p>":                                                  "a\n\nb",
		"<p>a <style>b</p> c":                                                        "a b\n\n c",
		"<p>a</p><script>x</script><p>b <script>y":                                   "a\n\nb y",
		strings.Repeat("<script>x", 6):                                               "xxxxx<script>x",
		"if a<b then c":                                                              "if a<b then c",
		"<p>a</p><!-- x <p>b</p>":                                                    "a\n\n x\n\nb",
		"a<!-- gone -->b<!---->c":                                                    "abc",
		"broken heart </3 and the rest of my post":                                   "broken heart </3 and the rest of my post",
		"see <!important and the rest of my post":                                    "see <!important and the rest of my post",
		"php <?php echo 1; and the rest":                                             "php <?php echo 1; and the rest",
		"a <!DOCTYPE and the rest":                                                   "a <!DOCTYPE and the rest",
		"x </3 y > z":                                                                "x </3 y > z",
		"<!DOCTYPE html><?xml version=\"1.0\"?><p>a</p>":                             "a",
		"<div>a</div><div>b</div><h1>c</h1>d":                                        "a\n\nb\n\nc\n\nd",
		"<p>unclosed <b>bold":                                                        "unclosed bold",
		"<p>   </p><p>\n\n\nspaced   </p>":                                           "spaced",
		"<p>def f():<br />    a</p><p>    return a</p>":                              "def f():\n    a\n\n    return a",
		"<p>so:</p><pre><code>  x\n    y</code></pre>":                               "so:\n\n  x\n    y",
		"<ul><li><p>a</p></li><li>b</li></ul>c":                                      "• a\n\n• b\n\nc",
		"<table><tr><td>a</td><td>b</td></tr></table>":                               " a b",
		"see <https://example.com/X> or <joe@example.com>":                           "see <https://example.com/X> or <joe@example.com>",
		"hello <name>, set <type> and <value>":                                       "hello <name>, set <type> and <value>",
		"a List<String> and </String>":                                               "a List<String> and </String>",
		"<?php echo 1; ?> <!wow>":                                                    "<?php echo 1; ?> <!wow>",
		"<!-- a &lt;b&gt; c":                                                         " a <b> c",
		"<center><font>a</font> <strike>b</strike> <big>c</big> <tt>d</tt></center>": "a b c d",
	} {
		if got := plain(in); got != want {
			t.Errorf("plain(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVisibilityAndHandle(t *testing.T) {
	pub := "https://www.w3.org/ns/activitystreams#Public"
	fol := ada + "/followers"
	for want, tc := range map[string][2]refs{
		"public":   {{pub}, {fol}},
		"unlisted": {{fol}, {pub}},
		"private":  {{fol}, nil},
		"direct":   {{"https://other.example/users/bob"}, nil},
	} {
		if got := visibility(ada, tc[0], tc[1]); got != want {
			t.Errorf("visibility(%v, %v) = %q, want %q", tc[0], tc[1], got, want)
		}
	}
	if got := visibility(ada, nil, nil); got != "direct" {
		t.Errorf("visibility of nobody = %q; want the narrowest", got)
	}
	// Somebody called "followers" is a person, not the author's followers;
	// without an author the name of the collection has to do.
	named := refs{"https://other.example/users/followers"}
	if got := visibility(ada, named, nil); got != "direct" {
		t.Errorf("a post to the account named followers = %q, want direct", got)
	}
	if got := visibility("", refs{fol}, nil); got != "private" {
		t.Errorf("followers of an unknown author = %q, want private", got)
	}
	for in, want := range map[string]string{
		ada:                            "@ada@social.example",
		"https://social.example/@ada":  "@ada@social.example",
		"https://social.example/":      "",
		"https://social.example/a/b/c": "",
		"not a url":                    "",
		"":                             "",
	} {
		if got := handle(in); got != want {
			t.Errorf("handle(%q) = %q, want %q", in, got, want)
		}
	}
}

// Hostile markup costs a few passes, not one per element.
func TestPlainIsLinear(t *testing.T) {
	for _, in := range []string{strings.Repeat("<script>x", 1<<17), strings.Repeat("<p><b>", 1<<17), strings.Repeat("<", 1<<20), strings.Repeat("<style/>", 1<<17), strings.Repeat("<!--", 1<<18), strings.Repeat(`<a href="https://a.example/">x`, 1<<16)} {
		start := time.Now()
		_ = plain(in)
		_ = labelledLinks(in)
		if d := time.Since(start); d > 20*time.Second {
			t.Errorf("plain of %d bytes (%q…) took %s", len(in), in[:16], d)
		}
	}
}

// Accounts created since Mastodon 4.5 have an address with a number in it.
func TestNumericAccountAddress(t *testing.T) {
	const me = "https://social.example/ap/users/115"
	one := func(kind, payload string) domain.Event {
		t.Helper()
		evs, err := New().Normalize(context.Background(), provider.RawRecord{Kind: kind, Payload: []byte(payload), Member: "outbox.json"})
		if err != nil || len(evs) != 1 {
			t.Fatalf("Normalize = %v, %v", evs, err)
		}
		return evs[0]
	}
	status := func(url string) domain.Event {
		return one("activity", `{"type":"Create","actor":"`+me+`","to":["`+me+`/followers"],"object":{"id":"`+me+`/statuses/9","attributedTo":"`+me+`","url":"`+url+`","content":"x"}}`)
	}
	if ev := status("https://social.example/@ada/9"); ev.Actor != "@ada@social.example" || ev.Metadata["visibility"] != "private" || ev.Metadata["actor"] != nil {
		t.Errorf("status = %+v", ev)
	}
	// Another host's address, or one that names nobody, says nothing about the author.
	for _, u := range []string{"https://evil.example/@ada/9", "https://social.example/web/9", ""} {
		if ev := status(u); ev.Actor != "" || ev.Metadata["actor"] != me {
			t.Errorf("status at %q: actor %q, metadata %v", u, ev.Actor, ev.Metadata)
		}
	}
	if ev := one("activity", `{"id":"b","type":"Announce","actor":"`+me+`","object":"https://other.example/1"}`); ev.Actor != "" || ev.Metadata["actor"] != me {
		t.Errorf("boost = %+v", ev)
	}
	if ev := one("profile", `{"id":"`+me+`","preferredUsername":"ada"}`); ev.Actor != "@ada@social.example" {
		t.Errorf("profile = %+v", ev)
	}
}

// A running poll may hide its totals: that is not "0 votes".
func TestPollWithoutCounts(t *testing.T) {
	evs, err := New().Normalize(context.Background(), provider.RawRecord{Kind: "activity", Member: "outbox.json", Payload: []byte(`{"type":"Create","object":{"id":"https://x.example/1","name":"A title","oneOf":[
		{"name":"hidden","replies":{"totalItems":null}},{"name":"none","replies":{"totalItems":0}},{"name":"link","replies":"https://x.example/r"},{"name":"odd","replies":{"totalItems":"many"}},{"name":"bare"}],
		"attachment":[{"type":"Document","name":"a lost picture"},{"type":"Document","url":[{"type":"Link","href":"https://x.example/a.png"}]}]}}`)})
	if err != nil || len(evs) != 1 {
		t.Fatalf("Normalize = %v, %v", evs, err)
	}
	ev := evs[0]
	if ev.Body != "• hidden\n• none (0)\n• link\n• odd\n• bare" {
		t.Errorf("body = %q", ev.Body)
	}
	if got := fmt.Sprint(ev.Metadata["poll"].(map[string]any)["options"]); got != "[map[name:hidden] map[name:none votes:0] map[name:link] map[name:odd] map[name:bare]]" {
		t.Errorf("options = %s", got)
	}
	if fmt.Sprint(ev.Metadata["missing_media"]) != "[a lost picture]" || len(ev.Media) != 1 || ev.Media[0].URL != "https://x.example/a.png" || ev.Metadata["name"] != "A title" {
		t.Errorf("event = %+v", ev)
	}
}

// Nothing a text or a profile links to or lists is lost.
func TestLabelledLinksAndFields(t *testing.T) {
	for in, want := range map[string]string{
		`<p>Read <a href="https://example.org/x?a=1&amp;b=2">my article</a>, <a href="https://example.org/x?a=1&amp;b=2">again</a></p>`:                                                   "[https://example.org/x?a=1&b=2]",
		`<a href="https://example.org/a-long/article"><span class="invisible">https://</span><span class="ellipsis">example.org/a-lo</span><span class="invisible">ng/article</span></a>`: "[]",
		`<a href="https://x.example/@bob" class="u-url mention">@<span>bob</span></a> <a class="mention hashtag" href="https://x.example/tags/a" rel="tag">#<span>a</span></a>`:           "[]",
		`<a href="javascript:alert(1)">x</a><a href="/local">y</a><a>z</a>`:                                                                                                               "[]",
		`<a href="https://one.example/">one<a href="https://two.example/">two`:                                                                                                            "[https://one.example/ https://two.example/]",
	} {
		if got := fmt.Sprint(labelledLinks(in)); got != want {
			t.Errorf("labelledLinks(%s) = %s, want %s", in, got, want)
		}
	}
	one := func(kind, payload string) domain.Event {
		t.Helper()
		evs, err := New().Normalize(context.Background(), provider.RawRecord{Kind: kind, Payload: []byte(payload), Member: "outbox.json"})
		if err != nil || len(evs) != 1 {
			t.Fatalf("Normalize = %v, %v", evs, err)
		}
		return evs[0]
	}
	ev := one("activity", `{"type":"Create","object":{"id":"https://x.example/1","content":"<a href=\"https://a.example/\">a</a>",
		"attachment":["https://x.example/a.png",{"type":"Link","href":"https://b.example/"},{"type":"Link","href":"gemini://c.example/"}]}}`)
	if fmt.Sprint(ev.Metadata["links"]) != "[https://a.example/ https://b.example/]" || len(ev.Media) != 1 || ev.Media[0].URL != "https://x.example/a.png" ||
		fmt.Sprint(ev.Metadata["missing_media"]) != "[gemini://c.example/]" {
		t.Errorf("status = %+v", ev)
	}
	prof := one("profile", `{"id":"https://x.example/users/a","summary":"<a href=\"https://c.example/\">c</a>","attachment":[{"name":"Web","value":"one.example"},
		{"name":"Web","value":"<a href=\"https://two.example/\">two</a>"},{"name":"","value":"nameless"}]}`)
	if fmt.Sprint(prof.Metadata["fields"]) != "[map[name:Web value:one.example] map[name:Web value:two] map[name: value:nameless]]" ||
		fmt.Sprint(prof.Metadata["links"]) != "[https://c.example/ https://two.example/]" {
		t.Errorf("profile = %+v", prof)
	}
}

// A server's archive names the files after its storage, the posts after their
// address: what a post refers to is what was stored.
func TestMediaOfPrefixedStorage(t *testing.T) {
	const file = "media_attachments/files/1/original/a.png"
	for member, address := range map[string]string{
		file:                                     file,                       // the default layout
		"var/lib/mastodon/public-system/" + file: file,                       // PAPERCLIP_ROOT_PATH
		"myprefix/" + file:                       "/bucket/myprefix/" + file, // S3_KEY_PREFIX
		"srv/media_attachments/" + file:          file,
		"archive/" + file:                        file, // packed into a folder again
	} {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for name, body := range map[string]string{
			"outbox.json": `{"orderedItems":[{"type":"Create","object":{"id":"https://x.example/1","attachment":[{"type":"Document","url":"` + address + `"}]}}]}`,
			"actor.json":  "",
			member:        "png",
		} {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(w, body); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		var keys []string
		im := bundle.NewImporter(New())
		im.PutBlob = func(key, _ string, _ int64, r io.Reader) error {
			keys = append(keys, key)
			_, err := io.Copy(io.Discard, r)
			return err
		}
		var events []domain.Event
		_, err := im.ImportParts(context.Background(), []bundle.Part{{ReaderAt: bytes.NewReader(buf.Bytes()), Size: int64(buf.Len()), Name: "a.zip"}}, func(ev domain.Event) error {
			events = append(events, ev)
			return nil
		})
		if err != nil || len(events) != 1 || len(events[0].Media) != 1 || len(keys) != 1 || events[0].Media[0].BlobKey != keys[0] {
			t.Errorf("%s: stored %v, events %+v, %v", member, keys, events, err)
		}
	}
}

// What Mastodon 4.6 adds to the profile, and the voters of a poll.
func TestProfileOfMastodon46AndVoters(t *testing.T) {
	one := func(kind, payload string) domain.Event {
		t.Helper()
		evs, err := New().Normalize(context.Background(), provider.RawRecord{Kind: kind, Payload: []byte(payload), Member: "actor.json"})
		if err != nil || len(evs) != 1 {
			t.Fatalf("Normalize = %v, %v", evs, err)
		}
		return evs[0]
	}
	ev := one("profile", `{"id":"https://social.example.com/users/ada","webfinger":"ada@example.com","preferredUsername":"ada","movedTo":"https://new.example/users/ada","alsoKnownAs":["https://old.example/users/ada"],
		"icon":{"type":"Image","summary":"me on a boat","url":"avatar.png"},"image":{"type":"Image","url":"header.png"}}`)
	if ev.Actor != "@ada@example.com" || ev.Title != "Mastodon profile · @ada@example.com" || fmt.Sprintf("%q", ev.Metadata["media_descriptions"]) != `["me on a boat" ""]` ||
		ev.Metadata["moved_to"] != "https://new.example/users/ada" || fmt.Sprint(ev.Metadata["also_known_as"]) != "[https://old.example/users/ada]" {
		t.Errorf("profile = %+v", ev)
	}
	if ev := one("profile", `{"id":"https://social.example.com/users/ada","webfinger":"nonsense"}`); ev.Actor != "@ada@social.example.com" {
		t.Errorf("actor = %q", ev.Actor)
	}
	poll := one("activity", `{"type":"Create","object":{"id":"https://x.example/1","votersCount":3,"content":"<a href=\"https://b.example/\">b</a>",
		"anyOf":[{"name":"a","replies":{"totalItems":2}},{"name":"b","replies":{"totalItems":3}}],"attachment":[{"type":"Link","href":"https://b.example/"}]}}`)
	if poll.Metadata["poll"].(map[string]any)["voters"] != int64(3) || fmt.Sprint(poll.Metadata["links"]) != "[https://b.example/]" {
		t.Errorf("poll = %+v", poll.Metadata)
	}
	hidden := one("activity", `{"type":"Create","object":{"id":"https://x.example/2","votersCount":null,"oneOf":[{"name":"a"}]}}`)
	if v, ok := hidden.Metadata["poll"].(map[string]any)["voters"]; ok {
		t.Errorf("voters = %v, want none", v)
	}
}

// Of a text with too many lines the end is not read, and the event says so.
func TestPlainTextSaysThatItWasCut(t *testing.T) {
	if got, cut := plainText("<p>first</p>" + strings.Repeat("<br>", maxText+1) + "<p>second</p>"); !cut || got != "first…" {
		t.Errorf("%q, %v", got, cut)
	}
	if got, cut := plainText("<p>first</p>" + strings.Repeat("<br>", maxText/2) + "<p>second</p>"); cut || got != "first\n\nsecond" {
		t.Errorf("%q, %v", got, cut)
	}
}

// A long author costs nothing for each of many recipients.
func TestVisibilityOfManyRecipients(t *testing.T) {
	author, to := strings.Repeat("x", 1<<20), make(refs, 1000)
	if n := testing.AllocsPerRun(1, func() { _ = visibility(author, to, nil) }); n > 10 {
		t.Errorf("%v allocations", n)
	}
	if got := visibility(author, append(to, author+"/followers"), nil); got != "private" {
		t.Error(got)
	}
}
