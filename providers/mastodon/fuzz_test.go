package mastodon

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/archivetest"
	"github.com/johnnycube/archivist/internal/bundle"
	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

// recorder wraps the provider so the importer hands us every RawRecord the
// extractors produce from the fixtures: those are the fuzz seeds.
type recorder struct {
	*Provider
	raws []provider.RawRecord
}

func (r *recorder) Normalize(ctx context.Context, raw provider.RawRecord) ([]domain.Event, error) {
	r.raws = append(r.raws, raw)
	return r.Provider.Normalize(ctx, raw)
}

func seedRecords(f *testing.F) []provider.RawRecord {
	f.Helper()
	zipPath := filepath.Join(f.TempDir(), "seed.zip")
	if err := archivetest.ZipDir("testdata", zipPath); err != nil {
		f.Fatal(err)
	}
	rec := &recorder{Provider: New()}
	if _, err := bundle.NewImporter(rec).ImportZip(context.Background(), zipPath, func(domain.Event) error { return nil }); err != nil {
		f.Fatal(err)
	}
	return rec.raws
}

// checkEvents enforces the never-drop contract: a record of any shape yields at
// least one event with a stable id and a declared type, and nothing panics.
func checkEvents(t *testing.T, p *Provider, evs []domain.Event, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("Normalize returned an error (import would abort): %v", err)
	}
	if len(evs) == 0 {
		t.Fatal("Normalize dropped the record")
	}
	declared := map[string]domain.Category{}
	for _, d := range p.Descriptor().EventTypes {
		declared[d.Type] = d.Category
	}
	for _, ev := range evs {
		if ev.ExternalID == "" || ev.SourceID != sourceID {
			t.Errorf("event without id/source: %+v", ev)
		}
		if cat, ok := declared[ev.Type]; !ok || cat != ev.Category {
			t.Errorf("undeclared type/category %q/%q", ev.Type, ev.Category)
		}
	}
}

func FuzzNormalize(f *testing.F) {
	for _, raw := range seedRecords(f) {
		f.Add(raw.Kind, raw.Payload)
	}
	f.Add("activity", []byte(`{"type":"Create","to":"as:Public","object":{"id":"x","content":"<p>hi","attachment":[{"url":"../a"}],"oneOf":[{"name":"a","replies":{"totalItems":"x"}}]}}`))
	f.Add("activity", []byte(`{"type":"Announce","object":{"id":"https://x.example/1"}}`))
	f.Add("activity", []byte(`not json`))
	f.Add("like", []byte(`"https://x.example/1"`))
	f.Add("bookmark", []byte(`null`))
	f.Add("profile", []byte(`{"id":5,"preferredUsername":"a","icon":{"url":"avatar.png"}}`))
	f.Add(bundle.SkippedArrayKind, []byte(`[]`))
	f.Add("", []byte(``))

	p := New()
	f.Fuzz(func(t *testing.T, kind string, payload []byte) {
		evs, err := p.Normalize(context.Background(), provider.RawRecord{Kind: kind, Payload: payload, Member: "outbox.json"})
		checkEvents(t, p, evs, err)
	})
}

func FuzzExtract(f *testing.F) {
	f.Add("outbox.json", `{"@context":["a",{"b":"c"}],"orderedItems":[{"type":"Create","object":{"id":"s","content":"<p>x</p>"}},1,"two",null]}`)
	f.Add("likes.json", `{"orderedItems":["https://x.example/1",{"id":"https://x.example/2"},7]}`)
	f.Add("bookmarks.json", `{"items":["elsewhere"],"orderedItems":[]}`)
	f.Add("actor.json", `{"id":"https://x.example/users/a","summary":"<p>b</p>","attachment":[{"name":"n","value":"v"}]}`)
	f.Add("actor.json", `[1,2]`)
	f.Add("outbox.json", ``)
	f.Add("outbox.json", `{"orderedItems":[`)

	p := New()
	f.Fuzz(func(t *testing.T, member, data string) {
		for _, ex := range p.Extractors() {
			if !ex.Match(member) {
				continue
			}
			_ = ex.Extract(member, strings.NewReader(data), func(raw provider.RawRecord) error {
				raw.Member = member
				evs, err := p.Normalize(context.Background(), raw)
				checkEvents(t, p, evs, err)
				return nil
			})
		}
	})
}
