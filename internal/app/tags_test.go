package app_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

func TestNormalizeTags(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []string
		want string
	}{
		{"none", nil, "[]"},
		{"trimmed, lower case, sorted, once", []string{"  Holiday ", "to   READ", "holiday", "Ärger"}, "[holiday to read ärger]"},
		{"a line break is white space", []string{"a\nb\t c"}, "[a b c]"},
		{"joiners that writing needs", []string{"👨\u200d👩\u200d👧", "می\u200cخواهم", "क्\u200dष", "🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F"}, "[می\u200cخواهم क्\u200dष 🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F 👨\u200d👩\u200d👧]"},
		{"other scripts and signs", []string{"旅行", "c++", "#1", "a/b"}, "[#1 a/b c++ 旅行]"},
		{"the longest", []string{strings.Repeat("a", app.MaxTagBytes)}, "[" + strings.Repeat("a", app.MaxTagBytes) + "]"},
	} {
		got, err := app.NormalizeTags(tc.in)
		if err != nil || fmt.Sprint(got) != tc.want {
			t.Errorf("%s: %v, %v; want %s", tc.name, got, err, tc.want)
		}
	}
	many := make([]string, app.MaxTagsPerEvent+1)
	for i := range many {
		many[i] = fmt.Sprintf("t%d", i)
	}
	if got, err := app.NormalizeTags(many[:app.MaxTagsPerEvent]); err != nil || len(got) != app.MaxTagsPerEvent {
		t.Errorf("the most tags: %d, %v", len(got), err)
	}
	// Duplicates do not count towards the limit: the set is what is stored.
	if _, err := app.NormalizeTags(append(many[:app.MaxTagsPerEvent:app.MaxTagsPerEvent], "T0", " t1 ")); err != nil {
		t.Errorf("the most tags with repeats: %v", err)
	}
	for name, in := range map[string][]string{
		"empty":                    {""},
		"only white space":         {" \t "},
		"a comma":                  {"a,b"},
		"a NUL":                    {"a\x00b"},
		"a control char":           {"a\x1bb"},
		"too long":                 {strings.Repeat("a", app.MaxTagBytes+1)},
		"invalid UTF-8":            {"a\xffb"},
		"too many":                 many,
		"a zero-width space alone": {"\u200b"},
		"a direction override":     {"x\u202ey"},
		"a byte order mark":        {"\ufeffwork"},
		"a soft hyphen":            {"co\u00adop"},
		"a megabyte of spaces":     {strings.Repeat(" ", 1<<20) + "a"},
		"one bad among good":       {"fine", ""},
	} {
		if got, err := app.NormalizeTags(in); !errors.Is(err, app.ErrBadTags) || got != nil {
			t.Errorf("%s: %v, %v; want ErrBadTags", name, got, err)
		}
	}
}

