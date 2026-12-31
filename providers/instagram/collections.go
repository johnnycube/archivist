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
	"time"

	"github.com/johnnycube/archivist/internal/bundle"
	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
	"github.com/johnnycube/archivist/providers/internal/meta"
)

const savedKind = "saved_in_collection"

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
	Collection string            `json:"collection"`
	Created    int64             `json:"created"`
	Other      map[string]string `json:"other,omitempty"` // what else the record says
	Post       *savedPost        `json:"post,omitempty"`
}

type savedPost struct {
	Account string `json:"account"`
	Href    string `json:"href"`
	Added   int64  `json:"added"`
	Caption string `json:"caption,omitempty"`

	other map[string]string // of the newer form, on its way to saved
}

func (c collections) Extract(member string, r io.Reader, emit func(provider.RawRecord) error) error {
	var in *saved
	word := "" // the title that collections have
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
		case e.isCollection(word):
			word = e.Title
			name, created := e.collection()
			in = &saved{Collection: collectionName(name), Created: created}
			if in.Collection == "" {
				return emit(raw)
			}
			header := *in
			header.Other = e.other(strListItem{Value: name, Timestamp: created})
			return emitFlat(header, raw, emit)
		case in != nil && e.isPost(word):
			post := e.post()
			other := e.other(strListItem{Value: post.Account, Href: post.Href, Timestamp: post.Added})
			if e.Title != "" {
				other["title"] = e.Title
			}
			return emitFlat(saved{Collection: in.Collection, Created: in.Created, Post: &post, Other: other}, raw, emit)
		case e.Title != "" && (word == "" || e.Title == word):
			in = nil // perhaps a collection, too
		}
		return emit(raw) // neither, or a post before any collection
	})
}

// emitFlat hands on a record of the flat form, and the whole one too if it holds
// anything that is not known.
func emitFlat(s saved, raw provider.RawRecord, emit func(provider.RawRecord) error) error {
	if err := emitSaved(s, emit); err != nil {
		return err
	}
	if hasMore(raw, "title", "string_map_data") {
		return emit(raw)
	}
	return nil
}

// hasMore tells whether the record has something in other fields than these.
func hasMore(raw provider.RawRecord, known ...string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw.Payload, &fields) != nil {
		return true
	}
	for k, v := range fields {
		if !slices.Contains(known, k) && !slices.Contains([]string{"null", `""`, "[]", "{}", "0", "false"}, string(v)) {
			return true
		}
	}
	return false
}

func emitSaved(s saved, emit func(provider.RawRecord) error) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return emit(meta.Rec(savedKind, b))
}

// emitLabelled reads the newer form. If it holds anything that is not known,
// the whole record is kept as an unknown one too.
func emitLabelled(e entry, raw provider.RawRecord, emit func(provider.RawRecord) error) error {
	c := saved{Created: e.Timestamp}
	read := !hasMore(raw, "timestamp", "label_values", "fbid")
	var id struct {
		FBID json.RawMessage `json:"fbid"`
	}
	if json.Unmarshal(raw.Payload, &id) == nil && len(id.FBID) > 0 {
		c.Other = map[string]string{"fbid": strings.Trim(string(id.FBID), `"`)}
	}
	var posts []meta.LabelValue
	for _, lv := range e.LabelValues {
		switch {
		case lv.Label == "Name" && c.Collection == "":
			c.Collection = collectionName(lv.Value)
			read = read && nothingBeside(lv, lv.Value)
		case lv.Title == "Media" && posts == nil:
			posts, lv.Dict = lv.Dict, nil
			read = read && isEmptyLabel(lv)
		default:
			read = read && isEmptyLabel(lv)
		}
	}
	if c.Collection == "" {
		return emit(raw)
	}
	if err := emitSaved(c, emit); err != nil {
		return err
	}
	all, err := emitLabelledPosts(c, posts, emit)
	if err != nil {
		return err
	}
	if !read || !all {
		return emit(raw)
	}
	return nil
}

func emitLabelledPosts(c saved, posts []meta.LabelValue, emit func(provider.RawRecord) error) (read bool, err error) {
	read = true
	for _, item := range posts {
		post, all := labelledPost(item)
		read = read && all
		if post.Href == "" && post.Account == "" {
			read = read && isEmptyLabel(item)
			continue
		}
		if err := emitSaved(saved{Collection: c.Collection, Created: c.Created, Post: &post, Other: post.other}, emit); err != nil {
			return false, err
		}
	}
	return read, nil
}

// labelledPost reads a post of the newer form; all says that nothing else is
// known of it.
func labelledPost(item meta.LabelValue) (post savedPost, all bool) {
	post.Added, post.other, all = item.TimestampValue, map[string]string{}, item.Value == "" && item.Href == ""
	if item.Title != "" {
		post.other["title"] = item.Title
	}
	for _, lv := range item.Dict {
		switch {
		case lv.Label == "URL" && post.Href == "":
			post.Href = meta.FirstNonEmpty(lv.Href, lv.Value)
			all = all && nothingBeside(lv, post.Href)
		case lv.Label == "Caption" && post.Caption == "":
			post.Caption = lv.Value
			all = all && nothingBeside(lv, lv.Value)
		case lv.Title == "Owner" && post.Account == "":
			all = post.owner(lv.Dict) && all
		case lv.TimestampValue > 0 && post.Added == 0:
			post.Added = lv.TimestampValue
			post.other["date"] = lv.Label // which one that is
			lv.TimestampValue = 0
			all = all && isEmptyLabel(lv)
		default:
			all = all && isEmptyLabel(lv)
		}
	}
	return post, all
}

