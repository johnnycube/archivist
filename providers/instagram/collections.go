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
	Nameless   string            `json:"nameless,omitempty"` // what tells one without a clear name from others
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
				in.Nameless = e.texts()
				return emit(raw)
			}
			header, all := *in, false
			header.Other, all = e.other(strListItem{Value: name, Timestamp: created})
			return emitFlat(header, all, raw, emit)
		case in != nil && e.isPost(word):
			post, all := in.with(e)
			return emitFlat(post, all, raw, emit)
		case e.Title != "" && (word == "" || e.Title == word):
			in = nil // perhaps a collection, too
		}
		return emit(raw) // neither, or a post before any collection
	})
}

// with is the collection with the post that e is; all says that it is all of e.
func (s saved) with(e entry) (_ saved, all bool) {
	post := e.post()
	s.Post = &post
	s.Other, all = e.other(strListItem{Value: post.Account, Href: post.Href, Timestamp: post.Added})
	if e.Title != "" {
		all = keepField(s.Other, titleKey(s.Other), e.Title) && all
	}
	return s, all
}

// emitFlat hands on a record of the flat form, and the whole one too if s is not
// all of it.
func emitFlat(s saved, all bool, raw provider.RawRecord, emit func(provider.RawRecord) error) error {
	if err := emitSaved(s, emit); err != nil {
		return err
	}
	if !all || hasMore(raw.Payload, flatRecord) {
		return emit(raw)
	}
	return nil
}

// texts is a hash of what the record says without its times: one of them is that
// of the last change.
func (e entry) texts() string {
	h := sha256.New()
	for _, k := range slices.Sorted(maps.Keys(e.StringMapData)) {
		for _, t := range []string{k, e.StringMapData[k].Value, e.StringMapData[k].Href} {
			_, _ = fmt.Fprintf(h, "%d|", len(t))
			_, _ = io.WriteString(h, t) // not a copy of all of them: they can be long
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// titleKey is where the title of a record goes, which can have a field "title".
func titleKey(other map[string]string) string {
	if _, taken := other["title"]; taken {
		return "title (of the record)"
	}
	return "title"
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
	c := saved{Created: e.Timestamp, Other: map[string]string{}}
	read := keepField(c.Other, "fbid", fbid(raw)) && !hasMore(raw.Payload, labelledRecord)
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

// fbid is the id of a record, a text or a number.
func fbid(raw provider.RawRecord) string {
	var id struct {
		FBID json.RawMessage `json:"fbid"`
	}
	if !decode(raw, &id) || string(id.FBID) == "null" {
		return ""
	}
	return strings.Trim(string(id.FBID), `"`)
}

func emitLabelledPosts(c saved, posts []meta.LabelValue, emit func(provider.RawRecord) error) (read bool, err error) {
	read = true
	for _, item := range posts {
		post, all := labelledPost(item)
		read = read && all
		if post.Href == "" && post.Account == "" {
			read = read && isEmptyLabel(item) && item.Title == ""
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
	all = keepField(post.other, "title", item.Title) && all
	owned := false
	for _, lv := range item.Dict {
		switch {
		case lv.Label == "URL" && post.Href == "":
			post.Href = meta.FirstNonEmpty(lv.Href, lv.Value)
			all = all && nothingBeside(lv, post.Href)
		case lv.Label == "Caption" && post.Caption == "":
			post.Caption = lv.Value
			all = all && nothingBeside(lv, lv.Value)
		case lv.Title == "Owner" && !owned:
			owned = true
			all = post.owner(lv.Dict) && all
			lv.Dict = nil
			all = all && isEmptyLabel(lv)
		case post.dated(lv):
			all = post.date(lv) && all
		default:
			all = all && isEmptyLabel(lv)
		}
	}
	return post, all
}

// dated tells whether the date of the post is better taken from lv: from any
// field if it has none, or from the one that says when it was added.
func (p *savedPost) dated(lv meta.LabelValue) bool {
	const added = "Added"
	return lv.TimestampValue > 0 &&
		(p.Added == 0 || strings.HasPrefix(lv.Label, added) && !strings.HasPrefix(p.other["date"], added))
}

// date takes the date from lv; all says that this is all there is.
func (p *savedPost) date(lv meta.LabelValue) (all bool) {
	all = p.Added == 0
	p.Added, lv.TimestampValue = lv.TimestampValue, 0
	delete(p.other, "date")
	return keepField(p.other, "date", lv.Label) && all && isEmptyLabel(lv) // which one that is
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
		all = keepField(p.other, "owner", known["Name"]) && all
	}
	return keepField(p.other, "owner_url", known["URL"]) && all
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
	_, added := e.StringMapData["Added Time"]
	if _, created := e.StringMapData["Creation Time"]; created && !added {
		return true
	}
	return !added && e.link().Href == "" && e.Title != "" && (word == "" || e.Title == word)
}

// isPost holds without a link too: the post may be gone.
func (e entry) isPost(word string) bool {
	_, added := e.StringMapData["Added Time"]
	if word != "" && e.Title == word && !added {
		return false // rather a collection, with a link
	}
	return e.link().Href != "" || (added || e.Title == "" || word != "" && e.Title != word) && e.StringMapData["Name"].Value != ""
}

// link is the field with the link; its value is the name of the account.
func (e entry) link() strListItem {
	if it := e.StringMapData["Name"]; it.Href != "" {
		return it
	}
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

// The other fields of a record that its event has, which are metadata.
const (
	maxOtherFields = 50
	maxOtherText   = 4 << 10 // of one, as JSON: all of them are less than domain.Event.Capped takes
)

// other is what the record says beside the name, the link and the time that were
// read; all is false if there is more than an event has.
func (e entry) other(read strListItem) (out map[string]string, all bool) {
	out, all = map[string]string{}, true
	for _, k := range slices.Sorted(maps.Keys(e.StringMapData)) {
		it := e.StringMapData[k]
		if it.Value != "" && it.Value != read.Value {
			all = keepField(out, k, it.Value) && all
		}
		if it.Href != "" && it.Href != read.Href {
			all = keepField(out, k+" (link)", it.Href) && all
		}
		if it.Timestamp != 0 && it.Timestamp != read.Timestamp {
			all = keepField(out, k+" (time)", time.Unix(it.Timestamp, 0).UTC().Format(time.RFC3339)) && all
		}
		if !all {
			break
		}
	}
	return out, all
}

// keepField is false if there is no room for the field, or another of its name.
// One without a value is left out.
func keepField(fields map[string]string, k, v string) bool {
	if v == "" {
		return true
	}
	if _, taken := fields[k]; taken || len(fields) >= maxOtherFields || len(k)+len(v) > maxOtherText {
		return false
	}
	if b, err := json.Marshal([]string{k, v}); err != nil || len(b) > maxOtherText {
		return false
	}
	fields[k] = v
	return true
}

// collection is its name, or none if it is not clear which text that is.
func (e entry) collection() (name string, created int64) {
	var texts []string
	for _, it := range e.StringMapData {
		if it.Href == "" && (it.Timestamp == 0 || it.Value != "") { // also an empty one: it may be the name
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
	sum := sha256.Sum256(fmt.Appendf(nil, "%d|%q|%q", s.Created, meta.FirstNonEmpty(s.Collection, s.Nameless), post))
	ev.ExternalID = "collected:" + hex.EncodeToString(sum[:16])
	ev.Targets = []domain.Target{{Relation: domain.RelationSaved, TargetSource: sourceID, TargetExternalID: account, TargetURL: s.Post.Href}}
	return meta.One(ev), nil
}
