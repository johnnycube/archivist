package google

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/johnnycube/archivist/internal/bundle"
	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
	"github.com/johnnycube/archivist/providers/internal/jsonwalk"
)

// The folder of the Play Store has a list per file, and each element one member
// that says what it is:
//
//	Purchase History.json  {"purchaseHistory": {"invoicePrice", "paymentMethodTitle", "purchaseTime", "doc": {"title", "documentType"}}}
//	Order History.json     {"orderHistory": {"orderId", "creationTime", "totalPrice", "lineItem": [{"doc"}]}}
//	Installs.json          {"install": {"doc", "firstInstallationTime", "lastUpdateTime", "deviceAttribute": {"model", …}}}
//	Library.json           {"libraryDoc": {"doc", "acquisitionTime"}}
//	Subscriptions.json     {"subscription": {"doc", "renewalDate", "pricing": [{"price", "period"}], "state"}}
//	Reviews.json           {"review": {"document", "creationTime", "title", "comment", "starRating"}}
//
// The format is known from public parsers, not from a real export, and the names
// of the files can be translated. So a record is known by that member, and
// whatever else it says is in the metadata under its name in the file. Other
// records (devices, promotions, settings) are google.unknown with their content.

type playEx struct{}

// Names of the folder, in lower case: "Google Play Store", "Google Play 스토어".
// Not "Google Play Books" and the like, which have files of other kinds.
var playStoreWords = []string{"store", "스토어", "ストア", "商店", "商城", "маркет"}

func (playEx) Match(member string) bool {
	if stem(member, ".json") == "" {
		return false
	}
	// Only the folder of the product: an album of Photos, a folder of Drive and
	// one of My Activity can have its name.
	folder := path.Dir(strings.ToLower(member))
	if above := path.Base(path.Dir(folder)); above != "." && above != "takeout" {
		return false
	}
	_, name, ok := strings.Cut(path.Base(folder), "google play")
	return ok && (strings.TrimSpace(name) == "" || slices.ContainsFunc(playStoreWords, func(w string) bool { return strings.Contains(name, w) }))
}

func (playEx) Extract(_ string, r io.Reader, emit func(provider.RawRecord) error) error {
	return jsonwalk.Walk(r, jsonwalk.Handler{
		Element: func(at []string, el json.RawMessage) error { return emit(rec("play_record", named(at, el))) },
		Fields:  func(at []string, fields json.RawMessage) error { return emit(rec("play_record", named(at, fields))) },
	})
}

// named is a value of a file that is not a list with where it was found: of
// {"a": {"b": {"on": true}}} that is {"a.b": {"on": true}}.
func named(at []string, value json.RawMessage) json.RawMessage {
	const enough = 512 // bytes; each of many values repeats it
	if len(at) == 0 {
		return value
	}
	name := at[0]
	for _, n := range at[1:] {
		if len(name) > enough {
			break
		}
		name += "." + n
	}
	b, err := json.Marshal(map[string]json.RawMessage{name: value})
	if err != nil {
		return value
	}
	return b
}

// The limits of what is kept of a record's values: far more than one has.
const (
	maxPlayValues   = 200
	maxPlayDepth    = 16
	maxPlayMetadata = 100 << 10 // bytes, as JSON
)

// playRecord has the values of a record by their path: "doc.title",
// "lineItem.0.doc.title".
type playRecord struct {
	values  map[string]string
	omitted int // values beyond the limits
}

func readPlayRecord(payload json.RawMessage) (playRecord, error) {
	r := playRecord{values: map[string]string{}}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	return r, r.read(dec, nil)
}

func (r *playRecord) read(dec *json.Decoder, at []string) error {
	t, err := dec.Token()
	if err != nil {
		return err
	}
	open, isDelim := t.(json.Delim)
	if !isDelim {
		r.keep(at, t)
		return nil
	}
	for i := 0; dec.More(); i++ {
		name := ""
		if open == '{' {
			k, err := dec.Token()
			if err != nil {
				return err
			}
			name = bundle.RepeatedName(fmt.Sprint(k))
		} else {
			name = strconv.Itoa(i)
		}
		if err := r.read(dec, append(at, name)); err != nil {
			return err
		}
	}
	_, err = dec.Token() // the end
	return err
}