// owner reads the account of a post; all says that nothing else is known of it.
func (p *savedPost) owner(dict []meta.LabelValue) (all bool) {
	known := map[string]string{"Username": "", "Name": "", "URL": ""}
	all = true
	var walk func([]meta.LabelValue)
	walk = func(lvs []meta.LabelValue) {
		for _, lv := range lvs {
			if v, ok := known[lv.Label]; ok && v == "" && len(lv.Dict) == 0 {
				known[lv.Label] = meta.FirstNonEmpty(lv.Value, lv.Href)
				all = all && nothingBeside(lv, known[lv.Label])
			} else if lv.Label == "" && lv.Value == "" && lv.Href == "" && lv.TimestampValue == 0 {
				walk(lv.Dict)
			} else {
				all = all && isEmptyLabel(lv)
			}
		}
	}
	walk(dict)
	p.Account = meta.FirstNonEmpty(known["Username"], known["Name"])
	if known["Name"] != p.Account {
		p.other["owner"] = known["Name"]
	}
	p.other["owner_url"] = known["URL"]
	return all
}

// nothingBeside tells whether v is all there is.
func nothingBeside(lv meta.LabelValue, v string) bool {
	if lv.Value == v {
		lv.Value = ""
	}
	if lv.Href == v {
		lv.Href = ""
	}
	return isEmptyLabel(lv)
}

func isEmptyLabel(lv meta.LabelValue) bool {
	return lv.Value == "" && lv.Href == "" && lv.TimestampValue == 0 && !slices.ContainsFunc(lv.Dict, func(in meta.LabelValue) bool { return !isEmptyLabel(in) })
}

// collectionName is repeated with each post, and so is bounded.
func collectionName(s string) string { return bundle.RepeatedName(bundle.FixMetaMojibake(s)) }

// The names of the fields may be translated. What tells the two apart then is
// that a collection has a title ("Collection"), the same as those before, and no
// link.
func (e entry) isCollection(word string) bool {
	if len(e.StringMapData) == 0 {
		return false
	}
	if _, created := e.StringMapData["Creation Time"]; created {
		return true
	}
	_, added := e.StringMapData["Added Time"]
	return !added && e.link().Href == "" && e.Title != "" && (word == "" || e.Title == word)
}

// isPost holds without a link too: the post may be gone.
func (e entry) isPost(word string) bool {
	_, added := e.StringMapData["Added Time"]
	return e.link().Href != "" || (added || e.Title == "" || word != "" && e.Title != word) && e.StringMapData["Name"].Value != ""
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

// other is what the record says beside the name, the link and the time that were
// read.
func (e entry) other(read strListItem) map[string]string {
	out := map[string]string{}
	for k, it := range e.StringMapData {
		k = bundle.RepeatedName(k)
		if it.Value != "" && it.Value != read.Value {
			out[k] = it.Value
		}
		if it.Href != "" && it.Href != read.Href {
			out[k+" (link)"] = it.Href
		}
		if it.Timestamp != 0 && it.Timestamp != read.Timestamp {
			out[k+" (time)"] = time.Unix(it.Timestamp, 0).UTC().Format(time.RFC3339)
		}
	}
	return out
}

// collection is its name, or none if it is not clear which text that is.
func (e entry) collection() (name string, created int64) {
	var texts []string
	for _, it := range e.StringMapData {
		if it.Href == "" && it.Timestamp == 0 { // also an empty one: it may be the name
			texts = append(texts, it.Value)
		}
		if it.Timestamp > 0 && (created == 0 || it.Timestamp < created) {
			created = it.Timestamp // the other is that of the last change
		}
	}
	if it, ok := e.StringMapData["Creation Time"]; ok {
		created = it.Timestamp
	}
	name = e.StringMapData["Name"].Value
	if name == "" && len(texts) == 1 {
		name = texts[0]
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
	for k, v := range s.Other {
		if strings.EqualFold(k, "collection") {
			k += " (field)"
		}
		meta.Set(ev, bundle.FixMetaMojibake(k), bundle.FixMetaMojibake(v))
	}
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
		post = fmt.Sprintf("%s|%d|%s", s.Post.Account, s.Post.Added, s.Post.Caption)
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%d|%q|%q", s.Created, s.Collection, post))
	ev.ExternalID = "collected:" + hex.EncodeToString(sum[:16])
	ev.Targets = []domain.Target{{Relation: domain.RelationSaved, TargetSource: sourceID, TargetExternalID: account, TargetURL: s.Post.Href}}
	return meta.One(ev), nil
}
