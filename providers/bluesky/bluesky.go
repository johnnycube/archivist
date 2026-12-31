// Package bluesky ingests the repository of a Bluesky account (Settings →
// Account → Export my data): the file repo.car, which has to be put into a ZIP.
//
// A repository holds the public records of the account as the AT protocol
// stores them (https://atproto.com/specs/repository): posts, reposts, likes,
// follows, blocks, lists and the profile, each with the time its app gave it.
// Accounts are named by their DID, not by their handle, and posts by their
// address (at://<did>/<collection>/<key>) and hash. Pictures and videos are not
// in the file, only their descriptions; nor are bookmarks, mutes and followers.
// The chat data the same dialog offers (chat.jsonl) is not read.
//
// Written from the specification and the published schemas ("lexicons"), and
// verified against a synthetic repository, not against a real one.
package bluesky

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/johnnycube/archivist/internal/bundle"
	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

const (
	sourceID = "bluesky"

	typePost    = "app.bsky.feed.post"
	typeList    = "app.bsky.graph.list"
	typeProfile = "app.bsky.actor.profile"
)

// Provider implements provider.BundleProvider for Bluesky repositories.
type Provider struct{}

// New returns the Bluesky provider.
func New() *Provider { return &Provider{} }

// Descriptor names the source and the event types it produces.
func (p *Provider) Descriptor() domain.Descriptor {
	return domain.Descriptor{
		ID:             sourceID,
		DisplayName:    "Bluesky",
		IngestionModes: []domain.Mode{domain.ModeBundle},
		EventTypes: []domain.TypeDef{
			{Type: "bluesky.post", Category: domain.CategoryContent},
			{Type: "bluesky.reply", Category: domain.CategoryContent, NeedsTarget: true},
			{Type: "bluesky.repost", Category: domain.CategoryContent, NeedsTarget: true},
			{Type: "bluesky.like", Category: domain.CategoryReaction, NeedsTarget: true},
			{Type: "bluesky.follow", Category: domain.CategoryConnection, NeedsTarget: true},
			{Type: "bluesky.block", Category: domain.CategoryConnection},
			{Type: "bluesky.list", Category: domain.CategoryConnection},
			{Type: "bluesky.profile", Category: domain.CategoryProfile},
			{Type: "bluesky.unknown", Category: domain.CategoryOther},
		},
	}
}

// Capabilities says the source comes as an export bundle; nothing is fetched.
func (p *Provider) Capabilities() provider.Capabilities {
	return provider.Capabilities{SupportsBundle: true}
}

// Extractors is the one for the repository.
func (p *Provider) Extractors() []provider.Extractor {
	return []provider.Extractor{carExtractor{}}
}

// link names a record of any account.
type link struct {
	URI string `json:"uri"`
	CID string `json:"cid"`
}

// subject is what a record is about: a record, or an account by its DID.
type subject struct {
	link
	DID string
}

func (s *subject) UnmarshalJSON(b []byte) error {
	if json.Unmarshal(b, &s.DID) == nil {
		return nil
	}
	return json.Unmarshal(b, &s.link)
}

type facet struct {
	Features []struct {
		URI string `json:"uri"`
		Tag string `json:"tag"`
		DID string `json:"did"`
	} `json:"features"`
}

// entity is what a facet was in the first posts.
type entity struct {
	Type  string `json:"type"` // "link", "mention", "hashtag"
	Value string `json:"value"`
}

type picture struct {
	Alt string `json:"alt"`
}

// media is what a post shows with its text.
type media struct {
	Type     string          `json:"$type"`
	Images   []picture       `json:"images"`
	Items    []picture       `json:"items"` // of a gallery
	Video    json.RawMessage `json:"video"`
	Alt      string          `json:"alt"` // of the video
	External *struct {
		URI         string `json:"uri"`
		Title       string `json:"title"`
		Description string `json:"description"`
	} `json:"external"`
}

type embed struct {
	media
	Media  *media `json:"media"` // together with a quoted post
	Record *struct {
		link
		Record link `json:"record"`
	} `json:"record"`
}

// known tells whether describeEmbed reads all that the embed can hold.
func (e embed) known(raw json.RawMessage) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return true
	}
	kind := e.Type
	if kind == "app.bsky.embed.recordWithMedia" && e.Media != nil {
		kind = e.Media.Type
	}
	switch kind {
	case "app.bsky.embed.images", "app.bsky.embed.gallery", "app.bsky.embed.video", "app.bsky.embed.external", "app.bsky.embed.record":
		return true
	}
	return false
}

