package bundle

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestEachElement(t *testing.T) {
	for doc, want := range map[string]string{
		`{"x":[9],"messages":[1,{"messages":[2]},"3"],"y":{"messages":[4]}}`: `1 {"messages":[2]} "3"`,
		`{"Messages":[1,2]}`:      "1 2", // as json.Unmarshal takes it
		`{"messages":[]}`:         "",
		`{"messages":null,"x":1}`: "",
		`{"x":"` + strings.Repeat("a", 2*maxTokenBytes) + `","messages":[1]}`: "1",
	} {
		var got []string
		err := EachElement(json.RawMessage(doc), "messages", func(m json.RawMessage) error {
			got = append(got, string(m))
			return nil
		})
		if s := strings.Join(got, " "); err != nil || s != want {
			t.Errorf("%.60s: %q, %v, want %q", doc, s, err, want)
		}
	}
	stop := errors.New("stop")
	if err := EachElement(json.RawMessage(`{"a":[1,2]}`), "a", func(json.RawMessage) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("the error of the caller is lost: %v", err)
	}
}

func TestLongRecords(t *testing.T) {
	long := `[{"a":[1` + strings.Repeat(",1", MaxRecordValues) + `]}]`
	count := func(doc string, wrap bool) (n int, err error) {
		r := strings.NewReader(doc)
		if wrap {
			err = StreamJSONArray(LongRecords(r), nil, func(el json.RawMessage) error {
				if err := CheckRecord(el); !errors.Is(err, ErrTooManyValues) {
					t.Errorf("CheckRecord = %v", err)
				}
				if err := DecodeRecord(el, new(any)); !errors.Is(err, ErrTooManyValues) {
					t.Errorf("DecodeRecord = %v", err)
				}
				return EachElement(el, "a", func(json.RawMessage) error { n++; return nil })
			}, nil)
			return n, err
		}
		return 0, StreamJSONArray(r, nil, func(json.RawMessage) error { return nil }, nil)
	}
	if n, err := count(long, true); err != nil || n != MaxRecordValues+1 {
		t.Errorf("%d elements, %v", n, err)
	}
	if _, err := count(long, false); !errors.Is(err, ErrTooManyValues) {
		t.Errorf("without LongRecords: %v", err)
	}
	// The limit in bytes stays the one of the import.
	r := LongRecords(&limitReader{ctx: context.Background(), r: strings.NewReader(`["` + strings.Repeat("a", 2000) + `"]`), remaining: -1, maxRecord: 1000})
	if err := StreamJSONArray(r, nil, func(json.RawMessage) error { return nil }, nil); !errors.Is(err, ErrRecordTooLarge) {
		t.Errorf("bytes: %v", err)
	}
}

func TestTokenLimit(t *testing.T) {
	doc := `["` + strings.Repeat("a", maxTokenBytes+1) + `"]`
	dec := NewRecordLimitedDecoder(strings.NewReader(doc), 0)
	if _, err := dec.Token(); err != nil {
		t.Fatal(err)
	}
	if _, err := dec.Token(); !errors.Is(err, ErrRecordTooLarge) {
		t.Errorf("Token = %v", err)
	}
}

func TestArrayMark(t *testing.T) {
	for in, want := range map[string]string{`[]`: "false", `[ ]`: "false", `[ 1]`: "true", `null`: "false", `{}`: "error", `1`: "error"} {
		var m ArrayMark
		got := "false"
		if err := json.Unmarshal([]byte(in), &m); err != nil {
			got = "error"
		} else if m {
			got = "true"
		}
		if got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// EachElement and Member find what json.Unmarshal finds.
func FuzzMember(f *testing.F) {
	for _, doc := range []string{
		`{"a":[1,"]",{"a":[2]},[],null,-1.5e3 , true]}`, ` { "b" : "\\\"" , "A" : [ [ 1 , 2 ] , "x" ] } `, `{"a":[1],"a":[2]}`, `{"\u0061":[1]}`, `{}`, `[]`, `1`, `"a"`,
		`{"a":{"a":1}}`, `{"":{},"a":[]}`,
	} {
		f.Add([]byte(doc))
	}
	f.Fuzz(func(t *testing.T, doc []byte) {
		var got []json.RawMessage
		err := EachElement(doc, "a", func(el json.RawMessage) error { got = append(got, el); return nil })
		if !json.Valid(doc) || err != nil {
			return // it must only not crash
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(doc, &fields) != nil {
			return
		}
		value, names := json.RawMessage(nil), 0
		for name, v := range fields {
			if strings.EqualFold(name, "a") {
				value, names = v, names+1
			}
		}
		if names > 1 {
			return // the last one counts, which the map does not know
		}
		if string(Member(doc, "a")) != string(value) {
			t.Fatalf("%s: %q, want %q", doc, Member(doc, "a"), value)
		}
		var want []json.RawMessage
		if len(value) == 0 || value[0] != '[' {
			value = json.RawMessage("[]")
		}
		if err := json.Unmarshal(value, &want); err != nil || len(want) != len(got) {
			t.Fatalf("%s: %q, want %q", doc, got, want)
		}
		for i := range want {
			if string(got[i]) != string(want[i]) {
				t.Fatalf("%s: %q, want %q", doc, got, want)
			}
		}
	})
}
