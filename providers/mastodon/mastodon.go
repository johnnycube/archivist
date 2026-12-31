// Package mastodon ingests a Mastodon archive (Preferences → Import and export
// → Data export → Request your archive): a ZIP that the server's BackupService
// writes with four ActivityPub documents and the account's own media.
//
//   - outbox.json is an OrderedCollection whose orderedItems are the account's
//     statuses as activities: Create with a Note (or a Question for a poll) as
//     its object, Announce with the boosted status' URI as its object. A
//     Note's attachment urls are paths into the archive
//     (media_attachments/files/…); a preview card is an attachment of type
//     Link.
//   - likes.json and bookmarks.json are OrderedCollections of status URIs,
//     without dates.
//   - actor.json is the account as an ActivityPub actor; its icon and image
//     point at avatar.* and header.* in the archive.
//
// Mastodon writes a ZIP since 4.2; older servers wrote a .tar.gz with the same
// files, which has to be repacked as a ZIP. Follows, lists, blocks and mutes
// are separate CSV downloads and not part of the archive. Verified against a
// synthetic fixture built from BackupService and the ActivityPub serializers,
// not against a real archive.
package mastodon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/johnnycube/archivist/internal/bundle"
	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

const sourceID = "mastodon"

// Provider implements provider.BundleProvider for Mastodon archives.
type Provider struct{}

// New returns the Mastodon provider.
func New() *Provider { return &Provider{} }

// Descriptor names the source and the event types it produces.
func (p *Provider) Descriptor() domain.Descriptor {
	return domain.Descriptor{
		ID:             sourceID,
		DisplayName:    "Mastodon",
		IngestionModes: []domain.Mode{domain.ModeBundle},
		EventTypes: []domain.TypeDef{
			{Type: "mastodon.post", Category: domain.CategoryContent, HasBody: true},
			{Type: "mastodon.reply", Category: domain.CategoryContent, HasBody: true, NeedsTarget: true},
			{Type: "mastodon.direct", Category: domain.CategoryMessage, HasBody: true},
			{Type: "mastodon.boost", Category: domain.CategoryContent, NeedsTarget: true},
			{Type: "mastodon.like", Category: domain.CategoryReaction, NeedsTarget: true},
			{Type: "mastodon.bookmark", Category: domain.CategorySave, NeedsTarget: true},
			{Type: "mastodon.profile", Category: domain.CategoryProfile, HasBody: true},
			{Type: "mastodon.unknown", Category: domain.CategoryOther},
		},
	}
}

// Capabilities says the source comes as an export bundle; nothing is fetched.
func (p *Provider) Capabilities() provider.Capabilities {
	return provider.Capabilities{SupportsBundle: true}
}

// Extractors are the archive's four documents; its other members are media.
func (p *Provider) Extractors() []provider.Extractor {
	return []provider.Extractor{
		collection{file: "outbox.json", kind: "activity"},
		collection{file: "likes.json", kind: "like"},
		collection{file: "bookmarks.json", kind: "bookmark"},
		actorExtractor{},
	}
}

// ---- extraction ----

// collection streams the orderedItems of one of the archive's collections.
type collection struct{ file, kind string }

func (c collection) Match(memberPath string) bool {
	return strings.EqualFold(path.Base(memberPath), c.file)
}

func (c collection) Extract(member string, r io.Reader, emit func(provider.RawRecord) error) error {
	report := bundle.ReportSkipped(member, emit)
	return bundle.StreamJSONArray(r, []string{"orderedItems"}, func(el json.RawMessage) error {
		// The same status liked and bookmarked is the same bytes twice: the
		// kind is part of what makes a record the same record.
		sum := sha256.Sum256(el)
		return emit(provider.RawRecord{Kind: c.kind, Payload: el, ContentHash: c.kind + ":" + hex.EncodeToString(sum[:])})
	}, func(sa bundle.SkippedArray) error {
		if sa.Key == "@context" { // JSON-LD vocabulary, not data
			return nil
		}
		return report(sa)
	})
}

type actorExtractor struct{}

func (actorExtractor) Match(memberPath string) bool {
	return strings.EqualFold(path.Base(memberPath), "actor.json")
}

// Extract reads the one actor object (bounded by the record limit) and hands
// it on as it is.
func (actorExtractor) Extract(_ string, r io.Reader, emit func(provider.RawRecord) error) error {
	var doc json.RawMessage
	if err := bundle.ReadJSON(r, &doc); errors.Is(err, io.EOF) {
		return nil // an empty file
	} else if err != nil {
		return err
	}
	return emit(provider.RawRecord{Kind: "profile", Payload: doc})
}

// ---- the archive's JSON ----

