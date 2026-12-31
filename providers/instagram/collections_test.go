package instagram

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

// readCollections gives "type|title|time|link" of the events of a file.
func readCollections(t *testing.T, doc string) (events, ids []string) {
	t.Helper()
	p := New()
	err := newCollections().Extract("saved/saved_collections.json", strings.NewReader(doc), func(raw provider.RawRecord) error {
		raw.Member = "saved/saved_collections.json"
		evs, err := p.Normalize(context.Background(), raw)
		for _, ev := range evs {
			link := ""
			if len(ev.Targets) > 0 {
				link = ev.Targets[0].TargetURL
			}
			at := int64(0)
			if !ev.OccurredAt.IsZero() {
				at = ev.OccurredAt.Unix()
			}
			events = append(events, fmt.Sprintf("%s|%s|%d|%s", strings.TrimPrefix(ev.Type, "instagram."), ev.Title, at, link))
			ids = append(ids, ev.ExternalID)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return events, ids
}

func TestCollections(t *testing.T) {
	const (
		recipes = `{"title":"Collection","string_map_data":{"Name":{"value":"Recipes"},"Creation Time":{"timestamp":10},"Update Time":{"timestamp":99}}}`
		post    = `{"string_map_data":{"Name":{"value":"anna","href":"https://i.example/p/1"},"Added Time":{"timestamp":20}}}`
	)
	for name, tc := range map[string]struct {
		doc  string
		want []string
	}{
		"in two collections": {
			`{"saved_saved_collections":[` + recipes + `,` + post + `,` + strings.ReplaceAll(recipes, "Recipes", "Caf\u00c3\u00a9s") + `,` + post + `]}`,
			[]string{
				"collection|Created the collection Recipes|10|", "collection|Added a post by anna to Recipes|20|https://i.example/p/1",
				"collection|Created the collection Cafés|10|", "collection|Added a post by anna to Cafés|20|https://i.example/p/1",
			},
		},
		"translated names": {
			`{"saved_saved_collections":[{"title":"Sammlung","string_map_data":{"Titel":{"value":"Rezepte"},"Erstellt":{"timestamp":10}}},` +
				`{"string_map_data":{"Titel":{"value":"anna","href":"https://i.example/p/1"},"Am":{"timestamp":20}}}]}`,
			[]string{"collection|Created the collection Rezepte|10|", "collection|Added a post by anna to Rezepte|20|https://i.example/p/1"},
		},
		"translated, with a change and a post that is gone": {
			`[{"title":"Sammlung","string_map_data":{"Name":{"value":"Rezepte"},"Aktualisiert":{"timestamp":30},"Erstellt":{"timestamp":10}}},` +
				`{"title":"","string_map_data":{"Name":{"value":"gone"},"Am":{"timestamp":13}}},{"string_map_data":{"Name":{"value":"bo","href":"https://i.example/p/1"},"Am":{"timestamp":20}}}]`,
			[]string{"collection|Created the collection Rezepte|10|", "collection|Added a post by gone to Rezepte|13|", "collection|Added a post by bo to Rezepte|20|https://i.example/p/1"},
		},
		"two of one account are gone": {
			`[` + recipes + `,{"string_map_data":{"Name":{"value":"gone"},"Added Time":{"timestamp":30}}},{"string_map_data":{"Name":{"value":"gone"},"Added Time":{"timestamp":40}}}]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Added a post by gone to Recipes|30|", "collection|Added a post by gone to Recipes|40|"},
		},
		"below a collection that cannot be read": {
			`[` + recipes + `,{"title":"Collection","string_map_data":{"Name":{"value":"B"},"Creation Time":{"timestamp":"11"}}},` + post + `]`,
			[]string{"collection|Created the collection Recipes|10|", "unknown", "unknown"},
		},
		"a post of nobody": {
			`[` + recipes + `,{"string_map_data":{"Name":{"href":"https://i.example/p/1"},"Added Time":{"timestamp":20}}}]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Added a post to Recipes|20|https://i.example/p/1"},
		},
		"two texts": {
			`[{"title":"Sammlung","string_map_data":{"Titel":{"value":"Rezepte"},"Beschreibung":{"value":"lecker"},"Erstellt":{"timestamp":10}}},` + post + `]`,
			[]string{"unknown", "collection|Added a post by anna to a collection|20|https://i.example/p/1"},
		},
		"a post with a title is gone": {
			`[` + recipes + `,{"title":"gone","string_map_data":{"Name":{"value":"gone"},"Added Time":{"timestamp":15}}},` + post + `]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Added a post by gone to Recipes|15|", "collection|Added a post by anna to Recipes|20|https://i.example/p/1"},
		},
		"below a collection of nothing": {
			`[` + recipes + `,{"title":"Collection","string_map_data":{}},` + post + `]`,
			[]string{"collection|Created the collection Recipes|10|", "unknown", "unknown"},
		},
		"one record, with media": {
			`[{"timestamp":10,"media":[{"uri":"a.jpg"}],"label_values":[{"label":"Name","value":"Recipes"}]}]`,
			[]string{"collection|Created the collection Recipes|10|", "unknown"},
		},
		"an empty text and another": {
			`[{"title":"Sammlung","string_map_data":{"Titel":{"value":""},"Beschreibung":{"value":"lecker"},"Erstellt":{"timestamp":10}}}]`,
			[]string{"unknown"},
		},
		"translated, a post with a title is gone": {
			`[{"title":"Sammlung","string_map_data":{"Name":{"value":"Rezepte"},"Erstellt":{"timestamp":10}}},{"title":"bob","string_map_data":{"Name":{"value":"bob"},"Am":{"timestamp":15}}},` + post + `]`,
			[]string{"collection|Created the collection Rezepte|10|", "collection|Added a post by bob to Rezepte|15|", "collection|Added a post by anna to Rezepte|20|https://i.example/p/1"},
		},
		"a collection with a link": {
			`[` + recipes + `,{"title":"Collection","string_map_data":{"Name":{"value":"B","href":"https://i.example/b"},"Creation Time":{"timestamp":11}}},` + post + `]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Created the collection B|11|", "collection|Added a post by anna to B|20|https://i.example/p/1"},
		},
		"more than the fields": {
			`[` + recipes + `,{"title":"","media":[{"uri":"x.jpg"}],"string_map_data":{"Name":{"value":"anna","href":"https://i.example/p/1"},"Added Time":{"timestamp":20}}}]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Added a post by anna to Recipes|20|https://i.example/p/1", "unknown"},
		},
		"one record, a link beside a text": {
			`[{"timestamp":10,"label_values":[{"label":"Name","value":"Recipes"},{"title":"Media","dict":[{"dict":[{"label":"URL","value":"https://i.example/p/1"},{"label":"Caption","value":"c","href":"https://x"}]}]}]}]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Added a post to Recipes|0|https://i.example/p/1", "unknown"},
		},
		"translated, a collection with a link": {
			`[{"title":"Sammlung","string_map_data":{"Name":{"value":"A"},"Erstellt":{"timestamp":10}}},{"title":"Sammlung","string_map_data":{"Name":{"value":"B","href":"l"},"Erstellt":{"timestamp":11}}},` + post + `]`,
			[]string{"collection|Created the collection A|10|", "unknown", "unknown"},
		},
		"a post with the date of its creation": {
			`[` + recipes + `,{"string_map_data":{"Name":{"value":"anna","href":"https://i.example/p/1"},"Creation Time":{"timestamp":5},"Added Time":{"timestamp":20}}}]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Added a post by anna to Recipes|20|https://i.example/p/1"},
		},
		"two without a name": {
			`[{"title":"Collection","string_map_data":{"Name":{"value":""},"Creation Time":{}}},` + post + `,{"title":"Collection","string_map_data":{"Creation Time":{}}},` + post + `]`,
			[]string{"unknown", "collection|Added a post by anna to a collection|20|https://i.example/p/1", "unknown", "collection|Added a post by anna to a collection|20|https://i.example/p/1"},
		},
		"one record, two dates of a post": {
			`[{"timestamp":10,"label_values":[{"label":"Name","value":"Recipes"},{"title":"Media","dict":[{"dict":[{"label":"URL","value":"https://i.example/p/1"},{"label":"Creation time","timestamp_value":5},{"label":"Added time","timestamp_value":20}]}]}]}]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Added a post to Recipes|20|https://i.example/p/1", "unknown"},
		},
		"one record, the time of a post": {
			`[{"timestamp":10,"label_values":[{"label":"Name","value":"Recipes"},{"title":"Media","dict":[{"timestamp_value":7,"dict":[{"label":"URL","value":"https://i.example/p/1"}]}]}]}]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Added a post to Recipes|7|https://i.example/p/1"},
		},
		"a text with a time": {
			`[{"title":"Sammlung","string_map_data":{"Titel":{"value":"Rezepte","timestamp":5},"Beschreibung":{"value":"lecker"},"Erstellt":{"timestamp":10}}}]`,
			[]string{"unknown"},
		},
		"a post with a link to its account": {
			`[` + recipes + `,{"string_map_data":{"Account":{"value":"a","href":"https://i.example/anna"},"Name":{"value":"anna","href":"https://i.example/p/1"},"Added Time":{"timestamp":20}}}]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Added a post by anna to Recipes|20|https://i.example/p/1"},
		},
		"no collection yet":    {`[` + post + `]`, []string{"unknown"}},
		"no name":              {`[{"title":"Collection","string_map_data":{"Creation Time":{"timestamp":10}}},` + post + `]`, []string{"unknown", "collection|Added a post by anna to a collection|20|https://i.example/p/1"}},
		"neither name or link": {`[` + recipes + `,{"string_map_data":{"Added Time":{"timestamp":20}}}]`, []string{"collection|Created the collection Recipes|10|", "unknown"}},
		"another shape":        {`[{"name":"Recipes"}, 7]`, []string{"unknown", "unknown"}},
		"one record for a collection": {
			`[{"timestamp":10,"media":[],"fbid":"1","label_values":[{"label":"Name","value":"Recipes"},{"title":"Media","dict":[` +
				`{"title":"","dict":[{"label":"URL","value":"https://i.example/p/1","href":"https://i.example/p/1"},{"title":"Owner","dict":[{"dict":[{"label":"URL","value":"https://i.example/anna"},{"label":"Name","value":"Anna A."},{"label":"Username","value":"anna"}]}]}]},` +
				`{"dict":[{"label":"URL","value":"https://i.example/p/2"}]}]}]}]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Added a post by anna to Recipes|0|https://i.example/p/1", "collection|Added a post to Recipes|0|https://i.example/p/2"},
		},
		"one record, posts without a link": {
			`[{"timestamp":10,"label_values":[{"label":"Name","value":"Recipes"},{"label":"Description","value":""},{"title":"Media","dict":[{},` +
				`{"dict":[{"label":"Caption","value":"one"},{"title":"Owner","dict":[{"dict":[{"label":"Username","value":"anna"}]}]}]},` +
				`{"dict":[{"label":"Caption","value":"two"},{"label":"Added time","timestamp_value":20},{"title":"Owner","dict":[{"dict":[{"label":"Username","value":"anna"}]}]}]}]}]}]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Added a post by anna to Recipes|0|", "collection|Added a post by anna to Recipes|20|"},
		},
		"one record, an unknown date": {
			`[{"timestamp":10,"label_values":[{"label":"Name","value":"Recipes"},{"label":"Update time","timestamp_value":99}]}]`,
			[]string{"collection|Created the collection Recipes|10|", "unknown"},
		},
		"one record, an unknown link": {
			`[{"timestamp":10,"label_values":[{"label":"Name","value":"Recipes"},{"label":"Cover","href":"https://c"}]}]`,
			[]string{"collection|Created the collection Recipes|10|", "unknown"},
		},
		"one record, more of a post": {
			`[{"timestamp":10,"label_values":[{"label":"Name","value":"Recipes"},{"title":"Media","dict":[{"dict":[{"label":"URL","value":"https://i.example/p/1"},{"label":"Location","value":"Paris"}]}]}]}]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Added a post to Recipes|0|https://i.example/p/1", "unknown"},
		},
		"one record, not all of it known": {
			`[{"timestamp":10,"label_values":[{"label":"Name","value":"Recipes"},{"title":"Collaborators","dict":[{"dict":[{"label":"Name","value":"Bo"}]}]}]}]`,
			[]string{"collection|Created the collection Recipes|10|", "unknown"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, ids := readCollections(t, tc.doc)
			for i, ev := range got {
				if strings.HasPrefix(ev, "unknown|") {
					got[i] = "unknown"
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
			slices.Sort(ids)
			if len(slices.Compact(ids)) != len(got) {
				t.Errorf("ids are not unique: %q", ids)
			}
		})
	}
}

func TestCollectionKeepsOtherFields(t *testing.T) {
	for doc, want := range map[string][]string{
		`[{"title":"Collection","string_map_data":{"Name":{"value":"R"},"Creation Time":{"timestamp":1},"Update Time":{"timestamp":99},"Description":{"value":"Caf\u00c3\u00a9"},"Collection":{"value":"x"}}},` +
			`{"title":"T","string_map_data":{"Name":{"value":"anna","href":"https://i.example/p/1"},"Note":{"value":"n","href":"https://n"}}}]`: {
			"map[Collection (field):x Description:Café Update Time (time):1970-01-01T00:01:39Z collection:R]",
			"map[Note:n Note (link):https://n collection:R title:T]",
		},
		`[{"timestamp":10,"fbid":"17","label_values":[{"label":"Name","value":"R"},{"title":"Media","dict":[{"dict":[{"label":"URL","value":"https://i.example/p/1"},{"label":"Creation time","timestamp_value":5},` +
			`{"title":"Owner","dict":[{"dict":[{"label":"URL","value":"https://i.example/anna"},{"label":"Name","value":"Anna A."},{"label":"Username","value":"anna"}]}]}]}]}]}]`: {
			"map[collection:R fbid:17]",
			"map[collection:R date:Creation time owner:Anna A. owner_url:https://i.example/anna]",
		},
	} {
		var got []string
		err := newCollections().Extract("saved_collections.json", strings.NewReader(doc), func(raw provider.RawRecord) error {
			evs, err := New().Normalize(context.Background(), raw)
			for _, ev := range evs {
				got = append(got, fmt.Sprint(ev.Metadata))
			}
			return err
		})
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%q, %v; want %q", got, err, want)
		}
	}
}

// The time of the last change is not in the id of a post.
func TestPostsOfANamelessCollectionKeepTheirID(t *testing.T) {
	const doc = `[{"title":"Collection","string_map_data":{"Text":{"value":""},"Creation Time":{"timestamp":1},"Update Time":{"timestamp":50}}},` +
		`{"string_map_data":{"Name":{"value":"anna","href":"https://i.example/p/1"},"Added Time":{"timestamp":20}}}]`
	_, a := readCollections(t, doc)
	_, b := readCollections(t, strings.ReplaceAll(doc, "50", "51"))
	if len(a) != 2 || len(b) != 2 || a[1] != b[1] || len(a[1]) != len("collected:")+32 {
		t.Errorf("%q, %q", a, b)
	}
}

// What is too long for the metadata of an event keeps the record.
func TestLongFieldsOfACollection(t *testing.T) {
	var fields strings.Builder
	for i := range 40 {
		fmt.Fprintf(&fields, `,"f%d":{"value":"%s"}`, i, strings.Repeat("<", 4000))
	}
	long := strings.Repeat("x", 300_000)
	flat := `[{"title":"Collection","string_map_data":{"Name":{"value":"R"},"Creation Time":{"timestamp":1}%s}},{%s"string_map_data":{"Name":{"value":"a","href":"h"}}}]`
	labelled := `[{"timestamp":1,%s"label_values":[{"label":"Name","value":"R"},{"title":"Media","dict":[{%s"dict":[{"label":"URL","value":"u"}%s]}]}]}]`
	for _, doc := range []string{
		fmt.Sprintf(flat, fields.String(), ""),
		fmt.Sprintf(flat, "", `"title":"`+long+`",`),
		fmt.Sprintf(labelled, `"fbid":"`+long+`",`, "", ""),
		fmt.Sprintf(labelled, "", `"title":"`+long+`",`, ""),
		fmt.Sprintf(labelled, "", "", `,{"label":"`+long+`","timestamp_value":5}`),
		fmt.Sprintf(labelled, "", "", `,{"title":"Owner","dict":[{"label":"URL","value":"`+long+`"}]}`),
		fmt.Sprintf(labelled, "", "", `,{"title":"Owner","dict":[{"label":"Username","value":"a"},{"label":"Name","value":"`+long+`"}]}`),
	} {
		kinds := map[string]int{}
		err := newCollections().Extract("saved_collections.json", strings.NewReader(doc), func(raw provider.RawRecord) error {
			kinds[raw.Kind]++
			if raw.Kind != savedKind {
				return nil
			}
			evs, err := New().Normalize(context.Background(), raw)
			for _, ev := range evs {
				if _, cut := ev.Capped(); cut {
					t.Errorf("%.80s: metadata is cut", doc)
				}
			}
			return err
		})
		if err != nil || kinds[savedKind] != 2 || len(kinds) != 2 {
			t.Errorf("%.80s: %v, %v", doc, kinds, err)
		}
	}
}

// A record with anything in a field that is not known, at any level, is kept as
// a whole; one where such fields are empty is not.
func TestUnknownFieldsOfACollection(t *testing.T) {
	const url = `{"label":"URL","value":"https://i.example/p/1"}`
	flat := func(name, record string) string {
		return `[{"title":"Collection","string_map_data":{"Name":{"value":"R"},"Creation Time":{"timestamp":1}}},{` + record + `"string_map_data":{"Name":{"value":"a","href":"h"` + name + `}}}]`
	}
	labelled := func(collection, item, post string) string {
		return `[{"timestamp":1,"label_values":[{"label":"Name","value":"R"}` + collection + `,{"title":"Media","dict":[{` + item + `"dict":[` + url + post + `]}]}]}]`
	}
	for doc, unread := range map[string]bool{
		flat(``, ``): false,
		flat(`,"x":"","y":null`, `"media":[{}],`): false,
		flat(`,"x":"LOST"`, ``):                   true,
		flat(``, `"x":[{"y":1}],`):                true,
		labelled(``, ``, ``):                      false,
		labelled(``, `"fbid":"",`, `,{"label":"Is private","boolean_value":false,"vec":[],"media":[{"uri":""}]}`): false,
		labelled(`,{"label":"Collaborators","vec":[{"value":"LOST"}]}`, ``, ``):                                   true,
		labelled(``, `"fbid":"LOST",`, ``):                                                                                                    true,
		labelled(``, ``, `,{"label":"Hashtags","vec":[{"value":"LOST"}]}`):                                                                    true,
		labelled(``, ``, `,{"label":"Is private","boolean_value":true}`):                                                                      true,
		labelled(``, `"value":"LOST",`, ``):                                                                                                   true,
		labelled(``, ``, `,{"title":"Owner","dict":[{"label":"Bio","value":"LOST"}]}`):                                                        true,
		labelled(``, ``, `,{"title":"Owner","dict":[{"label":"Name","value":"b","href":"LOST"}]}`):                                            true,
		labelled(`,{"title":"Media","dict":[{"title":"LOST"}]}`, ``, ``):                                                                      true,
		strings.Replace(labelled(``, ``, ``), `"value":"R"`, `"value":"R","href":"LOST"`, 1):                                                  true,
		strings.Replace(labelled(``, `"title":"LOST",`, ``), url, ``, 1):                                                                      true,
		labelled(``, ``, `,{"title":"Owner","value":"LOST"}`):                                                                                 true,
		labelled(``, ``, `,{"title":"Owner","dict":[{"label":"URL","value":"u"}]},{"title":"Owner","dict":[{"label":"URL","value":"LOST"}]}`): true,
	} {
		events, _ := readCollections(t, doc)
		got := slices.ContainsFunc(events, func(ev string) bool { return strings.HasPrefix(ev, "unknown|") })
		if got != unread || len(events) < 2 {
			t.Errorf("%s\n%q", doc, events)
		}
	}
}

// What a post is known by, and what it shows.
func TestPostOfACollection(t *testing.T) {
	post := func(caption string, created, added int64) domain.Event {
		b, err := json.Marshal(saved{Collection: "R", Created: created, Post: &savedPost{Account: "Caf\u00c3\u00a9", Added: added, Caption: caption}})
		if err != nil {
			t.Fatal(err)
		}
		evs, err := New().Normalize(context.Background(), provider.RawRecord{Kind: savedKind, Payload: b})
		if err != nil || len(evs) != 1 {
			t.Fatalf("%+v, %v", evs, err)
		}
		return evs[0]
	}
	ev := post("one \u00c3\u00a9", 1, 2)
	if ev.Body != "one é" || ev.Title != "Added a post by Café to R" || ev.ExternalID != post("one \u00c3\u00a9", 1, 2).ExternalID {
		t.Errorf("%+v", ev)
	}
	for _, other := range []domain.Event{post("two", 1, 2), post("one \u00c3\u00a9", 3, 2), post("one \u00c3\u00a9", 1, 3)} {
		if other.ExternalID == ev.ExternalID {
			t.Errorf("the same id as %+v", other)
		}
	}
}

// Of many or long fields an event has only some, and the record is kept.
func TestManyFieldsOfACollection(t *testing.T) {
	var many strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&many, `,"f%d":{"value":"v%d"}`, i, i)
	}
	for name, fields := range map[string]string{"many": many.String(), "long": `,"` + strings.Repeat("x", 1<<20) + `":{"value":"a","timestamp":3}`} {
		doc := `[{"title":"Collection","string_map_data":{"Name":{"value":"R"},"Creation Time":{"timestamp":2}` + fields + `}}]`
		size, whole := 0, 0
		err := newCollections().Extract("saved_collections.json", strings.NewReader(doc), func(raw provider.RawRecord) error {
			if raw.Kind == savedKind {
				size += len(raw.Payload)
			} else {
				whole++
			}
			return nil
		})
		if err != nil || size == 0 || size > 4000 || whole != 1 {
			t.Errorf("%s: %d bytes, %d whole records, %v", name, size, whole, err)
		}
	}
}

// The name of a collection is repeated with each of its posts, and a record
// with many posts is not turned into all of their events at once.
func TestCollectionNameIsBounded(t *testing.T) {
	name := strings.Repeat("é", 1<<20)
	for form, doc := range map[string]string{
		"flat": `[{"title":"Collection","string_map_data":{"Name":{"value":"` + name + `"}}}` +
			strings.Repeat(`,{"string_map_data":{"Name":{"value":"anna","href":"https://i.example/p/1"}}}`, 100) + `]`,
		"labelled": `[{"label_values":[{"label":"Name","value":"` + name + `"},{"title":"Media","dict":[{}` +
			strings.Repeat(`,{"dict":[{"label":"URL","value":"https://i.example/p/1"}]}`, 100) + `]}]}]`,
	} {
		t.Run(form, func(t *testing.T) { boundedCollection(t, doc) })
	}
}

const maxRepeated = 2000 // bytes of the name in a record or a title

func boundedCollection(t *testing.T, doc string) {
	t.Helper()
	p, posts := New(), 0
	err := newCollections().Extract("saved_collections.json", strings.NewReader(doc), func(raw provider.RawRecord) error {
		if raw.Kind != savedKind {
			return nil
		}
		posts++
		evs, err := p.Normalize(context.Background(), raw)
		if len(evs) != 1 || len(evs[0].Title) > maxRepeated || len(raw.Payload) > maxRepeated {
			t.Errorf("%d events from a record of %d bytes; want a small one", len(evs), len(raw.Payload))
		}
		return err
	})
	if err != nil || posts != 101 {
		t.Errorf("err = %v, %d records; want the collection and 100 posts", err, posts)
	}
}
