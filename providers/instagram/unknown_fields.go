package instagram

import (
	"bytes"
	"encoding/json"
	"strings"
)

// part is an object of a record: what is in each of its fields that are known.
// Under "*" is what is in any other one.
type part map[string]*part

// isRead stands for a field that the caller looks at.
var isRead = &part{}

// The parts of a record of a collection, in its two forms.
var (
	flatRecord     = part{"title": isRead, "string_map_data": {"*": {"href": isRead, "value": isRead, "timestamp": isRead}}}
	labelledRecord = part{"timestamp": isRead, "fbid": isRead, "label_values": labelPart()}
)

// labelPart is a meta.LabelValue, which can hold others.
func labelPart() *part {
	p := part{"label": isRead, "value": isRead, "href": isRead, "title": isRead, "timestamp_value": isRead}
	p["dict"] = &p
	return &p
}

// hasMore tells whether a record that could be decoded has something in a field
// that is not known, at whatever level: that is lost in decoding.
func hasMore(record json.RawMessage, known part) bool {
	dec := json.NewDecoder(bytes.NewReader(record))
	dec.UseNumber()
	return moreIn(dec, &known)
}

// moreIn reads a value; in is nil for one in a field that is not known.
func moreIn(dec *json.Decoder, in *part) bool {
	t, err := dec.Token()
	if err != nil {
		return true
	}
	open, isDelim := t.(json.Delim)
	if !isDelim {
		return in == nil && t != nil && t != "" && t != false && t != json.Number("0")
	}
	for dec.More() {
		inside := in
		if open == '{' {
			name, err := dec.Token()
			if err != nil {
				return true
			}
			inside = in.field(name)
		}
		if moreIn(dec, inside) {
			return true
		}
	}
	_, err = dec.Token() // the end
	return err != nil
}

func (p *part) field(name json.Token) *part {
	if p == nil || p == isRead {
		return p
	}
	s, _ := name.(string)
	if len(s) <= len("string_map_data") {
		if f, ok := (*p)[strings.ToLower(s)]; ok { // as json.Unmarshal takes them
			return f
		}
	}
	return (*p)["*"]
}