// ref is a reference to an object: its URI, or the object itself, of which
// the id (or a Link's href) is kept.
type ref string

func (r *ref) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*r = ref(s)
		return nil
	}
	var o struct {
		ID   string `json:"id"`
		Href string `json:"href"`
	}
	if json.Unmarshal(b, &o) == nil {
		*r = ref(firstNonEmpty(o.ID, o.Href))
	}
	return nil // anything else is no reference
}

// refs is one reference or a list of them (ActivityPub allows both).
type refs []string

func (rs *refs) UnmarshalJSON(b []byte) error {
	var list []ref
	if json.Unmarshal(b, &list) == nil {
		for _, r := range list {
			if r != "" {
				*rs = append(*rs, string(r))
			}
		}
		return nil
	}
	var one ref
	if err := one.UnmarshalJSON(b); err == nil && one != "" {
		*rs = refs{string(one)}
	}
	return nil
}

// text is a string that may be absent, null or — in a document that is not
// Mastodon's — something else, which counts as absent.
type text string

func (t *text) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = text(s)
	}
	return nil
}

// list is a list of objects, or the one object (or address) that stands for a
// list of one (ActivityPub allows both; Mastodon writes lists).
type list []json.RawMessage

func (l *list) UnmarshalJSON(b []byte) error {
	var many []json.RawMessage
	if json.Unmarshal(b, &many) == nil {
		*l = many
		return nil
	}
	if len(b) > 0 && (b[0] == '{' || b[0] == '"') {
		*l = list{append(json.RawMessage(nil), b...)}
	}
	return nil
}

// byLanguage is a contentMap: language → text. Anything else is none.
type byLanguage map[string]text

func (m *byLanguage) UnmarshalJSON(b []byte) error {
	var plainMap map[string]text
	if json.Unmarshal(b, &plainMap) == nil {
		*m = plainMap
	}
	return nil
}

type activity struct {
	ID        text            `json:"id"`
	Type      text            `json:"type"`
	Actor     ref             `json:"actor"`
	Published text            `json:"published"`
	To        refs            `json:"to"`
	CC        refs            `json:"cc"`
	Object    json.RawMessage `json:"object"`
}

type note struct {
	ID           text            `json:"id"`
	Type         text            `json:"type"`
	Name         text            `json:"name"`
	Summary      text            `json:"summary"`
	InReplyTo    ref             `json:"inReplyTo"`
	Published    text            `json:"published"`
	Updated      text            `json:"updated"`
	URL          ref             `json:"url"`
	AttributedTo ref             `json:"attributedTo"`
	To           refs            `json:"to"`
	CC           refs            `json:"cc"`
	Sensitive    json.RawMessage `json:"sensitive"`
	Conversation text            `json:"conversation"`
	Context      ref             `json:"context"`
	Content      text            `json:"content"`
	ContentMap   byLanguage      `json:"contentMap"`
	Attachment   list            `json:"attachment"`
	Tag          list            `json:"tag"`
	OneOf        list            `json:"oneOf"`
	AnyOf        list            `json:"anyOf"`
	EndTime      text            `json:"endTime"`
	Closed       text            `json:"closed"`
	Quote        ref             `json:"quote"`
	QuoteURI     ref             `json:"quoteUri"`
	VotersCount  json.RawMessage `json:"votersCount"`
}

type attachment struct {
	Type      text `json:"type"`
	MediaType text `json:"mediaType"`
	URL       refs `json:"url"`
	Href      text `json:"href"`
	Name      text `json:"name"`
	Summary   text `json:"summary"` // the description of an avatar or header
}

// address is where the attachment is: the first of its URLs.
func (a attachment) address() string {
	if len(a.URL) == 0 {
		return ""
	}
	return a.URL[0]
}

type tag struct {
	Type text `json:"type"`
	Href text `json:"href"`
	Name text `json:"name"`
}

type option struct {
	Name    text            `json:"name"`
	Replies json.RawMessage `json:"replies"`
}

// votes is the number of votes for the option, if the archive says it: it is
// null while a poll that hides its totals is running.
func (o option) votes() (n int64, known bool) {
	var replies struct {
		TotalItems json.Number `json:"totalItems"`
	}
	if json.Unmarshal(o.Replies, &replies) != nil {
		return 0, false
	}
	n, err := replies.TotalItems.Int64()
	return n, err == nil
}

type actor struct {
	ID                text       `json:"id"`
	Name              text       `json:"name"`
	PreferredUsername text       `json:"preferredUsername"`
	Webfinger         text       `json:"webfinger"`
	Summary           text       `json:"summary"`
	URL               ref        `json:"url"`
	Published         text       `json:"published"`
	Icon              attachment `json:"icon"`
	Image             attachment `json:"image"`
	Attachment        list       `json:"attachment"`
	MovedTo           ref        `json:"movedTo"`
	AlsoKnownAs       refs       `json:"alsoKnownAs"`
}

