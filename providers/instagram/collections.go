package instagram

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/johnnycube/archivist/internal/bundle"
	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
	"github.com/johnnycube/archivist/providers/internal/meta"
)

const savedKind = "saved_in_collection"

// maxCollectionName bounds what every record of a collection repeats.
const maxCollectionName = 1000

// collections reads saved/saved_collections.json. It is a flat list, in which
// the record of a collection is followed by those of the posts in it:
//
//	{"title": "Collection", "string_map_data": {"Name": {"value": "Recipes"}, "Creation Time": {…}}}
//	{"string_map_data": {"Name": {"value": "<account>", "href": "<post>"}, "Added Time": {…}}}
//
// Newer exports have one record for a collection with all of its posts:
//
//	{"timestamp": …, "label_values": [{"label": "Name", "value": "Recipes"},
//	  {"title": "Media", "dict": [{"dict": [{"label": "URL", "value": "<post>"}, …]}, …]}]}
//
// Either way each post becomes a record of its own that names its collection:
// as events of one record, all of them would be held at once.
type collections struct{ meta.Arrays }

func newCollections() collections {
	return collections{meta.Arr("collection", meta.BaseIs("saved_collections.json"), "saved_saved_collections")}
}

// saved is a collection or, with a post, that post in it.
type saved struct {
	Collection string     `json:"collection"`
	Created    int64      `json:"created"`
	Post       *savedPost `json:"post,omitempty"`
}

type savedPost struct {
	Account string `json:"account"`
	Href    string `json:"href"`
	Added   int64  `json:"added"`
	Caption string `json:"caption,omitempty"`
}

func (c collections) Extract(member string, r io.Reader, emit func(provider.RawRecord) error) error {
	var in *saved
	return c.Arrays.Extract(member, r, func(raw provider.RawRecord) error {
		if raw.Kind != "collection" {
			return emit(raw)
		}
		var e entry
		if json.Unmarshal(raw.Payload, &e) != nil {
			in = nil // perhaps a collection: what follows is not of the one before
			return emit(raw)
		}
		switch {
		case len(e.LabelValues) > 0:
			return emitLabelled(e, raw, emit)
		case e.isCollection():
			name, created := e.collection()
			in = &saved{Collection: collectionName(name), Created: created}
			if in.Collection == "" {
				return emit(raw)
			}
			return emitSaved(*in, emit)
		case in != nil && e.isPost():
			post := e.post()
			return emitSaved(saved{Collection: in.Collection, Created: in.Created, Post: &post}, emit)
		}
		return emit(raw) // neither, or a post before any collection
	})
}

func emitSaved(s saved, emit func(provider.RawRecord) error) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return emit(meta.Rec(savedKind, b))
}

// emitLabelled reads the newer form. What it does not know of it is kept with
// the whole record as an unknown one.
func emitLabelled(e entry, raw provider.RawRecord, emit func(provider.RawRecord) error) error {
	c := saved{Created: e.Timestamp}
	read := true
	var posts []meta.LabelValue
	for _, lv := range e.LabelValues {
		switch {
		case lv.Label == "Name" && c.Collection == "":
			c.Collection = collectionName(lv.Value)
		case lv.Title == "Media" && posts == nil:
			posts = lv.Dict
		case lv.Value != "" || len(lv.Dict) > 0:
			read = false
		}
	}
	if c.Collection == "" {
		return emit(raw)
	}
	if err := emitSaved(c, emit); err != nil {
		return err
	}
	for _, item := range posts {
		post := savedPost{
			Account: meta.FirstNonEmpty(meta.LabelFind(item.Dict, "Username"), meta.LabelFind(item.Dict, "Name")),
			Href:    labelledURL(item.Dict), Added: item.TimestampValue, Caption: meta.LabelFind(item.Dict, "Caption"),
		}
		if post.Href == "" && post.Account == "" {
			read = false
			continue
		}
		if err := emitSaved(saved{Collection: c.Collection, Created: c.Created, Post: &post}, emit); err != nil {
			return err
		}
	}
	if !read {
		return emit(raw)
	}
	return nil
}