// content is a record of any of the types that are read.
type content struct {
	Type        string                       `json:"$type"`
	CreatedAt   string                       `json:"createdAt"`
	Text        string                       `json:"text"`
	Langs       []string                     `json:"langs"`
	Tags        []string                     `json:"tags"`
	Facets      []facet                      `json:"facets"`
	Entities    []entity                     `json:"entities"`
	Embed       json.RawMessage              `json:"embed"`
	Subject     subject                      `json:"subject"`
	List        string                       `json:"list"`
	Name        string                       `json:"name"`
	Purpose     string                       `json:"purpose"`
	DisplayName string                       `json:"displayName"`
	Description string                       `json:"description"`
	Pronouns    string                       `json:"pronouns"`
	Website     string                       `json:"website"`
	Reply       *struct{ Root, Parent link } `json:"reply"`
	Labels      struct {
		Values []struct {
			Val string `json:"val"`
		} `json:"values"`
	} `json:"labels"`
}

// Normalize maps a record of the repository to one event.
func (p *Provider) Normalize(_ context.Context, raw provider.RawRecord) ([]domain.Event, error) {
	var rec record
	if raw.Kind != "record" || !decode(raw.Payload, &rec) {
		return unknown(raw, rec, "not a record"), nil
	}
	if rec.Reason != "" {
		return unknown(raw, rec, rec.Reason), nil
	}
	var c content
	if !decode(rec.Record, &c) || rec.CID == "" {
		return unknown(raw, rec, "not a record of the kind it is said to be"), nil
	}
	ev := domain.Event{SourceID: sourceID, Actor: "self", OccurredAt: parseTime(c.CreatedAt), Metadata: map[string]any{}}
	if ev.OccurredAt.IsZero() {
		set(&ev, "created_at", c.CreatedAt)
	}
	if !describe(&ev, rec, c) {
		return unknown(raw, rec, "a record of type "+fmt.Sprintf("%q", c.Type)), nil
	}
	return []domain.Event{ev}, nil
}

func decode(b []byte, v any) bool { return json.Unmarshal(b, v) == nil }

// describe fills the event; false says that the record is of no type it knows.
func describe(ev *domain.Event, rec record, c content) bool {
	switch c.Type {
	case typePost:
		describePost(ev, rec, c)
	case "app.bsky.feed.repost":
		ev.Type, ev.Category, ev.Title = "bluesky.repost", domain.CategoryContent, "Reposted a post"
		return aboutRecord(ev, "repost:"+rec.CID, domain.RelationShared, c.Subject.link)
	case "app.bsky.feed.like":
		ev.Type, ev.Category, ev.Title = "bluesky.like", domain.CategoryReaction, "Liked "+nameOfKind(c.Subject.URI)
		return aboutRecord(ev, "like:"+rec.CID, domain.RelationLiked, c.Subject.link)
	case "app.bsky.graph.follow":
		ev.Type, ev.Category, ev.Title = "bluesky.follow", domain.CategoryConnection, "Followed "+c.Subject.DID
		ev.ExternalID = "follow:" + rec.CID
		ev.Targets = []domain.Target{{Relation: domain.RelationFollowed, TargetSource: sourceID, TargetExternalID: c.Subject.DID, TargetURL: webURL(c.Subject.DID)}}
		return c.Subject.DID != ""
	case "app.bsky.graph.block":
		ev.Type, ev.Category, ev.Title = "bluesky.block", domain.CategoryConnection, "Blocked "+c.Subject.DID
		ev.ExternalID = "block:" + rec.CID
		set(ev, "account", c.Subject.DID)
		set(ev, "url", webURL(c.Subject.DID))
		return c.Subject.DID != ""
	case typeList, "app.bsky.graph.listitem", "app.bsky.graph.listblock":
		return describeList(ev, rec, c)
	case typeProfile:
		describeProfile(ev, rec, c)
	default:
		return false
	}
	return true
}