// ---- normalization ----

// Normalize maps one record to its event. A record it cannot read becomes a
// mastodon.unknown event; it never returns an error.
func (p *Provider) Normalize(_ context.Context, raw provider.RawRecord) ([]domain.Event, error) {
	switch raw.Kind {
	case bundle.SkippedArrayKind:
		if ev, err := bundle.SkippedArrayEvent(sourceID, raw); err == nil {
			return []domain.Event{ev}, nil
		}
		return unknown(raw, "malformed skipped-array record"), nil
	case "activity":
		return normalizeActivity(raw), nil
	case "like":
		return normalizeMark(raw, "like", "mastodon.like", domain.CategoryReaction, domain.RelationLiked, "Liked a post"), nil
	case "bookmark":
		return normalizeMark(raw, "bookmark", "mastodon.bookmark", domain.CategorySave, domain.RelationSaved, "Bookmarked a post"), nil
	case "profile":
		return normalizeProfile(raw), nil
	}
	return unknown(raw, "unrecognised record kind "+fmt.Sprintf("%q", raw.Kind)), nil
}

func normalizeActivity(raw provider.RawRecord) []domain.Event {
	var a activity
	if err := json.Unmarshal(raw.Payload, &a); err != nil {
		return unknown(raw, "not an activity: "+err.Error())
	}
	switch a.Type {
	case "Create":
		return normalizeStatus(raw, a)
	case "Announce":
		return normalizeBoost(raw, a)
	}
	return unknown(raw, "activity of type "+fmt.Sprintf("%q", string(a.Type)))
}

func normalizeBoost(raw provider.RawRecord, a activity) []domain.Event {
	var target ref
	_ = target.UnmarshalJSON(a.Object)
	id := firstNonEmpty(string(a.ID), string(target))
	if id == "" {
		return unknown(raw, "boost without an id or an object")
	}
	ev := domain.Event{
		SourceID: sourceID, ExternalID: "boost:" + id,
		Type: "mastodon.boost", Category: domain.CategoryContent,
		OccurredAt: parseTime(string(a.Published)),
		Actor:      handle(string(a.Actor)),
		Title:      "Boosted a post",
		Metadata:   map[string]any{"visibility": visibility(string(a.Actor), a.To, a.CC)},
	}
	if ev.OccurredAt.IsZero() {
		set(&ev, "published", string(a.Published))
	}
	if ev.Actor == "" { // an account with a numeric address: a boost names it nowhere else
		set(&ev, "actor", string(a.Actor))
	}
	if target != "" {
		ev.Metadata["boosted"] = string(target)
		if h := host(string(target)); h != "" {
			ev.Title = "Boosted a post on " + h
		}
		ev.Targets = []domain.Target{statusTarget(domain.RelationShared, string(target))}
	}
	return []domain.Event{ev}
}

func normalizeStatus(raw provider.RawRecord, a activity) []domain.Event {
	var n note
	if err := json.Unmarshal(a.Object, &n); err != nil || n.ID == "" {
		return unknown(raw, "status without a readable object")
	}
	to, cc := n.To, n.CC
	if len(to)+len(cc) == 0 {
		to, cc = a.To, a.CC
	}
	published := firstNonEmpty(string(n.Published), string(a.Published))
	content, lang, others := statusText(n)
	author := firstNonEmpty(string(n.AttributedTo), string(a.Actor))
	vis := visibility(author, to, cc)
	body, cut := plainText(content)
	ev := domain.Event{
		SourceID: sourceID, ExternalID: "status:" + string(n.ID),
		Type: "mastodon.post", Category: domain.CategoryContent,
		OccurredAt:       parseTime(published),
		Actor:            authorHandle(author, string(n.URL)),
		Title:            "Post",
		Body:             body,
		ThreadExternalID: firstNonEmpty(string(n.Conversation), string(n.Context), "status:"+string(n.ID)),
		Metadata:         map[string]any{"visibility": vis},
	}
	if cut {
		ev.Metadata["text_cut"] = true
	}
	if vis == "direct" {
		ev.Type, ev.Category, ev.Title = "mastodon.direct", domain.CategoryMessage, "Direct message"
	}
	if n.InReplyTo != "" {
		ev.ParentExternalID = "status:" + string(n.InReplyTo)
		ev.Targets = []domain.Target{statusTarget(domain.RelationRepliedTo, string(n.InReplyTo))}
		ev.Metadata["in_reply_to"] = string(n.InReplyTo)
		if vis != "direct" {
			ev.Type, ev.Title = "mastodon.reply", "Reply"
			if h := host(string(n.InReplyTo)); h != "" {
				ev.Title = "Reply to a post on " + h
			}
		}
	}
	if ev.OccurredAt.IsZero() {
		set(&ev, "published", published) // a date that could not be read is kept as written
	}
	if ev.Actor == "" {
		set(&ev, "actor", author)
	}
	set(&ev, "language", lang)
	if len(others) > 0 {
		ev.Metadata["other_languages"] = others
	}
	statusDetails(&ev, raw, n)
	return []domain.Event{ev}
}