// labelledURL is the link of a post; that of its owner is one level deeper.
func labelledURL(lvs []meta.LabelValue) string {
	for _, lv := range lvs {
		if lv.Label == "URL" {
			return meta.FirstNonEmpty(lv.Href, lv.Value)
		}
	}
	return ""
}

// collectionName is repeated with each post, and so is bounded.
func collectionName(s string) string {
	s = bundle.FixMetaMojibake(s)
	if len(s) > maxCollectionName {
		s = strings.ToValidUTF8(s[:maxCollectionName], "")
	}
	return s
}

// The names of the fields may be translated. What tells the two apart then is
// that a collection has a title ("Collection") and no link.
func (e entry) isCollection() bool {
	_, created := e.StringMapData["Creation Time"]
	return len(e.StringMapData) > 0 && e.link().Href == "" && (created || e.Title != "")
}

// isPost holds without a link too: the post may be gone.
func (e entry) isPost() bool {
	return e.link().Href != "" || e.Title == "" && e.StringMapData["Name"].Value != ""
}

// link is the field with the link; its value is the name of the account.
func (e entry) link() strListItem {
	for _, k := range slices.Sorted(maps.Keys(e.StringMapData)) {
		if it := e.StringMapData[k]; it.Href != "" {
			return it
		}
	}
	return e.StringMapData["Name"]
}

func (e entry) post() savedPost {
	it := e.link()
	added, ok := e.StringMapData["Added Time"]
	if !ok {
		added = timed(e.StringMapData)
	}
	return savedPost{Account: it.Value, Href: it.Href, Added: added.Timestamp}
}

func (e entry) collection() (name string, created int64) {
	name = e.StringMapData["Name"].Value
	for _, k := range slices.Sorted(maps.Keys(e.StringMapData)) {
		it := e.StringMapData[k]
		name = meta.FirstNonEmpty(name, it.Value)
		if it.Timestamp > 0 && (created == 0 || it.Timestamp < created) {
			created = it.Timestamp // the other is that of the last change
		}
	}
	if it, ok := e.StringMapData["Creation Time"]; ok {
		created = it.Timestamp
	}
	return name, created
}

func decode(raw provider.RawRecord, v any) bool { return json.Unmarshal(raw.Payload, v) == nil }

func normalizeSaved(base domain.Event, raw provider.RawRecord) ([]domain.Event, error) {
	var s saved
	if !decode(raw, &s) {
		return unknown(raw), nil
	}
	ev := base
	ev.Type, ev.Category = "instagram.collection", domain.CategorySave
	meta.Set(ev, "collection", s.Collection)
	if s.Post == nil {
		ev.OccurredAt = meta.UnixSec(s.Created)
		ev.Title = "Created the collection " + s.Collection
		ev.ExternalID = meta.ID("collection", s.Created, s.Collection)
		return meta.One(ev), nil
	}
	// Not the instagram.save of the post, which saved_posts.json has as well:
	// a post can be in several collections.
	account := bundle.FixMetaMojibake(s.Post.Account)
	ev.OccurredAt = meta.UnixSec(s.Post.Added)
	ev.Body = bundle.FixMetaMojibake(s.Post.Caption)
	ev.Title = "Added a post"
	if account != "" {
		ev.Title += " by " + account
	}
	ev.Title += " to " + meta.FirstNonEmpty(s.Collection, "a collection")
	// A post without a link is one of several of its account. And not meta.ID:
	// its 32 bits are too few for the posts of one collection.
	post := s.Post.Href
	if post == "" {
		post = fmt.Sprintf("%s|%d", s.Post.Account, s.Post.Added)
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%d|%q|%q", s.Created, s.Collection, post))
	ev.ExternalID = "collected:" + hex.EncodeToString(sum[:16])
	ev.Targets = []domain.Target{{Relation: domain.RelationSaved, TargetSource: sourceID, TargetExternalID: account, TargetURL: s.Post.Href}}
	return meta.One(ev), nil
}
