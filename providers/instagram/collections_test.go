package instagram

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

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
		"a post of nobody": {
			`[` + recipes + `,{"string_map_data":{"Name":{"href":"https://i.example/p/1"},"Added Time":{"timestamp":20}}}]`,
			[]string{"collection|Created the collection Recipes|10|", "collection|Added a post to Recipes|20|https://i.example/p/1"},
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

// The name of a collection is repeated with each of its posts.
func TestCollectionNameIsBounded(t *testing.T) {
	doc := `[{"title":"Collection","string_map_data":{"Name":{"value":"` + strings.Repeat("é", 1<<20) + `"}}}` +
		strings.Repeat(`,{"string_map_data":{"Name":{"value":"anna","href":"https://i.example/p/1"}}}`, 100) + `]`
	size := 0
	err := newCollections().Extract("saved_collections.json", strings.NewReader(doc), func(raw provider.RawRecord) error {
		if raw.Kind == collectedKind {
			size += len(raw.Payload)
		}
		return nil
	})
	if err != nil || size == 0 || size > 100*2*maxCollectionName {
		t.Errorf("err = %v, %d bytes of posts", err, size)
	}
}