// statusDetails adds what a status carries beside its text: its warning, its
// poll, its media, tags and links.
func statusDetails(ev *domain.Event, raw provider.RawRecord, n note) {
	if cw := strings.TrimSpace(string(n.Summary)); cw != "" {
		ev.Title = "CW: " + cw
		ev.Metadata["content_warning"] = cw
	}
	if string(n.Sensitive) == "true" {
		ev.Metadata["sensitive"] = true
	}
	set(ev, "name", string(n.Name)) // the title of an article; Mastodon has none
	set(ev, "url", webURL(string(n.URL)))
	set(ev, "edited_at", string(n.Updated))
	set(ev, "quote", firstNonEmpty(string(n.Quote), string(n.QuoteURI)))
	statusPoll(ev, n)
	content, _, _ := statusText(n)
	statusAttachments(ev, raw, n.Attachment, labelledLinks(content))
	statusTags(ev, n.Tag)
}

// statusText is the status' HTML and its language, and the text it has in
// other languages. Mastodon writes content and the same once more under its
// language; where content is missing, the first language that has text is it.
func statusText(n note) (content, lang string, others map[string]string) {
	content = string(n.Content)
	for _, l := range languages(n.ContentMap) {
		t := string(n.ContentMap[l])
		switch {
		case strings.TrimSpace(t) == "":
		case content == "" || (t == content && lang == ""):
			content, lang = t, l
		case t != content:
			if others == nil {
				others = map[string]string{}
			}
			others[l] = plain(t)
		}
	}
	if lang == "" && len(others) == 0 && len(n.ContentMap) > 0 {
		lang = languages(n.ContentMap)[0] // a language without a text of its own
	}
	return content, lang, others
}

// languages are the languages of a contentMap, sorted.
func languages(m byLanguage) []string {
	langs := make([]string, 0, len(m))
	for l := range m {
		langs = append(langs, l)
	}
	sort.Strings(langs)
	return langs
}

// pollOptions are the options of a poll that have a name: as lines of text
// and as metadata.
func pollOptions(opts list) (lines []string, list []map[string]any) {
	for _, rawOpt := range opts {
		var o option
		if json.Unmarshal(rawOpt, &o) != nil || o.Name == "" {
			continue
		}
		line, entry := "• "+string(o.Name), map[string]any{"name": string(o.Name)}
		if votes, known := o.votes(); known {
			line += fmt.Sprintf(" (%d)", votes)
			entry["votes"] = votes
		}
		lines = append(lines, line)
		list = append(list, entry)
	}
	return lines, list
}

func statusPoll(ev *domain.Event, n note) {
	lines, list := pollOptions(n.OneOf)
	multiple := false
	if len(list) == 0 {
		lines, list = pollOptions(n.AnyOf)
		multiple = true
	}
	if len(list) == 0 {
		return
	}
	poll := map[string]any{"options": list, "multiple": multiple}
	if end := firstNonEmpty(string(n.EndTime), string(n.Closed)); end != "" {
		poll["ends_at"] = end
	}
	var voters *int64 // not the sum of the votes where several options may be chosen
	if json.Unmarshal(n.VotersCount, &voters) == nil && voters != nil {
		poll["voters"] = *voters
	}
	ev.Metadata["poll"] = poll
	if !strings.HasPrefix(ev.Title, "CW: ") {
		ev.Title = "Poll"
	}
	ev.Body = strings.TrimLeft(ev.Body+"\n\n"+strings.Join(lines, "\n"), "\n")
}

// statusAttachments adds the media of a status and, to the links its text
// hides behind a label, the ones attached to it.
func statusAttachments(ev *domain.Event, raw provider.RawRecord, list list, links []string) {
	var alts, missing []string
	for _, rawAtt := range list {
		var a attachment
		if json.Unmarshal(rawAtt, &a) != nil { // not an object: the address alone
			_ = a.URL.UnmarshalJSON(rawAtt)
		}
		if u := webURL(firstNonEmpty(string(a.Href), a.address())); a.Type == "Link" && u != "" {
			links = append(links, u)
			continue
		}
		m, ok := media(raw.Member, a.address(), string(a.MediaType))
		if !ok { // nothing to show, but what it was is kept
			if what := firstNonEmpty(string(a.Name), a.address(), string(a.Href)); what != "" {
				missing = append(missing, what)
			}
			continue
		}
		ev.AddMedia(m)
		alts = append(alts, string(a.Name)) // by position, like the media
	}
	setList(ev, "links", links)
	setList(ev, "missing_media", missing)
	if strings.Join(alts, "") != "" {
		ev.Metadata["media_descriptions"] = alts
	}
}