func describePost(ev *domain.Event, rec record, c content) {
	ev.Type, ev.Category, ev.Title = "bluesky.post", domain.CategoryContent, "Post"
	ev.ExternalID, ev.ThreadExternalID, ev.Body = "post:"+rec.CID, "post:"+rec.CID, c.Text
	if rec.DID != "" && rec.Path != "" {
		set(ev, "url", webURL("at://"+rec.DID+"/"+rec.Path))
	}
	if c.Reply != nil {
		ev.Type, ev.Title = "bluesky.reply", "Reply to a post"
		aboutRecord(ev, ev.ExternalID, domain.RelationRepliedTo, c.Reply.Parent)
		if c.Reply.Parent.CID != "" {
			ev.ParentExternalID = "post:" + c.Reply.Parent.CID
		}
		if c.Reply.Root.CID != "" {
			ev.ThreadExternalID = "post:" + c.Reply.Root.CID
		}
	}
	setList(ev, "languages", c.Langs)
	links, mentions, tags := c.marked()
	var warnings []string
	for _, l := range c.Labels.Values {
		warnings = append(warnings, l.Val)
	}
	setList(ev, "hashtags", tags)
	setList(ev, "mentions", mentions)
	setList(ev, "content_warnings", warnings)
	var e embed
	if len(c.Embed) > 0 && !decode(c.Embed, &e) {
		e = embed{}
		e.Type = "not readable"
	}
	if !e.known(c.Embed) { // of an app of its own kind; the text is still good
		ev.Metadata["embed"] = preview(c.Embed)
	}
	links = append(links, describeEmbed(ev, e)...)
	setList(ev, "links", links)
}

// marked are the links, accounts and hashtags in the text of a post.
func (c content) marked() (links, mentions, tags []string) {
	tags = slices.Clone(c.Tags)
	for _, f := range c.Facets {
		for _, x := range f.Features {
			links, tags, mentions = append(links, x.URI), append(tags, x.Tag), append(mentions, x.DID)
		}
	}
	for _, e := range c.Entities {
		switch e.Type {
		case "link":
			links = append(links, e.Value)
		case "mention":
			mentions = append(mentions, e.Value)
		default:
			tags = append(tags, e.Value)
		}
	}
	return links, mentions, tags
}

// describeEmbed adds what is shown with a post and returns its link.
func describeEmbed(ev *domain.Event, e embed) (links []string) {
	m := e.media
	if e.Media != nil {
		m = *e.Media
	}
	if q := e.Record; q != nil {
		quoted := q.link
		if quoted.URI == "" {
			quoted = q.Record
		}
		if quoted.URI != "" {
			set(ev, "quoted", firstNonEmpty(webURL(quoted.URI), quoted.URI))
			ev.Targets = append(ev.Targets, target(domain.RelationShared, quoted))
		}
	}
	var alts []string
	images := slices.Concat(m.Images, m.Items)
	for _, i := range images {
		alts = append(alts, i.Alt)
	}
	if len(images) > 0 {
		ev.Metadata["images"] = len(images)
	}
	if len(m.Video) > 0 && string(m.Video) != "null" {
		ev.Metadata["videos"], alts = 1, append(alts, m.Alt)
	}
	setList(ev, "media_descriptions", alts)
	if m.External != nil {
		set(ev, "link_title", m.External.Title)
		set(ev, "link_description", m.External.Description)
		links = append(links, m.External.URI)
	}
	return links
}

func describeList(ev *domain.Event, rec record, c content) bool {
	ev.Type, ev.Category = "bluesky.list", domain.CategoryConnection
	switch c.Type {
	case typeList:
		ev.Title, ev.Body, ev.ExternalID = "Created the list "+c.Name, c.Description, "list:"+rec.CID
		_, purpose, _ := strings.Cut(c.Purpose, "#")
		set(ev, "purpose", purpose) // "modlist" or "curatelist"
		if rec.DID != "" && rec.Path != "" {
			ev.ExternalID = "list:" + rec.DID + "/" + rec.Path // it stays the same list when it is edited
			set(ev, "url", webURL("at://"+rec.DID+"/"+rec.Path))
		}
		return c.Name != ""
	case "app.bsky.graph.listitem":
		ev.Title, ev.ExternalID = "Added "+c.Subject.DID+" to a list", "listitem:"+rec.CID
		set(ev, "account", c.Subject.DID)
		set(ev, "list", firstNonEmpty(webURL(c.List), c.List))
		return c.Subject.DID != ""
	}
	// The subject is the address of the list, a text like a DID.
	ev.Title, ev.ExternalID = "Blocked the accounts of a list", "listblock:"+rec.CID
	set(ev, "list", firstNonEmpty(webURL(c.Subject.DID), c.Subject.DID))
	return c.Subject.DID != ""
}

