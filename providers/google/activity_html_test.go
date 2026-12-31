package google

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

func htmlCell(header, content, caption string) string {
	return `<div class="outer-cell mdl-cell mdl-cell--12-col mdl-shadow--2dp"><div class="mdl-grid"><div class="header-cell mdl-cell mdl-cell--12-col"><p class="mdl-typography--title">` + header +
		`<br></p></div><div class="content-cell mdl-cell mdl-cell--6-col mdl-typography--body-1">` + content +
		`</div><div class="content-cell mdl-cell mdl-cell--6-col mdl-typography--body-1 mdl-typography--text-right"><img src="x.png">picture</div><div class="content-cell mdl-cell mdl-cell--12-col mdl-typography--caption">` + caption + `</div></div></div>`
}

func htmlPage(cells ...string) string {
	return `<html><head><title>My Activity History</title><style>.a{b:c}</style></head><body><div class="mdl-grid">` + strings.Join(cells, "") + `</div></body></html>`
}

func readActivity(t *testing.T, ex provider.Extractor, member string, doc io.Reader) []domain.Event {
	t.Helper()
	var out []domain.Event
	err := ex.Extract(member, doc, func(r provider.RawRecord) error {
		r.Member = member
		evs, err := New().Normalize(context.Background(), r)
		out = append(out, evs...)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The two flavours give the same events, but for the fraction of the time and
// the id made of it.
func TestActivityFlavoursAreTheSame(t *testing.T) {
	const why = `<b>Why is this here?</b><br>&emsp;This activity was saved to your Google Account.<br>`
	for name, tc := range map[string]struct{ member, html, json string }{
		"watch": {
			"Takeout/YouTube and YouTube Music/history/watch-history",
			htmlCell("YouTube", `Watched&nbsp;<a href="https://www.youtube.com/watch?v&#61;abc">Tom &amp; Jerry  &lt;3</a><br><a href="https://www.youtube.com/channel/UC1">Films</a><br>Jan 2, 2024, 3:04:05&#8239;PM CET<br>`,
				`<b>Products:</b><br>&emsp;YouTube<br><b>Details:</b><br>&emsp;From Google Ads<br>`+why),
			`{"header":"YouTube","title":"Watched Tom & Jerry <3","titleUrl":"https://www.youtube.com/watch?v=abc","subtitles":[{"name":"Films","url":"https://www.youtube.com/channel/UC1"}],"time":"2024-01-02T14:04:05Z","products":["YouTube"],"details":[{"name":"From Google Ads"}]}`,
		},
		"removed video": {
			"Takeout/YouTube and YouTube Music/history/watch-history",
			htmlCell("YouTube", `Watched a video that has been removed<br>2 Jan 2024, 14:04:05 GMT<br>`, `<b>Products:</b><br>&emsp;YouTube<br>`+why),
			`{"header":"YouTube","title":"Watched a video that has been removed","time":"2024-01-02T14:04:05Z","products":["YouTube"]}`,
		},
		"search with a place": {
			"Takeout/My Activity/Search/MyActivity",
			htmlCell("Search", `Searched for&nbsp;<a href="https://www.google.com/search?q&#61;bike">bike</a><br>Jan 2, 2024, 9:04:05 AM EST<br>`,
				`<b>Products:</b><br>&emsp;Search<br><b>Locations:</b><br>&emsp;At <a href="https://www.google.com/maps/@?q=1">this general area</a><br>`+why),
			`{"header":"Search","title":"Searched for bike","titleUrl":"https://www.google.com/search?q=bike","time":"2024-01-02T14:04:05Z","products":["Search"],"locationInfos":[{"name":"At this general area","url":"https://www.google.com/maps/@?q=1"}]}`,
		},
		"app": {
			"Takeout/My Activity/Android/MyActivity",
			htmlCell("Android", `Used Clock<br>Jan 2, 2024, 2:04:05 PM UTC<br>`, `<b>Products:</b><br>&emsp;Android<br>`+why),
			`{"header":"Android","title":"Used Clock","time":"2024-01-02T14:04:05Z","products":["Android"]}`,
		},
		"answer": {
			"Takeout/My Activity/Gemini Apps/MyActivity",
			htmlCell("Gemini Apps", `Prompted why?<br>and how?<br>Jan 2, 2024, 2:04:05 PM UTC<br><p>Because of <b>this</b>.</p><ul><li>one</li><li>two</li></ul>`, `<b>Products:</b><br>&emsp;Gemini Apps<br>`+why),
			`{"header":"Gemini Apps","title":"Prompted why?\nand how?","time":"2024-01-02T14:04:05Z","products":["Gemini Apps"],"description":"Because of this.\none\ntwo"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := readActivity(t, activityHTMLEx{}, tc.member+".html", strings.NewReader(htmlPage(tc.html)))
			want := readActivity(t, activityEx{}, tc.member+".json", strings.NewReader("["+tc.json+"]"))
			if len(got) != 1 || len(want) != 1 {
				t.Fatalf("%d and %d events", len(got), len(want))
			}
			g, _ := json.Marshal(got[0])
			w, _ := json.Marshal(want[0])
			if string(g) != string(w) {
				t.Errorf("HTML gives\n%s\nJSON\n%s", g, w)
			}
		})
	}
}

func TestLocalTime(t *testing.T) {
	const want = "2024-03-02T14:04:05Z"
	for in, out := range map[string]string{
		"Mar 2, 2024, 3:04:05 PM CET":        want,
		"Mar 2, 2024, 3:04:05\u202fPM CET":   want,
		"2 Mar 2024, 14:04:05 GMT":           want,
		"02.03.2024, 15:04:05 MEZ":           want,
		"2 mars 2024, 15:04:05 CET":          want,
		"2 mar 2024, 15:04:05 CET":           want,
		"2 mrt 2024, 15:04:05 CET":           want,
		"2 de mar. de 2024, 11:04:05 BRT":    want,
		"02/03/2024, 15:04:05 UTC+1":         want,
		"2024/03/02 23:04:05 JST":            want,
		"2024年3月2日 23:04:05 JST":             want,
		"2 mars 2024, 9 h 04 min 05 s HNE":   want,
		"2 mars 2024, 09 h 04 min 05 s HNE":  want,
		"Mar 2, 2024, 7:34:05 PM IST":        want + " IST: more than one zone",
		"Mar 2, 2013, 6:04:05 PM MSK":        "2013-03-02T14:04:05Z",
		"Mar 2, 2015, 6:04:05 PM MSK":        "2015-03-02T15:04:05Z",
		"9 jul. 2015, 8:04:05 a. m. VET":     "2015-07-09T12:34:05Z",
		"9 jul. 2016, 8:04:05 a. m. VET":     "2016-07-09T12:04:05Z",
		"Mar 2, 2024, 6:04:05 AM PST":        want + " PST: more than one zone",
		"Mar 2, 2024, 9:04:05 AM CDT":        want + " CDT: more than one zone",
		"Mar 2, 2024, 8:04:05 AM CST":        want + " CST: more than one zone",
		"2 mars 2024 à 15:04:05 CET":         want,
		"Mar 2, 2024, 7:34:05 PM GMT+05:30":  want,
		"Mar 2, 2024, 10:34:05 AM GMT-3:30":  want,
		"Mar 2, 2024, 12:04:05 AM UTC":       "2024-03-02T00:04:05Z",
		"Mar 2, 2024, 12:04:05 PM UTC":       "2024-03-02T12:04:05Z",
		"1 juin 2024, 00:00:00 CEST":         "2024-05-31T22:00:00Z",
		"1 juil. 2024, 00:00:00 CEST":        "2024-06-30T22:00:00Z",
		"1 août 2024, 00:00:00 UTC":          "2024-08-01T00:00:00Z",
		"Mar 2, 2024, 2:04:05 PM":            want + " not given",
		"Mar 2, 2024, 2:04:05 PM XYZ":        want + " XYZ: not known",
		"Mar 2, 2024, 2:04:05 PM GMT+99":     want + " GMT+99: not known",
		"Feb 30, 2024, 2:04:05 PM UTC":       "",
		"13/13/2024, 14:04:05 UTC":           "",
		"Mar 2, 24, 2:04:05 PM UTC":          "",
		"Mar 2, 2024, 25:04:05 UTC":          "",
		"The film of Mar 2, 2024, 2:04:05":   "",
		"Mar 2, 2024":                        "",
		"2 Mar 2024, 17:04:05 GMT +3":        want,
		"2 Mar 2024, 10:04:05 PTG MYT":       "",
		"02/03/2024، 4:04:05 م غرينتش+2":     "",
		"2 Mar 2024, 3:04:05 m.d., GMT+1":    "",
		"99999999999999999999/1/1, 01:01:01": "",
	} {
		got := ""
		if at, note, ok := localTime(in); ok {
			zone, _, _ := strings.Cut(note, ", treated as UTC")
			got = strings.TrimSpace(at.Format(time.RFC3339) + " " + zone)
		}
		if got != out {
			t.Errorf("%q = %q, want %q", in, got, out)
		}
	}
}

func TestActivityHTMLKeepsWhatItCannotRead(t *testing.T) {
	const member = "Takeout/My Activity/Android/MyActivity.html"
	cell := func(content string) string { return htmlCell("Android", content, "") }
	for name, tc := range map[string]struct {
		doc  string
		want map[string]any // the metadata that matters, and "title" and "at"
	}{
		"no page":              {"", map[string]any{"content": `"` + member + `: a page without records"`}},
		"another page":         {"<html><body><p>Hello", map[string]any{"content": `"` + member + `: a page without records"`}},
		"unknown date":         {cell("Used Clock<br>den 2. Dings 2024, 14:04:05 CET"), map[string]any{"title": "Used Clock", "time": "den 2. Dings 2024, 14:04:05 CET"}},
		"no date":              {cell("Used Clock<br>often"), map[string]any{"title": "Used Clock", "subtitles": "often"}},
		"long prompt":          {cell("Prompted " + strings.Repeat("x ", maxCellBytes) + "<br>Jan 2, 2024, 2:04:05 PM UTC<br>answer"), map[string]any{"at": "2024-01-02T14:04:05Z", "text_cut": true}},
		"long prompt, open":    {`<div class="outer-cell"><div class="content-cell">Prompted ` + strings.Repeat("x ", maxCellBytes) + "<br>Jan 2, 2024, 2:04:05 PM UTC", map[string]any{"at": "2024-01-02T14:04:05Z", "text_cut": true}},
		"prompt of many lines": {cell("Prompted " + strings.Repeat("x<br>", maxCellLines+100) + "Jan 2, 2024, 2:04:05 PM UTC<br>answer"), map[string]any{"at": "2024-01-02T14:04:05Z", "text_cut": true}},
		"half a page":          {`<div class="outer-cell"><div class="content-cell">Used Clock<img src="` + strings.Repeat("x", maxHTMLToken), nil},
		"table":                {cell("Used <table><tr><td>a</td><td>b</td></tr></table>"), map[string]any{"subtitles": "a b"}},
		"clock of a zone":      {cell("Used Clock<br>Jan 2, 2024, 2:04:05 PM IST"), map[string]any{"at": "2024-01-02T08:34:05Z", "time_zone": "IST: more than one zone, treated as UTC+05:30"}},
		"unknown zone":         {cell("Used Clock<br>Jan 2, 2024, 2:04:05 PM XYZ"), map[string]any{"title": "Used Clock", "at": "2024-01-02T14:04:05Z", "time_zone": "XYZ: not known, treated as UTC"}},
		"open end":             {`<div class="outer-cell"><div class="content-cell">Used Clock`, map[string]any{"title": "Used Clock"}},
		"large raw element":    {cell("Used <style " + strings.Repeat("a ", 9<<10) + "><b>junk</style>Clock<br>often"), map[string]any{"title": "Used Clock", "subtitles": "often"}},
		"capital link":         {cell(`Visited <a href="HTTPS://a/b">a</a>`), map[string]any{"title": "Visited a", "url": "HTTPS://a/b"}},
		"no safe link":         {cell(`Visited <a href="javascript:alert(1)">a</a>`), map[string]any{"title": "Visited a", "url": nil}},
		"long text":            {cell(strings.Repeat("x", maxCellBytes+1)), map[string]any{"text_cut": true}},
		"long answer":          {cell("Used Clock<br>Jan 2, 2024, 2:04:05 PM UTC<br>" + strings.Repeat("x", maxAnswerText+1)), map[string]any{"text_cut": true}},
		"many lines":           {cell(strings.Repeat("x<br>", maxCellLines+1)), map[string]any{"text_cut": true}},
		"empty record":         {cell(""), map[string]any{"title": "Google activity"}},
		"broken letters":       {cell("Used \xff"), map[string]any{"title": "Used \uFFFD"}},
	} {
		t.Run(name, func(t *testing.T) {
			evs := readActivity(t, activityHTMLEx{}, member, strings.NewReader(tc.doc))
			if tc.want == nil { // a part of a record, and what came after
				if len(evs) != 2 || evs[0].Metadata["text_cut"] != true || evs[1].Type != "google.unknown" {
					t.Errorf("events = %+v", evs)
				}
				return
			}
			if len(evs) != 1 {
				t.Fatalf("%d events", len(evs))
			}
			got := maps.Clone(evs[0].Metadata)
			got["title"] = evs[0].Title
			if !evs[0].OccurredAt.IsZero() {
				got["at"] = evs[0].OccurredAt.Format(time.RFC3339)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("%s = %.200v, want %v", k, got[k], v)
				}
			}
		})
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// The time of a question to Gemini stands between it and the answer.
func TestTimeOfAQuestion(t *testing.T) {
	const answer = "<br><p>Answer one</p><p>two</p>"
	full := "Prompted " + strings.Repeat("x", maxCellBytes-30)
	for name, tc := range map[string]struct{ content, at, time, body string }{
		"Korean":            {"Prompted hi<br>2024. 1. 2. 오후 3:04:05 KST" + answer, "", "2024. 1. 2. 오후 3:04:05 KST", "hi"},
		"Polish":            {"Prompted hi<br>2 sty 2024, 15:04:05 CET" + answer, "", "2 sty 2024, 15:04:05 CET", "hi"},
		"after a log":       {"Prompted fix<br>2024-01-02 15:04:05<br>panic<br>Mar 9, 2024, 3:04:05 PM CET" + answer, "2024-03-09T14:04:05Z", "", "fix\n2024-01-02 15:04:05\npanic"},
		"Polish, after one": {"Prompted fix<br>2024-01-02 15:04 panic<br>2 sty 2024, 15:04:05 CET" + answer, "", "2 sty 2024, 15:04:05 CET", "fix\n2024-01-02 15:04 panic"},
		"after an error":    {"Prompted why<br>2024-01-02 15:04:05 ERROR connection refused<br>Mar 9, 2024, 3:04:05 PM COT" + answer, "2024-03-09T20:04:05Z", "", "why\n2024-01-02 15:04:05 ERROR connection refused"},
		"after a level":     {"Prompted why<br>2024-01-02 15:04:05 ERROR<br>9 sty 2026, 15:04:05 CET" + answer, "", "9 sty 2026, 15:04:05 CET", "why\n2024-01-02 15:04:05 ERROR"},
		"before one":        {"Prompted hi<br>Mar 9, 2024, 3:04:05 PM WIB<br><p>Answer one</p><p>two</p><p>2024-01-02 15:04:05 UTC</p>", "2024-03-09T08:04:05Z", "", ""},
		"Korean before one": {"Prompted hi<br>2026. 3. 9. 오후 3:04:05 KST<br>2024-01-02 15:04:05 UTC", "", "2026. 3. 9. 오후 3:04:05 KST", ""},
		"in the question":   {"Prompted convert 2024-01-02 15:04 UTC to CET<br>Mar 9, 2024, 3:04:05 PM CET" + answer, "2024-03-09T14:04:05Z", "", "convert 2024-01-02 15:04 UTC to CET"},
		"a status":          {"Prompted why<br>server 2024-01-02 15:04 rebooted OK<br>Mar 9, 2024, 3:04:05 PM CET" + answer, "2024-03-09T14:04:05Z", "", "why\nserver 2024-01-02 15:04 rebooted OK"},
		"other minus":       {"Prompted why<br>2024-01-02 15:04:05<br>9 mars 2024, 09:04:05 UTC−5" + answer, "2024-03-09T14:04:05Z", "", "why\n2024-01-02 15:04:05"},
		"Chinese":           {"Prompted hi<br>2024年1月2日 下午3:04:05 CST" + answer, "", "2024年1月2日 下午3:04:05 CST", "hi"},
		"unknown zone":      {"Prompted hi<br>2 sty 2024, 15:04:05 XYZT" + answer, "", "2 sty 2024, 15:04:05 XYZT", "hi"},
		"Korean hours":      {"Prompted hi<br>2024. 1. 2. 오후 3시 4분 5초 GMT+9" + answer, "", "2024. 1. 2. 오후 3시 4분 5초 GMT+9", "hi"},
		"appointment":       {"Prompted my time?<br>March 5 2024 10:00 GMT+1 Berlin<br>Flight 10.01.2024 14:30 GMT+1 to Rome<br>Mar 9, 2024, 3:04:05 PM CET" + answer, "2024-03-09T14:04:05Z", "", "my time?\nMarch 5 2024 10:00 GMT+1 Berlin\nFlight 10.01.2024 14:30 GMT+1 to Rome"},
		"code":              {"Prompted run<pre>a := 1\nb := 2</pre>Mar 9, 2024, 3:04:05 PM CET" + answer, "2024-03-09T14:04:05Z", "", "run\na := 1\nb := 2"},
		"at the limit":      {full + "<br>Mar 9, 2024, 3:04:05 PM CET" + answer, "2024-03-09T14:04:05Z", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			evs := readActivity(t, activityHTMLEx{}, "Takeout/My Activity/Gemini Apps/MyActivity.html", strings.NewReader(htmlCell("Gemini Apps", tc.content, "")))
			if len(evs) != 1 {
				t.Fatalf("%d events", len(evs))
			}
			ev, at := evs[0], ""
			if !ev.OccurredAt.IsZero() {
				at = ev.OccurredAt.Format(time.RFC3339)
			}
			kept, _ := ev.Metadata["time"].(string)
			if at != tc.at || kept != tc.time || tc.body != "" && (ev.Body != tc.body || ev.Metadata["description"] != "Answer one\ntwo") {
				t.Errorf("at %q, time %q, body %.80q, %v", at, kept, ev.Body, ev.Metadata["description"])
			}
		})
	}
}

// A time in the answer is not the one of the entry, in whatever form that is.
func TestTimeInTheAnswer(t *testing.T) {
	for _, at := range []string{"2024. 3. 9. 오후 3시 4분 5초 GMT+9", "15:04:05 GMT+7 9 thg 3, 2024", "9 มี.ค. 2567 15:04:05 ICT", "۱۲ دی ۱۴۰۲، ۱۵:۰۴:۰۵ (GMT+۱)", "9 sty 2024, 15:04:05 COT"} {
		for _, line := range []string{"2023-01-02 10:00:00 UTC", "2023-01-02 10:00:00"} {
			evs := readActivity(t, activityHTMLEx{}, "Takeout/My Activity/Gemini Apps/MyActivity.html", strings.NewReader(
				htmlCell("Gemini Apps", "Prompted fix my log<br>"+at+"<br><p>Your log says</p><pre>"+line+"\nrestart</pre>", "")))
			if len(evs) != 1 || !evs[0].OccurredAt.IsZero() || evs[0].Metadata["time"] != at || evs[0].Body != "fix my log" {
				t.Errorf("%s: %+v", at, evs)
			}
		}
	}
}

func TestYouTubePageKeepsAll(t *testing.T) {
	evs := readActivity(t, activityHTMLEx{}, "Takeout/YouTube and YouTube Music/history/watch-history.html", strings.NewReader(
		htmlCell("YouTube", `Watched <a href="https://www.youtube.com/watch?v=abc">a</a><br>Mar 9, 2024, 3:04:05 PM CET<br>for a while`, "<b>Products:</b><br>YouTube<br><b>Locations:</b><br>Cafe - Bar")))
	if len(evs) != 1 || evs[0].Metadata["description"] != "for a while" || evs[0].Metadata["location"] != "Cafe" || evs[0].Metadata["location_source"] != "Bar" {
		t.Errorf("%+v", evs)
	}
}

func TestDateNote(t *testing.T) {
	for at, note := range map[string]string{
		"12/11/2024, 12:00:09 p. m. GMT-5": "12/11/2024: read as day/month/year", "11/11/2024, 12:00:09 p. m. GMT-5": "",
		"13/11/2024, 12:00:09 p. m. GMT-5": "", "2-3-2024, 15:04:05 CET": "2-3-2024: read as day/month/year", "2024/11/12, 12:00:09 GMT-5": "", "12.11.2024, 12:00:09 MEZ": "",
	} {
		evs := readActivity(t, activityHTMLEx{}, "Takeout/My Activity/Android/MyActivity.html", strings.NewReader(htmlCell("Android", "Used Clock<br>"+at, "")))
		if got, _ := evs[0].Metadata["date_order"].(string); got != note || evs[0].OccurredAt.IsZero() {
			t.Errorf("%s: %q, %v", at, got, evs[0].OccurredAt)
		}
	}
}

// Every link of a record is in its event, once, and only one to a web page.
func TestActivityHTMLKeepsLinks(t *testing.T) {
	link := func(url string) string { return `<a href="` + url + `">x</a>` }
	const at, bad = "<br>Mar 9, 2024, 3:04:05 PM CET", "javascript:alert(1)"
	for name, tc := range map[string]struct {
		member, header, content, caption string
		links                            []string
		more                             map[string]any
	}{
		"question and answer": {"My Activity/Gemini Apps/MyActivity.html", "Gemini Apps", "Prompted " + link("https://a/1") + link("https://a/2") + "<br>- " + link("https://a/3") + at + "<p>See " + link("https://a/4") + link(bad) + "</p>" + link("https://a/4"), "", []string{"https://a/2", "https://a/3", "https://a/4"}, map[string]any{"url": "https://a/1"}},
		"app":                 {"My Activity/Android/MyActivity.html", "Android", "Used " + link("https://a/1") + "<br>" + link("https://a/2") + at, "", []string{"https://a/2"}, map[string]any{"url": "https://a/1"}},
		"watch":               {"YouTube/history/watch-history.html", "YouTube", "Watched " + link("https://www.youtube.com/watch?v=a") + "<br>" + link("https://a/c") + "<br>" + link("https://a/2") + at, "", []string{"https://a/2"}, map[string]any{"channel_url": "https://a/c"}},
		"pictures":            {"My Activity/Gemini Apps/MyActivity.html", "Gemini Apps", "Prompted x" + at + `<p>see</p><p><a href="https://a/1"><img src=x></a></p>`, "", []string{"https://a/1"}, nil},
		"place and details": {
			"My Activity/Search/MyActivity.html", "Search", "Searched for x" + at,
			"<b>Producten:</b><br>Zoeken<br><b>Locaties:</b><br>In " + link("https://a/1") + " - " + link("https://a/2") + "<br><b>Dingen:</b><br>" + link("https://a/3") + "<br><b>Waarom?</b><br>" + link("https://a/4") + link("https://a/5"),
			[]string{"https://a/2", "https://a/3"},
			map[string]any{"location_url": "https://a/1", "details": "x", "location_source": "x"},
		},
		"older":  {"YouTube/history/watch-history.html", "YouTube", "Watched " + link("https://www.youtube.com/watch?v=a") + at, "<b>Vörur:</b><br>YouTube<br><b>Nánar:</b><br>More", nil, map[string]any{"details": "More"}},
		"search": {"YouTube/history/search-history.html", "YouTube", "Searched for " + link("https://www.youtube.com/results?search_query=a") + "<br>more" + at, "<b>Details:</b><br>From Google Ads<br>other", nil, map[string]any{"ad": true, "details": "other", "subtitles": "more"}},
	} {
		evs := readActivity(t, activityHTMLEx{}, "Takeout/"+tc.member, strings.NewReader(htmlCell(tc.header, tc.content, tc.caption)))
		got, _ := evs[0].Metadata["links"].([]string)
		if len(evs) != 1 || !slices.Equal(got, tc.links) || evs[0].Metadata["text_cut"] != nil {
			t.Errorf("%s: %+v", name, evs)
		}
		for k, v := range tc.more {
			if evs[0].Metadata[k] != v {
				t.Errorf("%s: %s is %v", name, k, evs[0].Metadata[k])
			}
		}
	}
	// More than there is room for.
	evs := readActivity(t, activityHTMLEx{}, "Takeout/My Activity/Gemini Apps/MyActivity.html", strings.NewReader(
		htmlCell("Gemini Apps", "Prompted x"+at+strings.Repeat("<p>"+link("https://a/"+strings.Repeat("y", 100)), 50)+link("https://a/"+strings.Repeat("z", 40<<10)), "")))
	if len(evs) != 1 || evs[0].Metadata["text_cut"] != true || len(evs[0].Metadata["links"].([]string)) != 1 {
		t.Errorf("%+v", evs)
	}
}

// Entries whose time cannot be read stay apart from each other.
func TestUnreadTimesTellEntriesApart(t *testing.T) {
	for _, form := range []string{
		"2024. 1. 2. 오후 %d시 4분 5초 GMT+9", "%d:04:05 GMT+7 2 thg 1, 2024", "2 ม.ค. 2567 %d นาฬิกา 04 นาที 05 วินาที GMT+7",
		"۱۲ دی ۱۴۰۲، ۱۵:۰۴:۰%d (GMT+۱)", "2 Jan 2024, %d:04:05 PTG MYT", "2. sty 2024, %d:04:05 CET",
	} {
		var page strings.Builder
		for hour := 1; hour <= 5; hour++ {
			page.WriteString(htmlCell("YouTube", `Watched <a href="https://www.youtube.com/watch?v=abc">a</a><br><a href="https://www.youtube.com/channel/x">b</a><br>`+fmt.Sprintf(form, hour), ""))
		}
		ids := map[string]bool{}
		for _, ev := range readActivity(t, activityHTMLEx{}, "Takeout/YouTube and YouTube Music/history/watch-history.html", strings.NewReader(page.String())) {
			if at, _ := ev.Metadata["time"].(string); at == "" || !ev.OccurredAt.IsZero() || ev.Metadata["channel"] != "b" {
				t.Errorf("%s: %+v", form, ev)
			}
			ids[ev.ExternalID] = true
		}
		if len(ids) != 5 {
			t.Errorf("%s: %d entries", form, len(ids))
		}
	}
}

// Wherever the text of a record ends, a time that was cut is not taken for one.
func TestTimeAtTheLimit(t *testing.T) {
	for left := range 60 {
		page := htmlCell("Gemini Apps", "Prompted "+strings.Repeat("x", maxCellBytes-len("Gemini Apps")-len("Prompted ")-left)+"<br>Mar 9, 2024, 3:04:05\u202fPM CET<br>answer", "")
		evs := readActivity(t, activityHTMLEx{}, "Takeout/My Activity/Gemini Apps/MyActivity.html", strings.NewReader(page))
		if len(evs) != 1 || evs[0].OccurredAt.Format(time.RFC3339) != "2024-03-09T14:04:05Z" || strings.Contains(evs[0].Body, "\n") {
			t.Errorf("%d bytes before the end: %v, …%s", left, evs[0].OccurredAt, evs[0].Body[len(evs[0].Body)-min(40, len(evs[0].Body)):])
		}
	}
}

// A title or a search that looks like a time is none.
func TestTitleThatLooksLikeATime(t *testing.T) {
	const at = "Mar 9, 2024, 3:04:05 PM CET"
	for _, title := range []string{"Tagesschau 02.01.2024 20:00 HD", "Best of 2023 Mix 10:30 HD", "Jan 2, 2024, 3:04:05 PM CET", "2 sty 2024, 15:04:05 CET"} {
		evs := readActivity(t, activityHTMLEx{}, "Takeout/YouTube and YouTube Music/history/watch-history.html", strings.NewReader(
			htmlCell("YouTube", `Watched <a href="https://www.youtube.com/watch?v=abc">`+title+`</a><br><a href="https://www.youtube.com/channel/x">`+title+`</a><br>`+at, "")))
		if len(evs) != 1 || evs[0].Title != title || evs[0].OccurredAt.Format(time.RFC3339) != "2024-03-09T14:04:05Z" || evs[0].Metadata["channel"] != title {
			t.Errorf("%s: %+v", title, evs)
		}
	}
	evs := readActivity(t, activityHTMLEx{}, "Takeout/My Activity/Search/MyActivity.html", strings.NewReader(
		htmlCell("Search", `Searched for <a href="https://www.google.com/search?q=x">2024-01-02 15:04 UTC to CET</a><br>`+at, "")))
	if len(evs) != 1 || evs[0].Type != "google.search" || evs[0].OccurredAt.IsZero() {
		t.Errorf("%+v", evs)
	}
}

// oneRead hands on as much as fits, as an archive without compression does.
type oneRead struct{ s string }

func (r *oneRead) Read(p []byte) (int, error) {
	n := copy(p, r.s)
	if r.s = r.s[n:]; n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

// Long answers of any length, one after the other, lose none of the records.
func TestLongAnswersOneAfterTheOther(t *testing.T) {
	for _, big := range []int{200_000, 600_000} {
		for _, next := range []int{17_000, 20_000, 34_000, 100} {
			var page strings.Builder
			const cells = 200
			for i := range cells {
				size := next
				if i%50 == 0 {
					size = big
				}
				page.WriteString(htmlCell("Gemini Apps", fmt.Sprintf("Prompted %d<br>Mar 9, 2024, 3:04:05 PM CET<br><p>%s</p>", i, strings.Repeat("x", size)), ""))
			}
			n := 0
			err := activityHTMLEx{}.Extract("MyActivity.html", &oneRead{page.String()}, func(r provider.RawRecord) error {
				if !bytes.Contains(r.Payload, fmt.Appendf(nil, `"Prompted %d"`, n)) {
					t.Fatalf("record %d is %.100s", n, r.Payload)
				}
				n++
				return nil
			})
			if err != nil || n != cells {
				t.Errorf("%d, then %d: %d records, %v", big, next, n, err)
			}
		}
	}
}

// What follows a tag with a great many attributes costs no more than before.
func TestLargeTag(t *testing.T) {
	var tag strings.Builder
	tag.WriteString("<div")
	for i := range 130_000 {
		fmt.Fprintf(&tag, " a%x", i)
	}
	tag.WriteString(">")
	read := func(doc string) time.Duration {
		start, n := time.Now(), 0
		doc += `<div class="outer-cell"><div class="content-cell">` + strings.Repeat("<b a>", 2_000_000) + "Used Clock<script>" + tag.String() + "</div></script></div></div>"
		if err := (activityHTMLEx{}).Extract("MyActivity.html", strings.NewReader(doc), func(r provider.RawRecord) error {
			if n++; !bytes.Contains(r.Payload, []byte("Used Clock")) || bytes.Contains(r.Payload, []byte("text_cut")) {
				t.Errorf("%.200s", r.Payload)
			}
			return nil
		}); err != nil || n != 1 {
			t.Errorf("%d records, %v", n, err)
		}
		return time.Since(start)
	}
	small, large := read(""), read(tag.String())
	if t.Logf("%v after a large tag, %v without", large, small); large > 3*small+time.Second/4 {
		t.Error("a large tag slows down what follows")
	}
}

// A page as long as a person's life is read as a stream, and nothing in it
// takes long or much memory.
func TestHostileActivityHTML(t *testing.T) {
	const mb = 1 << 20
	for name, tc := range map[string]struct {
		doc    string
		events int // at least
	}{
		"open angles":        {strings.Repeat("<", 8*mb), 1},
		"open tag":           {"<div " + strings.Repeat("a=b ", 2*mb), 1},
		"many attributes":    {strings.Repeat("<div "+strings.Repeat("a=b ", 1000)+">", 1000), 1},
		"a long comment":     {htmlCell("a", "b", "c") + "<!--" + strings.Repeat("x", 8*mb), 2},
		"tags in a cell":     {`<div class="outer-cell"><div class="content-cell">` + strings.Repeat("<b><a href=https://a>", mb/2), 1},
		"many cells":         {strings.Repeat(`<div class="outer-cell">`, 200_000), 200_000},
		"lines, full":        {`<div class="outer-cell"><div class="content-cell">` + strings.Repeat("x<br>", maxCellLines) + "y" + strings.Repeat("<br>", 4*mb), 1},
		"lines after a time": {`<div class="outer-cell"><div class="content-cell">` + strings.Repeat("x<br>", maxCellLines+1) + "2024. 3. 9. 오후 3시 4분 5초 GMT+9" + strings.Repeat("<br>", 4*mb), 1},
		"text, full":         {`<div class="outer-cell"><div class="content-cell">` + strings.Repeat("x", maxCellBytes) + strings.Repeat("<br>y", mb/2), 1},
		"long headers":       {strings.Repeat(`<div class="outer-cell"><div class="header-cell">`+strings.Repeat("<br>"+strings.Repeat("x", 130), 1990), 20), 20},
		"links":              {`<div class="outer-cell"><div class="content-cell">` + strings.Repeat("<br><a href=https://a>", mb/2), 1},
	} {
		t.Run(name, func(t *testing.T) {
			var before runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			peak, used := uint64(0), uint64(0)
			atEnd := readerFunc(func([]byte) (int, error) { // the cell is still open here
				runtime.GC()
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				peak = m.HeapAlloc - min(before.HeapAlloc, m.HeapAlloc)
				used = m.TotalAlloc - before.TotalAlloc
				return 0, io.EOF
			})
			start, n := time.Now(), 0
			err := activityHTMLEx{}.Extract("MyActivity.html", io.MultiReader(strings.NewReader(tc.doc), atEnd), func(r provider.RawRecord) error {
				if n++; len(r.Payload) > 2*maxCellBytes {
					t.Errorf("a record of %d bytes", len(r.Payload))
				}
				return nil
			})
			if peak > 3*mb {
				t.Errorf("%d MB held for a page of %d", peak/mb, len(tc.doc)/mb)
			}
			if used > uint64(100*len(tc.doc)+64*mb) { // what is copied again and again
				t.Errorf("%d MB used in all for a page of %d", used/mb, len(tc.doc)/mb)
			}
			if took := time.Since(start); err != nil || n < tc.events || took > time.Minute {
				t.Errorf("%d events, %v, in %v", n, err, took)
			}
			t.Logf("%d events in %v", n, time.Since(start))
		})
	}
}

func TestActivityHTMLMatch(t *testing.T) {
	for member, want := range map[string]bool{
		"Takeout/My Activity/Search/MyActivity.html":            true,
		"Takeout/My Activity/Search/MyActivity (1).html":        true,
		"Takeout/Meine Aktivitäten/Suche/MeineAktivitäten.html": true,
		"Takeout/My Activity/Gemini Apps/report.html":           false,
		"Takeout/Keep/MyActivity notes.html":                    false,
		"Takeout/My Activity/Search/MyActivity.json":            false,
	} {
		if got := (activityHTMLEx{}).Match(member); got != want {
			t.Errorf("%s: %v", member, got)
		}
	}
}

func TestActivityHTMLCaption(t *testing.T) {
	var a activity
	a.caption([]cellLine{
		{words: []byte("loose")},
		{words: []byte("Products:"), bold: true},
		{words: []byte("Search")},
		{words: []byte("Locations:"), bold: true},
		{words: []byte("At this general area - From your device"), link: "https://a.example/"},
	})
	if len(a.Details) != 1 || a.Details[0].Name != "loose" || len(a.LocationInfos) != 1 ||
		a.LocationInfos[0] != (activityLocation{Name: "At this general area", URL: "https://a.example/", Source: "From your device"}) {
		t.Errorf("%+v", a)
	}
}