func statusTags(ev *domain.Event, list list) {
	var hashtags, mentions []string
	for _, rawTag := range list {
		var t tag
		if json.Unmarshal(rawTag, &t) != nil || t.Name == "" {
			continue
		}
		switch t.Type {
		case "Hashtag":
			hashtags = append(hashtags, strings.TrimPrefix(string(t.Name), "#"))
		case "Mention":
			mentions = append(mentions, string(t.Name))
		}
	}
	setList(ev, "hashtags", hashtags)
	setList(ev, "mentions", mentions)
}

// normalizeMark is a like or a bookmark: the URI of a status, nothing else.
// The archive has no date for either.
func normalizeMark(raw provider.RawRecord, prefix, typ string, cat domain.Category, rel domain.Relation, title string) []domain.Event {
	var target ref
	_ = target.UnmarshalJSON(raw.Payload)
	if target == "" {
		return unknown(raw, prefix+" without a status")
	}
	ev := domain.Event{
		SourceID: sourceID, ExternalID: prefix + ":" + string(target),
		Type: typ, Category: cat,
		Title:    title,
		Targets:  []domain.Target{statusTarget(rel, string(target))},
		Metadata: map[string]any{"status": string(target)},
	}
	if h := host(string(target)); h != "" {
		ev.Title = title + " on " + h
	}
	return []domain.Event{ev}
}

// profileFields are the rows of a profile, in order (two may have the same
// name), and the links their values hide behind a label.
func profileFields(rows list) (fields []map[string]string, links []string) {
	for _, row := range rows {
		var f struct {
			Name  text `json:"name"`
			Value text `json:"value"`
		}
		if json.Unmarshal(row, &f) == nil && (f.Name != "" || f.Value != "") {
			fields = append(fields, map[string]string{"name": string(f.Name), "value": plain(string(f.Value))})
			links = append(links, labelledLinks(string(f.Value))...)
		}
	}
	return fields, links
}

// profileHandle is the account's handle: as the archive says it (webfinger,
// since Mastodon 4.6: the domain of handles need not be the server's host), or
// put together from its address.
func profileHandle(a actor) string {
	if user, domain, ok := strings.Cut(strings.TrimPrefix(string(a.Webfinger), "@"), "@"); ok && user != "" && domain != "" {
		return "@" + user + "@" + domain
	}
	if h := handle(string(a.ID)); h != "" || a.PreferredUsername == "" {
		return h
	}
	who := "@" + string(a.PreferredUsername)
	if h := host(string(a.ID)); h != "" {
		who += "@" + h
	}
	return who
}

func normalizeProfile(raw provider.RawRecord) []domain.Event {
	var a actor
	if err := json.Unmarshal(raw.Payload, &a); err != nil || (a.ID == "" && a.PreferredUsername == "") {
		return unknown(raw, "actor without an id")
	}
	who := profileHandle(a)
	ev := domain.Event{
		SourceID: sourceID, ExternalID: "profile:" + firstNonEmpty(string(a.ID), string(a.PreferredUsername)),
		Type: "mastodon.profile", Category: domain.CategoryProfile,
		OccurredAt: parseTime(string(a.Published)), // when the account was created
		Actor:      who,
		Title:      "Mastodon profile · " + firstNonEmpty(string(a.Name), who),
		Body:       plain(string(a.Summary)),
		Metadata:   map[string]any{},
	}
	set(&ev, "url", webURL(string(a.URL)))
	set(&ev, "username", string(a.PreferredUsername))
	set(&ev, "display_name", string(a.Name))
	set(&ev, "moved_to", string(a.MovedTo))
	setList(&ev, "also_known_as", a.AlsoKnownAs)
	fields, links := profileFields(a.Attachment)
	links = append(labelledLinks(string(a.Summary)), links...)
	if len(fields) > 0 {
		ev.Metadata["fields"] = fields
	}
	setList(&ev, "links", links)
	var alts []string // by position, like the media
	for _, img := range []attachment{a.Icon, a.Image} {
		if m, ok := media(raw.Member, img.address(), string(img.MediaType)); ok {
			ev.AddMedia(m)
			alts = append(alts, firstNonEmpty(string(img.Summary), string(img.Name)))
		}
	}
	if strings.Join(alts, "") != "" {
		ev.Metadata["media_descriptions"] = alts
	}
	return []domain.Event{ev}
}