func (r *playRecord) keep(at []string, value json.Token) {
	if value == nil || value == "" {
		return
	}
	if len(r.values) >= maxPlayValues || len(at) > maxPlayDepth {
		r.omitted++
		return
	}
	k := strings.Join(at, ".")
	if _, taken := r.values[k]; taken {
		r.omitted++
		return
	}
	r.values[k] = fmt.Sprint(value)
}

// take is the value at a path, which then is not in the metadata as well.
func (r *playRecord) take(k string) string {
	v := r.values[k]
	delete(r.values, k)
	return v
}

// takeTime is take for a time. One that cannot be read stays, as does the
// beginning of 1970, which stands for none.
func (r *playRecord) takeTime(k string) time.Time {
	t := parseTime(r.values[k])
	if t.Unix() <= 0 {
		return time.Time{}
	}
	delete(r.values, k)
	return t
}

// within makes the values below name those of the record. One beside it stays,
// unless there is one of its name.
func (r *playRecord) within(name string) {
	inside, beside := map[string]string{}, r.values
	for k, v := range r.values {
		if rest, ok := strings.CutPrefix(k, name+"."); ok {
			inside[rest] = v
			delete(beside, k)
		}
	}
	for k, v := range beside {
		if _, taken := inside[k]; taken {
			r.omitted++
			continue
		}
		inside[k] = v
	}
	r.values = inside
}

// describe puts what was not taken into the metadata.
func (r *playRecord) describe(ev domain.Event) {
	room := maxPlayMetadata
	for _, k := range slices.Sorted(maps.Keys(r.values)) {
		size := room + 1
		if len(k)+len(r.values[k]) <= room {
			if b, err := json.Marshal([]string{k, r.values[k]}); err == nil {
				size = len(b)
			}
		}
		if size > room {
			r.omitted++
			continue
		}
		room -= size
		ev.Metadata[k] = r.values[k]
	}
	if r.omitted > 0 {
		ev.Metadata["omitted_fields"] = r.omitted
	}
}

// playKinds are the members that say what a record is.
var playKinds = map[string]func(domain.Event, *playRecord) (domain.Event, bool){
	"purchaseHistory": playPurchase,
	"orderHistory":    playOrder,
	"install":         playInstall,
	"libraryDoc":      playLibrary,
	"subscription":    playSubscription,
	"review":          playReview,
}

func normalizePlay(base domain.Event, raw provider.RawRecord) ([]domain.Event, error) {
	for _, name := range slices.Sorted(maps.Keys(playKinds)) {
		if bundle.Member(raw.Payload, name) == nil {
			continue
		}
		r, err := readPlayRecord(raw.Payload)
		if err != nil {
			return nil, err
		}
		r.within(name)
		if ev, ok := playKinds[name](fresh(base), &r); ok {
			r.describe(ev)
			return one(ev), nil
		}
	}
	return one(unknown(base, raw, "", map[string]string{"content": string(unreadComponent(raw.Payload))})), nil
}

// playID is the id of a record without one of its own. The parts are what does
// not change from one export to the next.
func playID(kind string, parts ...string) string {
	return "g.play." + kind + ":" + short(strings.Join(parts, "\x00"))
}

func playPurchase(ev domain.Event, r *playRecord) (domain.Event, bool) {
	title, when := r.take("doc.title"), r.values["purchaseTime"]
	ev.Type, ev.Category = "google.play.purchase", domain.CategoryOther
	ev.Title = "Bought " + title
	ev.ExternalID = playID("purchase", when, r.values["doc.documentType"], title)
	ev.OccurredAt = r.takeTime("purchaseTime")
	return ev, title != "" && when != ""
}