func describeProfile(ev *domain.Event, rec record, c content) {
	ev.Type, ev.Category = "bluesky.profile", domain.CategoryProfile
	ev.Title, ev.Body = "Bluesky profile", c.Description
	if c.DisplayName != "" {
		ev.Title += " · " + c.DisplayName
	}
	ev.ExternalID = "profile:" + rec.CID
	if rec.DID != "" && rec.Path == typeProfile+"/self" { // it stays the same one when it is edited
		ev.ExternalID = "profile:" + rec.DID
	}
	set(ev, "did", rec.DID)
	set(ev, "url", webURL(rec.DID))
	set(ev, "display_name", c.DisplayName)
	set(ev, "pronouns", c.Pronouns)
	set(ev, "website", c.Website)
}

// aboutRecord sets the id, and the record the event is about; false says that
// there is none.
func aboutRecord(ev *domain.Event, id string, rel domain.Relation, l link) bool {
	ev.ExternalID = id
	ev.Targets = append(ev.Targets, target(rel, l))
	return l.URI != ""
}

func target(rel domain.Relation, l link) domain.Target {
	id := l.URI
	if strings.Contains(l.URI, "/"+typePost+"/") && l.CID != "" {
		id = "post:" + l.CID // as the event of the post, if it is one's own
	}
	return domain.Target{Relation: rel, TargetSource: sourceID, TargetExternalID: id, TargetURL: webURL(l.URI)}
}

func nameOfKind(uri string) string {
	for collection, name := range map[string]string{
		"app.bsky.feed.generator": "a feed", typeList: "a list", "app.bsky.graph.starterpack": "a starter pack", "app.bsky.labeler.service": "a labeler",
	} {
		if strings.Contains(uri, "/"+collection+"/") {
			return name
		}
	}
	return "a post"
}

var addressRe = regexp.MustCompile(`^(?:at://)?(did:[a-z]+:[A-Za-z0-9._:%-]{1,512})(?:/([A-Za-z0-9.-]+)/([A-Za-z0-9._:~-]{1,512}))?$`)

// webURL is the page of an account or a record on bsky.app, "" if it has none.
func webURL(address string) string {
	m := addressRe.FindStringSubmatch(address)
	if m == nil {
		return ""
	}
	page := "https://bsky.app/profile/" + url.PathEscape(m[1])
	switch m[2] {
	case "":
		return page
	case typePost:
		return page + "/post/" + m[3]
	case typeList:
		return page + "/lists/" + m[3]
	case "app.bsky.feed.generator":
		return page + "/feed/" + m[3]
	}
	return ""
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.UTC().Year() < 1 || t.UTC().Year() > 9999 {
		return time.Time{}
	}
	return t.UTC()
}

func set(ev *domain.Event, key, value string) {
	if value != "" {
		ev.Metadata[key] = value
	}
}

// setList sets the values that are not empty, each once, in their order.
func setList(ev *domain.Event, key string, values []string) {
	seen := map[string]bool{"": true}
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

// unknown keeps what the provider cannot read: nothing of an export is dropped.
func unknown(raw provider.RawRecord, rec record, reason string) []domain.Event {
	if raw.Kind == bundle.SkippedArrayKind {
		if ev, err := bundle.SkippedArrayEvent(sourceID, raw); err == nil {
			return []domain.Event{ev}
		}
	}
	doc := []byte(rec.Record)
	if len(doc) == 0 {
		doc = raw.Payload
	}
	sum := sha256.Sum256(raw.Payload)
	id := "unknown:" + firstNonEmpty(rec.CID, hex.EncodeToString(sum[:16]))
	if rec.Reason != "" { // a damaged block claims the CID of another record
		id = "damaged:" + hex.EncodeToString(sum[:16])
	}
	ev := domain.Event{
		SourceID: sourceID, ExternalID: id,
		Type: "bluesky.unknown", Category: domain.CategoryOther, Title: "Unrecognized Bluesky record",
		Metadata: map[string]any{"reason": reason, "preview": preview(doc), "bytes": len(doc)},
	}
	var c struct {
		CreatedAt string `json:"createdAt"`
	}
	if decode(rec.Record, &c) {
		ev.OccurredAt = parseTime(c.CreatedAt)
	}
	set(&ev, "member", raw.Member)
	return []domain.Event{ev}
}

const previewRunes = 240

func preview(b []byte) string {
	s := strings.ToValidUTF8(string(b[:min(len(b), previewRunes*utf8.UTFMax)]), "")
	if r := []rune(s); len(r) > previewRunes {
		return string(r[:previewRunes]) + "…"
	}
	return s
}