// ---- helpers ----

// public is the ActivityStreams collection everybody is in; Mastodon writes
// the full IRI, other software the compact forms.
func public(r string) bool {
	return r == "https://www.w3.org/ns/activitystreams#Public" || r == "as:Public" || r == "Public"
}

// visibility is Mastodon's name for whom a status is addressed to.
//
// "Followers only" is the author's own followers collection. Where the author
// is not known, a collection named followers has to do — which an account
// called "followers" would be mistaken for.
func visibility(author string, to, cc refs) string {
	author = strings.TrimRight(author, "/")
	for _, r := range to {
		if public(r) {
			return "public"
		}
	}
	for _, r := range cc {
		if public(r) {
			return "unlisted"
		}
	}
	for _, r := range append(append(refs{}, to...), cc...) {
		if (author != "" && r == author+"/followers") || (author == "" && strings.HasSuffix(r, "/followers")) {
			return "private" // followers only
		}
	}
	return "direct"
}

// mediaDir is where the archive keeps the files of posts.
const mediaDir = "media_attachments/"

// IsAttachment makes the importer store every file of a post and the
// profile's pictures, whatever their type, instead of taking one with an
// extension it does not know for unmapped data.
func (p *Provider) IsAttachment(memberPath string) bool {
	if _, ok := mediaPath(memberPath); ok {
		return true
	}
	// the profile's pictures lie beside actor.json: at the top, or in the one
	// folder an archive was packed into
	name, _, _ := strings.Cut(strings.ToLower(path.Base(memberPath)), ".")
	return strings.Count(memberPath, "/") <= 1 && (name == "avatar" || name == "header")
}

// AttachmentPath is where a post looks for its file: a server's archive names
// the files after its storage, which may put a folder or a key prefix before
// media_attachments/, and the posts do not say the same one.
func (p *Provider) AttachmentPath(memberPath string) string {
	if at, ok := mediaPath(memberPath); ok {
		return at
	}
	return memberPath
}

// mediaPath is the part of a path from its (last) media_attachments folder on,
// if the path has one.
func mediaPath(p string) (string, bool) {
	if i := strings.LastIndex("/"+p, "/"+mediaDir); i >= 0 {
		return p[i:], true
	}
	return p, false
}

var (
	_ provider.AttachmentMatcher = (*Provider)(nil)
	_ provider.AttachmentPather  = (*Provider)(nil)
)

// media is an attachment as the event's media: a file of the archive (a path,
// relative to the document that names it) becomes a blob key, an http(s) URL
// stays a URL, anything else is no media.
func media(member, ref, mime string) (domain.Media, bool) {
	if ref == "" {
		return domain.Media{}, false
	}
	if u := webURL(ref); u != "" {
		return domain.Media{URL: u, MIME: mime}, true
	}
	if strings.Contains(ref, ":") { // another scheme: not a file of the archive
		return domain.Media{}, false
	}
	key := path.Clean("/" + ref)
	if at, ok := mediaPath(key); ok { // see AttachmentPath
		return domain.Media{BlobKey: at, MIME: mime}, true
	}
	key = path.Join(path.Dir(member), key)
	if key == "" || key == "." || key == "/" {
		return domain.Media{}, false
	}
	return domain.Media{BlobKey: strings.TrimPrefix(key, "/"), MIME: mime}, true
}

func statusTarget(rel domain.Relation, uri string) domain.Target {
	return domain.Target{Relation: rel, TargetSource: sourceID, TargetExternalID: "status:" + uri, TargetURL: webURL(uri)}
}

// webURL is s when it is an http(s) URL, "" otherwise: only those become links.
func webURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return s
}

func host(s string) string {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.Hostname()
}

// authorHandle is the author's handle. Accounts created since Mastodon 4.5
// have a numeric address (https://host/ap/users/115…) that does not name
// them; the web address of their status (https://host/@user/9) does.
func authorHandle(actorURI, statusURL string) string {
	if h := handle(actorURI); h != "" {
		return h
	}
	u, err := url.Parse(statusURL)
	if err != nil || u.Hostname() == "" || u.Hostname() != host(actorURI) {
		return ""
	}
	user, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	return handle("https://" + u.Hostname() + "/" + user)
}

// handle is "@user@host" for an actor URI that names the user
// (https://host/users/user, https://host/@user), "" for any other.
func handle(actorURI string) string {
	u, err := url.Parse(actorURI)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch {
	case len(parts) == 2 && parts[0] == "users" && parts[1] != "":
		return "@" + parts[1] + "@" + u.Hostname()
	case len(parts) == 1 && strings.HasPrefix(parts[0], "@") && len(parts[0]) > 1:
		return parts[0] + "@" + u.Hostname()
	}
	return ""
}