func playOrder(ev domain.Event, r *playRecord) (domain.Event, bool) {
	id, when := r.values["orderId"], r.values["creationTime"]
	titles := r.itemTitles()
	ev.Type, ev.Category = "google.play.order", domain.CategoryOther
	switch len(titles) {
	case 0:
		ev.Title = "Ordered from Google Play"
	case 1:
		ev.Title = "Ordered " + titles[0]
	default:
		ev.Title = fmt.Sprintf("Ordered %s and %d more", titles[0], len(titles)-1)
		if r.omitted > 0 { // perhaps items
			ev.Title = "Ordered " + titles[0] + " and more"
		}
	}
	ev.ExternalID = "g.play.order:" + id
	if id == "" {
		ev.ExternalID = playID("order", append(titles, when)...)
	}
	ev.OccurredAt = r.takeTime("creationTime")
	return ev, id != "" || when != "" && len(titles) > 0
}

// itemTitles are the names of what was ordered, in the order of the file.
func (r *playRecord) itemTitles() (titles []string) {
	byIndex := map[int]string{}
	for k, v := range r.values {
		n, ok := strings.CutPrefix(k, "lineItem.")
		if !ok {
			continue
		}
		if n, ok = strings.CutSuffix(n, ".doc.title"); !ok {
			continue
		}
		if i, err := strconv.Atoi(n); err == nil {
			byIndex[i] = v
		}
	}
	for _, i := range slices.Sorted(maps.Keys(byIndex)) {
		titles = append(titles, byIndex[i])
	}
	return titles
}

func playInstall(ev domain.Event, r *playRecord) (domain.Event, bool) {
	title := r.take("doc.title")
	ev.Type, ev.Category = "google.play.install", domain.CategoryOther
	ev.Title = "Installed " + title
	if device := firstNonEmpty(r.values["deviceAttribute.deviceDisplayName"], r.values["deviceAttribute.model"]); device != "" {
		ev.Title += " on " + device
	}
	ev.ExternalID = playID("install", r.values["firstInstallationTime"], r.values["doc.documentType"], title,
		r.values["deviceAttribute.manufacturer"], r.values["deviceAttribute.model"])
	ev.OccurredAt = r.takeTime("firstInstallationTime")
	return ev, title != ""
}

func playLibrary(ev domain.Event, r *playRecord) (domain.Event, bool) {
	title := r.take("doc.title")
	ev.Type, ev.Category = "google.play.library", domain.CategorySave
	ev.Title = "Added " + title + " to the Google Play library"
	ev.ExternalID = playID("library", r.values["acquisitionTime"], r.values["doc.documentType"], title)
	ev.OccurredAt = r.takeTime("acquisitionTime")
	return ev, title != ""
}

// playSubscription has no date: the file only says when it is renewed.
func playSubscription(ev domain.Event, r *playRecord) (domain.Event, bool) {
	title := r.take("doc.title")
	parts := []string{r.values["doc.documentType"], title}
	for _, k := range slices.Sorted(maps.Keys(r.values)) {
		if strings.HasPrefix(k, "pricing.") && strings.Contains(k, ".period.") { // not the price: how it is written changes
			parts = append(parts, k, r.values[k])
		}
	}
	ev.Type, ev.Category = "google.play.subscription", domain.CategoryOther
	ev.Title = "Subscribed to " + title
	ev.ExternalID = playID("subscription", parts...)
	return ev, title != ""
}

func playReview(ev domain.Event, r *playRecord) (domain.Event, bool) {
	title := r.take("document.title")
	if title == "" {
		title = r.take("doc.title") // as in all the others
	}
	ev.Type, ev.Category = "google.play.review", domain.CategoryContent
	ev.Title = "Reviewed " + title
	ev.Body = r.take("comment")
	ev.ExternalID = playID("review", r.values["creationTime"], r.values["document.documentType"], title)
	ev.OccurredAt = r.takeTime("creationTime")
	return ev, title != ""
}
