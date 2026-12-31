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

const collectedKind = "collected"

// maxCollectionName bounds what every record of a collection repeats.
const maxCollectionName = 1000

// collections reads saved/saved_collections.json. It is a flat list, in which
// the record of a collection is followed by those of the posts in it:
//
//	{"title": "Collection", "string_map_data": {"Name": {"value": "Recipes"}, "Creation Time": {…}}}
//	{"string_map_data": {"Name": {"value": "<account>", "href": "<post>"}, "Added Time": {…}}}
//
// so each post is given the collection it was read in. Newer exports have one
// record for a collection with all of its posts (see normalizeCollection).
type collections struct{ meta.Arrays }

func newCollections() collections {
	return collections{meta.Arr("collection", meta.BaseIs("saved_collections.json"), "saved_saved_collections")}
}

// collected is a post of a collection.
type collected struct {
	Collection string `json:"collection"`
	Created    int64  `json:"created"`
	Entry      entry  `json:"entry"`
}

func (c collections) Extract(member string, r io.Reader, emit func(provider.RawRecord) error) error {
	var in *collected
	return c.Arrays.Extract(member, r, func(raw provider.RawRecord) error {
		var e entry
		if raw.Kind != "collection" || json.Unmarshal(raw.Payload, &e) != nil || len(e.StringMapData) == 0 {
			return emit(raw)
		}
		if !e.isCollected() {
			name, created := e.collection()
			if len(name) > maxCollectionName {
				name = strings.ToValidUTF8(name[:maxCollectionName], "")
			}
			in = &collected{Collection: name, Created: created}
			return emit(raw)
		}
		if in == nil { // a post before any collection
			return emit(raw)
		}
		b, err := json.Marshal(collected{Collection: in.Collection, Created: in.Created, Entry: e})
		if err != nil {
			return err
		}
		return emit(meta.Rec(collectedKind, b))
	})
}

// isCollected tells a post from a collection: it has a link, or, if it is
// gone, the date it was added. The names of the fields may be translated.
func (e entry) isCollected() bool {
	_, added := e.StringMapData["Added Time"]
	return added || e.post().Href != ""
}

// post is the field with the link, and the name of the account.
func (e entry) post() strListItem {
	for _, k := range slices.Sorted(maps.Keys(e.StringMapData)) {
		if it := e.StringMapData[k]; it.Href != "" {
			return it
		}
	}
	return e.StringMapData["Name"]
}

func (e entry) collection() (name string, created int64) {
	name = e.StringMapData["Name"].Value
	for _, k := range slices.Sorted(maps.Keys(e.StringMapData)) {
		name = meta.FirstNonEmpty(name, e.StringMapData[k].Value)
	}
	if it, ok := e.StringMapData["Creation Time"]; ok {
		return name, it.Timestamp
	}
	return name, timed(e.StringMapData).Timestamp
}

func decode(raw provider.RawRecord, v any) bool { return json.Unmarshal(raw.Payload, v) == nil }

func normalizeCollected(base domain.Event, raw provider.RawRecord) ([]domain.Event, error) {
	var c collected
	if !decode(raw, &c) {
		return unknown(raw), nil
	}
	post := c.Entry.post()
	added, ok := c.Entry.StringMapData["Added Time"]
	if !ok {
		added = timed(c.Entry.StringMapData)
	}
	if post.Href == "" && post.Value == "" {
		return unknown(raw), nil
	}
	return meta.One(collectedEvent(base, c.Collection, c.Created, ref{name: post.Value, href: post.Href, ts: added.Timestamp})), nil
}

// normalizeCollection maps the record of a collection, and in the newer form,
// {"label_values": [{"label": "Name", …}, {"title": "Media", "dict": [{"dict": [{"label": "URL", …}, …]}, …]}]},
// the posts it holds.
func normalizeCollection(base domain.Event, raw provider.RawRecord) ([]domain.Event, error) {
	var e entry
	if !decode(raw, &e) || len(e.StringMapData) > 0 && e.isCollected() {
		return unknown(raw), nil
	}
	name, created := e.collection()
	if len(e.LabelValues) > 0 {
		name, created = topLabel(e.LabelValues, "Name"), e.Timestamp
	}
	if name == "" {
		return unknown(raw), nil
	}
	ev := collectionEvent(base, name)
	ev.OccurredAt = meta.UnixSec(created)
	ev.Title = "Created the collection " + bundle.FixMetaMojibake(name)
	ev.ExternalID = meta.ID("collection", created, name)
	events := meta.One(ev)

	unread := false
	for _, group := range e.LabelValues {
		if len(group.Dict) == 0 {
			continue
		}
		for _, item := range group.Dict {
			r := ref{
				name: meta.FirstNonEmpty(meta.LabelFind(item.Dict, "Username"), meta.LabelFind(item.Dict, "Name")),
				href: labelledURL(item.Dict),
				ts:   item.TimestampValue,
			}
			if group.Title != "Media" || r.href == "" {
				unread = true
				continue
			}
			events = append(events, collectedEvent(base, name, created, r))
		}
	}
	if unread {
		events = append(events, unknown(raw)...)
	}
	return events, nil
}

func topLabel(lvs []meta.LabelValue, label string) string {
	for _, lv := range lvs {
		if lv.Label == label {
			return lv.Value
		}
	}
	return ""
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

// collectionEvent has metadata of its own: a record can become many events.
func collectionEvent(base domain.Event, name string) domain.Event {
	ev := base
	ev.Type, ev.Category = "instagram.collection", domain.CategorySave
	ev.Metadata = map[string]any{}
	meta.Set(ev, "collection", bundle.FixMetaMojibake(name))
	return ev
}

// collectedEvent is not the instagram.save of the post, which saved_posts.json
// has as well: a post can be in several collections.
func collectedEvent(base domain.Event, name string, created int64, r ref) domain.Event {
	ev := collectionEvent(base, name)
	ev.OccurredAt = meta.UnixSec(r.ts)
	ev.Title = "Added a post"
	if r.name != "" {
		ev.Title += " by " + bundle.FixMetaMojibake(r.name)
	}
	ev.Title += " to " + meta.FirstNonEmpty(bundle.FixMetaMojibake(name), "a collection")
	// Not meta.ID: its 32 bits are too few for the posts of one collection.
	sum := sha256.Sum256(fmt.Appendf(nil, "%d|%q|%q", created, name, meta.FirstNonEmpty(r.href, r.name)))
	ev.ExternalID = "collected:" + hex.EncodeToString(sum[:16])
	ev.Targets = []domain.Target{{Relation: domain.RelationSaved, TargetSource: sourceID, TargetExternalID: r.name, TargetURL: r.href}}
	return ev
}