// plain is the text of the HTML Mastodon stores a status as: paragraphs and
// line breaks become line breaks, a link its (whole) text, entities their
// characters.
//
// The content of <script> and <style> is no text. An element of those that
// never closes has swallowed the rest of the document, which is text to keep:
// it is read again as HTML — a few times at most, then kept as it is, so that
// a document made of unclosed elements costs no more than a few passes.
//
// Of a text that is much longer than an event keeps, the rest is not read; it
// then ends in "…".
func plain(s string) string {
	text, _ := plainText(s)
	return text
}

// plainText is plain, and tells whether there was more.
func plainText(s string) (text string, cut bool) {
	if !strings.ContainsAny(s, "<&") {
		return strings.TrimSpace(s), false
	}
	var b strings.Builder
	for pass := 0; s != ""; pass++ {
		rest := htmlText(&b, s)
		if pass == maxUnclosedPasses {
			b.WriteString(rest)
			break
		}
		s = rest
	}
	if text = tidy(b.String()); b.Len() > maxText {
		return text + "…", true
	}
	return text, false
}

const maxUnclosedPasses = 4

// maxText is how much text of a status is read.
const maxText = 2 * domain.MaxBodyBytes

// htmlText writes the text of s to b and returns what an unclosed <script>,
// <style> or comment swallowed ("" when none did).
func htmlText(b *strings.Builder, s string) (unclosed string) {
	z := html.NewTokenizer(strings.NewReader(s))
	raw := false             // inside <script> or <style>
	var held strings.Builder // its content so far
	for {
		if b.Len() > maxText {
			return ""
		}
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			b.Write(z.Raw()) // a tag that never ends ("a<b") is text
			return held.String()
		case html.TextToken:
			if raw {
				held.Write(z.Text())
			} else {
				b.Write(z.Text())
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			held.Reset()
			raw = startTag(b, z)
		case html.EndTagToken:
			raw = false
			held.Reset()
			endTag(b, z)
		case html.CommentToken, html.DoctypeToken:
			notMarkup(b, &held, z, tt == html.DoctypeToken)
		}
	}
}

// startTag writes the line breaks an element begins with and reports whether
// its content is no text (<script>, <style>). What is in angle brackets but
// no element of HTML ("List<String>", "<https://example.com>") is text.
func startTag(b *strings.Builder, z *html.Tokenizer) (raw bool) {
	src := string(z.Raw()) // before TagName, which lowers the name in place
	tagName, _ := z.TagName()
	switch name := string(tagName); {
	case name == "br":
		b.WriteByte('\n')
	case name == "li":
		b.WriteString("\n" + bullet)
	case name == "td", name == "th":
		b.WriteByte(' ')
	case name == "script", name == "style":
		return true // also when written <script/>: HTML has no such form
	case blocks[name]:
		if !strings.HasSuffix(b.String(), "\n"+bullet) { // <li><p>: the item goes on
			b.WriteString("\n\n")
		}
	case !elements[name]:
		b.WriteString(src)
	}
	return false
}

const bullet = "• "

func endTag(b *strings.Builder, z *html.Tokenizer) {
	src := string(z.Raw())
	name, _ := z.TagName()
	switch {
	case blocks[string(name)]:
		b.WriteString("\n\n") // what follows a block is a paragraph of its own
	case !elements[string(name)]:
		b.WriteString(src)
	}
}

// elements are the elements of HTML, the obsolete ones included.
var elements = func() map[string]bool {
	m := map[string]bool{}
	for _, name := range strings.Fields(`a abbr acronym address applet area article aside audio b base basefont bdi bdo big blink
		blockquote body br button canvas caption center cite code col colgroup data datalist dd del details dfn dialog dir div dl
		dt em embed fieldset figcaption figure font footer form frame frameset h1 h2 h3 h4 h5 h6 head header hgroup hr html i
		iframe img input ins kbd label legend li link main map mark marquee math menu meta meter nav nobr noframes noscript object
		ol optgroup option output p param picture plaintext pre progress q rb rp rt rtc ruby s samp script search section select
		slot small source span strike strong style sub summary sup svg table tbody td template textarea tfoot th thead time title
		tr track tt u ul var video wbr xmp`) {
		m[name] = true
	}
	return m
}()

