package google

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

func readPlay(t *testing.T, doc string) (events []domain.Event) {
	t.Helper()
	err := playEx{}.Extract("", strings.NewReader(doc), func(raw provider.RawRecord) error {
		evs, err := New().Normalize(t.Context(), raw)
		events = append(events, evs...)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func TestPlayStore(t *testing.T) {
	const purchase = `[{"purchaseHistory":{"purchaseTime":"2023-05-06T07:08:09.5Z","doc":{"title":"X"}%s}}]`
	for name, tc := range map[string]struct{ doc, want string }{
		"purchase":                 {fmt.Sprintf(purchase, `,"invoicePrice":"1 €"`), `google.play.purchase|Bought X|2023-05-06||{"invoicePrice":"1 €"}`},
		"what is not known":        {fmt.Sprintf(purchase, `,"a":{"b":[1,true,null,"",{"c":"d"}]}`), `google.play.purchase|Bought X|2023-05-06||{"a.b.0":"1","a.b.1":"true","a.b.4.c":"d"}`},
		"beside the member":        {`[{"more":"m","install":{"doc":{"title":"X"},"more":"n"}}]`, `google.play.install|Installed X|0001-01-01||{"more":"n","omitted_fields":1}`},
		"purchase without a time":  {`[{"purchaseHistory":{"doc":{"title":"X"}}}]`, `google.unknown|Unrecognized Google record|0001-01-01||{"content":"{\"purchaseHistory\":{\"doc\":{\"title\":\"X\"}}}","kind":"play_record"}`},
		"purchase of nothing":      {`[{"purchaseHistory":{"purchaseTime":"2023-05-06T07:08:09Z"}}]`, `google.unknown|Unrecognized Google record|0001-01-01||{"content":"{\"purchaseHistory\":{\"purchaseTime\":\"2023-05-06T07:08:09Z\"}}","kind":"play_record"}`},
		"time that is not read":    {`[{"purchaseHistory":{"purchaseTime":"May 6","doc":{"title":"X"}}}]`, `google.play.purchase|Bought X|0001-01-01||{"purchaseTime":"May 6"}`},
		"order of one":             {`[{"orderHistory":{"orderId":"GPA.1","creationTime":"2023-05-06T07:08:09Z","lineItem":[{"doc":{"title":"X"}}]}}]`, `google.play.order|Ordered X|2023-05-06||{"lineItem.0.doc.title":"X","orderId":"GPA.1"}`},
		"order of several":         {`[{"orderHistory":{"orderId":"GPA.1","lineItem":[{"doc":{"title":"X"}},{},{"doc":{"title":"Y"}}]}}]`, `google.play.order|Ordered X and 1 more|0001-01-01||{"lineItem.0.doc.title":"X","lineItem.2.doc.title":"Y","orderId":"GPA.1"}`},
		"order without items":      {`[{"orderHistory":{"orderId":"GPA.1"}}]`, `google.play.order|Ordered from Google Play|0001-01-01||{"orderId":"GPA.1"}`},
		"install before all times": {`[{"install":{"doc":{"title":"X"},"firstInstallationTime":"1970-01-01T00:00:00Z","deviceAttribute":{"model":"P"}}}]`, `google.play.install|Installed X on P|0001-01-01||{"deviceAttribute.model":"P","firstInstallationTime":"1970-01-01T00:00:00Z"}`},
		"library":                  {`[{"libraryDoc":{"doc":{"title":"X","documentType":"Book"},"acquisitionTime":"2023-05-06T07:08:09Z"}}]`, `google.play.library|Added X to the Google Play library|2023-05-06||{"doc.documentType":"Book"}`},
		"subscription":             {`[{"subscription":{"doc":{"title":"X"},"renewalDate":"2030-01-01T00:00:00Z"}}]`, `google.play.subscription|Subscribed to X|0001-01-01||{"renewalDate":"2030-01-01T00:00:00Z"}`},
		"review":                   {`[{"review":{"document":{"title":"X"},"creationTime":"2023-05-06T07:08:09Z","comment":"good","starRating":5}}]`, `google.play.review|Reviewed X|2023-05-06|good|{"starRating":"5"}`},
		"another record":           {`[7]`, `google.unknown|Unrecognized Google record|0001-01-01||{"content":"7","kind":"play_record"}`},
		"settings":                 {`{"a":{"b":true}}`, `google.unknown|Unrecognized Google record|0001-01-01||{"content":"{\"a\":{\"b\":true}}","kind":"play_record"}`},
		"list in the settings":     {`{"a":{"b":[7]}}`, `google.unknown|Unrecognized Google record|0001-01-01||{"content":"{\"a.b\":7}","kind":"play_record"}`},
		"item far behind":          {`[{"orderHistory":{"orderId":"GPA.1","lineItem":[{},{},{},{},{"doc":{"title":"X"}}]}}]`, `google.play.order|Ordered X|0001-01-01||{"lineItem.4.doc.title":"X","orderId":"GPA.1"}`},
	} {
		t.Run(name, func(t *testing.T) {
			events := readPlay(t, tc.doc)
			if len(events) != 1 {
				t.Fatalf("%d events", len(events))
			}
			ev := events[0]
			m, err := json.Marshal(ev.Metadata)
			if got := fmt.Sprintf("%s|%s|%s|%s|%s", ev.Type, ev.Title, ev.OccurredAt.Format("2006-01-02"), ev.Body, m); got != tc.want || err != nil || ev.ExternalID == "" {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

// The id is of what stays the same in a later export, and of what tells two
// records apart.
func TestPlayStoreIDs(t *testing.T) {
	id := func(doc string) string { return readPlay(t, "["+doc+"]")[0].ExternalID }
	for _, tc := range []struct{ record, old, changed, other string }{
		{`{"install":{"doc":{"title":"X"},"firstInstallationTime":"2023-05-06T07:08:09Z","lastUpdateTime":"2024","deviceAttribute":{"model":"P","carrier":"c"}}}`, `"c"`, `"d"`, `"P"`},
		{`{"install":{"doc":{"title":"X"},"firstInstallationTime":"2023-05-06T07:08:09Z","lastUpdateTime":"2024"}}`, "2024", "2025", "2023"},
		{`{"purchaseHistory":{"doc":{"title":"X"},"purchaseTime":"2023-05-06T07:08:09Z","invoicePrice":"$1"}}`, "$1", "1 $", "2023"},
		{`{"purchaseHistory":{"doc":{"title":"X"},"purchaseTime":"2023-05-06T07:08:09Z","invoicePrice":"$1"}}`, "$1", "1 $", "X"},
		{`{"orderHistory":{"orderId":"GPA.1","creationTime":"2023-05-06T07:08:09Z","refundAmount":"0"}}`, `"0"`, `"1"`, "GPA.1"},
		{`{"orderHistory":{"creationTime":"2023-05-06T07:08:09Z","refundAmount":"0","lineItem":[{"doc":{"title":"X"}}]}}`, `"0"`, `"1"`, "X"},
		{`{"libraryDoc":{"doc":{"title":"X","documentType":"Book"},"acquisitionTime":"2023-05-06T07:08:09Z","a":"b"}}`, `"b"`, `"c"`, "Book"},
		{`{"subscription":{"doc":{"title":"X"},"renewalDate":"2030","state":"s","pricing":[{"price":"$1.99","period":{"unit":"MONTH"}}]}}`, "$1.99", "1,99 $", "MONTH"},
		{`{"subscription":{"doc":{"title":"X"},"renewalDate":"2030","state":"s"}}`, "2030", "2031", "X"},
		{`{"review":{"document":{"title":"X"},"creationTime":"2023-05-06T07:08:09Z","comment":"good"}}`, "good", "bad", "X"},
	} {
		if a, b := id(tc.record), id(strings.Replace(tc.record, tc.old, tc.changed, 1)); a != b {
			t.Errorf("%s: another id with %s", tc.record, tc.changed)
		}
		to := tc.other + "7"
		if tc.other == "2023" {
			to = "2022"
		} else if rest, quoted := strings.CutPrefix(tc.other, `"`); quoted {
			to = `"7` + rest
		}
		other := strings.Replace(tc.record, tc.other, to, 1)
		if id(tc.record) == id(other) {
			t.Errorf("%s: the same id as %s", tc.record, other)
		}
	}
}

func TestTitleOfALargeOrder(t *testing.T) {
	items := strings.Repeat(`{"doc":{"title":"X","documentType":"a"},"quantity":"1"},`, 100)
	ev := readPlay(t, `[{"orderHistory":{"orderId":"GPA.1","lineItem":[`+strings.TrimSuffix(items, ",")+`]}}]`)[0]
	if ev.Title != "Ordered X and more" {
		t.Error(ev.Title)
	}
}

// Settings with the same values are told apart by where they are.
func TestEqualPlaySettings(t *testing.T) {
	events := readPlay(t, `{"s":{"country":"DE","reviews":{"on":true},"updates":{"on":true}}}`)
	ids := map[string]bool{}
	for _, ev := range events {
		ids[ev.ExternalID] = true
	}
	if len(ids) != 3 {
		t.Errorf("%d events, %d ids; want 3", len(events), len(ids))
	}
}

// Of a record with many or long values the event has a part, and says so.
func TestLargePlayRecord(t *testing.T) {
	var many strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&many, `,"f%d":"v"`, i)
	}
	deep := `,"d":` + strings.Repeat(`{"d":`, 100) + `1` + strings.Repeat(`}`, 100)
	for name, fields := range map[string]string{"many": many.String(), "long": `,"a":"` + strings.Repeat("<", maxPlayMetadata/6) + `"`, "deep": deep, "twice": `,"a":"1","a":"2"`} {
		ev := readPlay(t, `[{"install":{"doc":{"title":"X"}`+fields+`}}]`)[0]
		if _, cut := ev.Capped(); cut || ev.Type != "google.play.install" || ev.Metadata["omitted_fields"] == nil {
			t.Errorf("%s: %.200v", name, ev)
		}
	}
}