func TestTagsOnEventsAndTheReadsThatUseThem(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{})
	a := app.New(app.Deps{Users: store.Users, Accounts: store.Accounts, Events: store.Events})
	u, err := store.Users.Create(ctx, "me@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	acc, err := store.Accounts.Ensure(ctx, u.ID, "reddit", "")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for i, id := range []string{"a", "b", "c"} {
		se, _, err := store.Events.Save(ctx, u.ID, acc, domain.Event{
			SourceID: "reddit", ExternalID: id, Type: "reddit.comment", Category: domain.CategoryContent,
			Title: id, OccurredAt: time.Date(2020, 1, 1+i, 0, 0, 0, 0, time.UTC),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids[id] = se.ID
	}
	tag := func(id string, tags ...string) (domain.Annotation, error) {
		return a.Timeline.Annotate(ctx, u.ID, ids[id], app.AnnotationChange{Tags: &tags})
	}
	if got, err := tag("a", " Holiday", "TO READ", "holiday"); err != nil || fmt.Sprint(got.Tags) != "[holiday to read]" {
		t.Fatalf("tag a = %+v, %v", got, err)
	}
	if _, err := tag("b", "holiday"); err != nil {
		t.Fatal(err)
	}
	// The other parts stay; the tags stay when another part changes.
	yes := true
	if got, err := a.Timeline.Annotate(ctx, u.ID, ids["a"], app.AnnotationChange{Favourite: &yes}); err != nil || fmt.Sprint(got.Tags) != "[holiday to read]" || !got.Favourite {
		t.Errorf("a star on a tagged event = %+v, %v", got, err)
	}
	if got, err := tag("a", "to read"); err != nil || fmt.Sprint(got.Tags) != "[to read]" || !got.Favourite {
		t.Errorf("replacing the tags = %+v, %v", got, err)
	}
	// Refused whole, and nothing changes.
	if _, err := tag("a", "fine", "not,fine"); !errors.Is(err, app.ErrBadTags) {
		t.Errorf("a bad tag = %v", err)
	}

	titles := func(q app.Query) string {
		q.UserID = u.ID
		page, err := a.Timeline.Query(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, e := range page.Events {
			out = append(out, e.Title+fmt.Sprint(e.Annotation.Tags))
		}
		return fmt.Sprint(out)
	}
	if got := titles(app.Query{}); got != "[c[] b[holiday] a[to read]]" {
		t.Errorf("the timeline = %s", got)
	}
	if got := titles(app.Query{Tags: []string{"holiday"}}); got != "[b[holiday]]" {
		t.Errorf("tag holiday = %s", got)
	}
	if got := titles(app.Query{Tags: []string{"holiday", "to read"}}); got != "[b[holiday] a[to read]]" {
		t.Errorf("either tag = %s", got)
	}
	if got := titles(app.Query{Tags: []string{"to read"}, Favourites: true}); got != "[a[to read]]" {
		t.Errorf("tag and favourite = %s", got)
	}
	if got := titles(app.Query{Tags: []string{"nothing has this"}}); got != "[]" {
		t.Errorf("an unused tag = %s", got)
	}
	list, err := a.Timeline.Tags(ctx, u.ID)
	if err != nil || fmt.Sprint(list) != "[{holiday 1} {to read 1}]" {
		t.Errorf("Tags = %v, %v", list, err)
	}
	// No tags left, but the star: the annotation stays, the tag is gone.
	if got, err := tag("a"); err != nil || len(got.Tags) != 0 || !got.Favourite {
		t.Errorf("no tags = %+v, %v", got, err)
	}
	if list, _ := a.Timeline.Tags(ctx, u.ID); fmt.Sprint(list) != "[{holiday 1}]" {
		t.Errorf("Tags after removing = %v", list)
	}
	other, _ := store.Users.Create(ctx, "other@example.com", "hash")
	if list, err := a.Timeline.Tags(ctx, other.ID); err != nil || len(list) != 0 || list == nil {
		t.Errorf("another user's tags = %#v, %v", list, err)
	}
}

// A request body can hold far more tags than an event: refusing them must
// not cost more than looking at the first few.
func TestNormalizeTagsRefusesAHugeSetAtOnce(t *testing.T) {
	huge := make([]string, 150_000)
	for i := range huge {
		huge[i] = fmt.Sprint(i)
	}
	start := time.Now()
	if _, err := app.NormalizeTags(huge); !errors.Is(err, app.ErrBadTags) {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Errorf("refusing 150,000 tags took %v", d)
	}
	// The same tag over and over is one tag, however often.
	same := make([]string, 150_000)
	for i := range same {
		same[i] = "again"
	}
	if got, err := app.NormalizeTags(same); err != nil || len(got) != 1 {
		t.Errorf("one tag 150,000 times = %v, %v", got, err)
	}
}

func TestNormalizeTagFilterTakesMoreTagsThanAnEvent(t *testing.T) {
	many := make([]string, app.MaxFilterTags+1)
	for i := range many {
		many[i] = fmt.Sprintf("T%03d", i)
	}
	got, err := app.NormalizeTagFilter(many[:app.MaxFilterTags])
	if err != nil || len(got) != app.MaxFilterTags || got[0] != "t000" {
		t.Errorf("the most = %d tags, %v", len(got), err)
	}
	if _, err := app.NormalizeTagFilter(many); !errors.Is(err, app.ErrBadTags) {
		t.Errorf("one more = %v", err)
	}
	if _, err := app.NormalizeTagFilter([]string{"fine", "a\x00b"}); !errors.Is(err, app.ErrBadTags) {
		t.Errorf("a bad tag = %v", err)
	}
}