// labelledLinks are the web addresses a text links to without showing them:
// "my article" for https://example.org/x. Mastodon writes the address itself
// as the link's text; software that takes Markdown does not. Mentions and
// hashtags are links to no address the writer gave.
func labelledLinks(s string) []string {
	r := linkReader{seen: map[string]bool{}}
	z := html.NewTokenizer(strings.NewReader(s))
	for {
		switch z.Next() {
		case html.ErrorToken:
			r.finish()
			return r.links
		case html.TextToken:
			r.label.Write(z.Text())
		case html.StartTagToken:
			if t := z.Token(); t.Data == "a" {
				r.finish()
				r.href = linkAddress(t)
			}
		case html.EndTagToken:
			if name, _ := z.TagName(); string(name) == "a" {
				r.finish()
			}
		case html.SelfClosingTagToken, html.CommentToken, html.DoctypeToken:
			// no part of a link's label
		}
	}
}

// linkReader collects the links whose label does not show their address.
type linkReader struct {
	links []string
	seen  map[string]bool
	href  string          // of the link being read, "" outside one
	label strings.Builder // the text since the last link began or ended
}

func (r *linkReader) finish() {
	if r.href != "" && !r.seen[r.href] && !strings.Contains(r.label.String(), r.href) {
		r.seen[r.href] = true
		r.links = append(r.links, r.href)
	}
	r.href = ""
	r.label.Reset()
}

// linkAddress is the web address an <a> leads to, "" for a mention or hashtag.
func linkAddress(t html.Token) string {
	href := ""
	for _, attr := range t.Attr {
		switch attr.Key {
		case "href":
			href = webURL(attr.Val)
		case "class":
			for _, c := range strings.Fields(attr.Val) {
				if c == "mention" || c == "hashtag" {
					return ""
				}
			}
		}
	}
	return href
}

// blocks are the elements whose content stands apart from what surrounds it.
var blocks = map[string]bool{
	"p": true, "blockquote": true, "ul": true, "ol": true, "pre": true, "div": true, "table": true, "tr": true, "hr": true, "dt": true, "dd": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
}

// notMarkup keeps what the tokenizer takes for a comment or a doctype and a
// writer meant as text: a comment that never closes swallowed the rest (read
// again); "</3", "<!x" and "<?x" are no markup at all. A comment, a doctype
// and an XML declaration that are complete are no text.
func notMarkup(b, held *strings.Builder, z *html.Tokenizer, doctype bool) {
	r := z.Raw()
	closed := bytes.HasSuffix(r, []byte(">"))
	switch {
	case bytes.HasPrefix(r, []byte("<!--")):
		if !bytes.HasSuffix(r, []byte("-->")) && !bytes.HasSuffix(r, []byte("--!>")) {
			held.Write(r[len("<!--"):])
		}
	case closed && (doctype || bytes.HasPrefix(r, []byte("<?xml"))):
	default:
		b.Write(r)
	}
}

// tidy drops empty lines around the text and leaves at most one between
// paragraphs. Indentation stays: Mastodon shows it.
func tidy(s string) string {
	var b strings.Builder
	empty := false
	for l := range strings.SplitSeq(s, "\n") {
		l = strings.TrimRight(strings.TrimSuffix(l, "\r"), " \t")
		if strings.TrimSpace(l) == "" {
			empty = true
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
			if empty {
				b.WriteByte('\n')
			}
		}
		empty = false
		b.WriteString(l)
	}
	return b.String()
}

func parseTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05"} {
		if t, err := bundle.ParseTime(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func set(ev *domain.Event, key, value string) {
	if value != "" {
		ev.Metadata[key] = value
	}
}

// setList sets the values, each once, in their order.
func setList(ev *domain.Event, key string, values []string) {
	seen := make(map[string]bool, len(values))
	var once []string
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			once = append(once, v)
		}
	}
	if len(once) > 0 {
		ev.Metadata[key] = once
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// unknown keeps a record the provider cannot read as a mastodon.unknown event:
// nothing of an archive is dropped.
func unknown(raw provider.RawRecord, reason string) []domain.Event {
	sum := sha256.Sum256(raw.Payload)
	ev := domain.Event{
		SourceID: sourceID, ExternalID: "unknown:" + raw.Kind + ":" + firstNonEmpty(raw.ExternalID, hex.EncodeToString(sum[:8])),
		Type: "mastodon.unknown", Category: domain.CategoryOther,
		Title:    "Unrecognized Mastodon record",
		Metadata: map[string]any{"reason": reason, "preview": preview(raw.Payload), "bytes": len(raw.Payload)},
	}
	if raw.Member != "" {
		ev.Metadata["member"] = raw.Member
	}
	return []domain.Event{ev}
}

const previewRunes = 240

func preview(b []byte) string {
	s := strings.ToValidUTF8(string(b[:min(len(b), (previewRunes+1)*utf8.UTFMax)]), "")
	if utf8.RuneCountInString(s) <= previewRunes {
		return s
	}
	return string([]rune(s)[:previewRunes]) + "…"
}
