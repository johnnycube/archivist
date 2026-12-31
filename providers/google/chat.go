package google

import (
	"encoding/json"
	"errors"
	"io"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/johnnycube/archivist/internal/bundle"
	"github.com/johnnycube/archivist/internal/domain"
	"github.com/johnnycube/archivist/internal/provider"
)

// Google Chat exports one folder per conversation, "Google Chat/Groups/<Space
// or DM id>/", holding group_info.json (name, members[{name, email}]),
// messages.json ({"messages":[{creator{name, email, user_type}, created_date,
// text, topic_id, message_id, annotations[], attached_files[{original_name,
// export_name}], reactions[]}]}) and the attached files themselves.
// created_date is an English sentence, "Thursday, July 14, 2016 at 5:04:34 PM
// UTC"; other account languages render it differently and stay undated.
// group_info.json is left to generic capture (it is a member list, not an
// event). Classic Hangouts is one file, Hangouts/Hangouts.json, with
// conversations[].events[] and microsecond timestamps.

var chatGroupDirs = []string{"groups", "gruppen", "groupes", "grupos", "gruppi"}

// inChatGroup reports whether member sits in a conversation folder of the
// Google Chat export.
func inChatGroup(member string) bool {
	return dirContains(member, "chat") && anyDirIs(member, chatGroupDirs)
}

// ---- Google Chat ----

type chatEx struct{}

func (chatEx) Match(member string) bool {
	return stem(member, ".json") == "messages" && inChatGroup(member)
}

type chatWrapper struct {
	Group   string          `json:"group"`
	Message json.RawMessage `json:"message"`
}

func (chatEx) Extract(member string, r io.Reader, emit func(provider.RawRecord) error) error {
	group := path.Base(path.Dir(member))
	return bundle.StreamJSONArray(r, []string{"messages"}, func(el json.RawMessage) error {
		payload, err := json.Marshal(chatWrapper{Group: group, Message: el})
		if err != nil {
			return err
		}
		return emit(rec("chat_message", payload))
	}, bundle.ReportSkipped(member, emit))
}

type chatMessage struct {
	Creator struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		UserType string `json:"user_type"`
	} `json:"creator"`
	CreatedDate   string `json:"created_date"`
	Text          string `json:"text"`
	TopicID       string `json:"topic_id"`
	MessageID     string `json:"message_id"`
	MessageState  string `json:"message_state"`
	AttachedFiles []struct {
		OriginalName string `json:"original_name"`
		ExportName   string `json:"export_name"`
	} `json:"attached_files"`
	Annotations []struct {
		URLMetadata *struct {
			URL struct {
				PrivateDoNotAccessOrElseSafeURLWrappedValue string `json:"private_do_not_access_or_else_safe_url_wrapped_value"`
			} `json:"url"`
			Title string `json:"title"`
		} `json:"url_metadata"`
		DriveMetadata *struct {
			Title string `json:"title"`
			ID    string `json:"id"`
		} `json:"drive_metadata"`
	} `json:"annotations"`
	Reactions []struct {
		Emoji struct {
			Unicode string `json:"unicode"`
		} `json:"emoji"`
		ReactorEmails []string `json:"reactor_emails"`
	} `json:"reactions"`
}

// chatDateLayout is Google Chat's created_date: "Thursday, July 14, 2016 at
// 5:04:34 PM UTC".
const chatDateLayout = "Monday, January 2, 2006 at 3:04:05 PM MST"

func parseChatDate(s string) time.Time {
	s = strings.TrimSpace(s)
	if t, err := bundle.ParseTime(chatDateLayout, s); err == nil {
		return t.UTC()
	}
	return parseTime(s)
}

func normalizeChatMessage(base domain.Event, raw provider.RawRecord) ([]domain.Event, error) {
	var w chatWrapper
	if err := json.Unmarshal(raw.Payload, &w); err != nil {
		return nil, err
	}
	var m chatMessage
	if err := json.Unmarshal(w.Message, &m); err != nil {
		return nil, err
	}
	actor := firstNonEmpty(m.Creator.Name, m.Creator.Email)
	if actor == "" && m.Text == "" && len(m.AttachedFiles) == 0 {
		return one(unknown(base, raw, "", nil)), nil
	}
	ev := base
	ev.Type, ev.Category = "google.chat.message", domain.CategoryMessage
	ev.Actor = firstNonEmpty(actor, "unknown")
	ev.OccurredAt = parseChatDate(m.CreatedDate)
	if ev.OccurredAt.IsZero() {
		meta(ev, "created_date", m.CreatedDate)
	}
	ev.Body = m.Text
	ev.Title = "Message in " + firstNonEmpty(w.Group, "Google Chat")
	if strings.HasPrefix(strings.ToLower(w.Group), "dm") {
		ev.Title = "Direct message"
	}
	ev.ThreadExternalID = "g.chat:" + w.Group
	meta(ev, "group", w.Group)
	meta(ev, "email", m.Creator.Email)
	meta(ev, "topic_id", m.TopicID)
	meta(ev, "state", m.MessageState)
	dir := path.Dir(raw.Member)
	var files []string
	for _, f := range m.AttachedFiles {
		name := firstNonEmpty(f.ExportName, f.OriginalName)
		if name == "" {
			continue
		}
		files = append(files, f.OriginalName)
		ev.AddMedia(domain.Media{BlobKey: dir + "/" + name})
	}
	meta(ev, "attachments", strings.Join(files, ", "))
	var links []string
	for _, a := range m.Annotations {
		if a.URLMetadata != nil && a.URLMetadata.URL.PrivateDoNotAccessOrElseSafeURLWrappedValue != "" {
			links = append(links, a.URLMetadata.URL.PrivateDoNotAccessOrElseSafeURLWrappedValue)
		}
		if a.DriveMetadata != nil && a.DriveMetadata.Title != "" {
			meta(ev, "drive_file", a.DriveMetadata.Title)
		}
	}
	meta(ev, "links", strings.Join(links, " "))
	if len(m.Reactions) > 0 {
		var emoji []string
		for _, r := range m.Reactions {
			if r.Emoji.Unicode != "" {
				emoji = append(emoji, r.Emoji.Unicode)
			}
		}
		meta(ev, "reactions", strings.Join(emoji, " "))
	}
	if m.MessageID != "" {
		ev.ExternalID = "g.chat.message:" + m.MessageID
	} else {
		ev.ExternalID = "g.chat.message:" + short(w.Group+"\x00"+when(ev.OccurredAt, m.CreatedDate)+"\x00"+actor+"\x00"+m.Text)
	}
	return one(ev), nil
}

// ---- classic Hangouts ----

type hangoutsEx struct{}

func (hangoutsEx) Match(member string) bool {
	return stem(member, ".json") == "hangouts"
}

// Extract streams one conversation at a time (a conversation with all its
// events is one array element, so a very long one is bounded by the record
// limit). Each event becomes a record of its own: as events of one record,
// all of them would be held at once.
func (hangoutsEx) Extract(member string, r io.Reader, emit func(provider.RawRecord) error) error {
	return bundle.StreamJSONArray(bundle.LongRecords(r), []string{"conversations"}, func(el json.RawMessage) error {
		c, err := openHangouts(el)
		if errors.Is(err, bundle.ErrTooManyValues) {
			return err
		}
		n := 0
		if err == nil && c.events {
			record := c.record()
			err := bundle.EachElement(c.source, c.key, func(e json.RawMessage) error {
				record.Index, record.Event, record.Sender = n, e, c.sender(e)
				n++
				payload, err := json.Marshal(record)
				if err != nil {
					return err
				}
				return emit(rec("hangouts_event", payload))
			})
			if err != nil {
				return err
			}
		}
		if n > 0 {
			return nil
		}
		if err := bundle.CheckRecord(el); err != nil {
			return err
		}
		return emit(rec("hangouts_conversation", el)) // without events, or not readable
	}, bundle.ReportSkipped(member, emit))
}

// hangoutsRecord is an event with what its conversation says of it.
type hangoutsRecord struct {
	Thread string          `json:"thread"`
	Name   string          `json:"name"`
	Title  string          `json:"title"`
	Sender string          `json:"sender"` // the name
	Index  int             `json:"index"`
	Event  json.RawMessage `json:"event"`
}

type hangoutsParticipant struct {
	ID struct {
		ChatID string `json:"chat_id"`
		GaiaID string `json:"gaia_id"`
	} `json:"id"`
	FallbackName string `json:"fallback_name"`
}

type hangoutsConversationInfo struct {
	ID struct {
		ID string `json:"id"`
	} `json:"id"`
	Name            string                `json:"name"`
	Type            string                `json:"type"`
	ParticipantData []hangoutsParticipant `json:"participant_data"`
}

type hangoutsEvent struct {
	EventID  string `json:"event_id"`
	SenderID struct {
		ChatID string `json:"chat_id"`
	} `json:"sender_id"`
	Timestamp   flex   `json:"timestamp"`
	EventType   string `json:"event_type"`
	ChatMessage *struct {
		MessageContent struct {
			Segment []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				LinkData struct {
					LinkTarget string `json:"link_target"`
				} `json:"link_data"`
			} `json:"segment"`
			Attachment []struct {
				EmbedItem struct {
					PlusPhoto struct {
						URL string `json:"url"`
					} `json:"plus_photo"`
				} `json:"embed_item"`
			} `json:"attachment"`
		} `json:"message_content"`
	} `json:"chat_message"`
}

// hangoutsConversation is a conversation without its events, which are the
// array under key of source.
type hangoutsConversation struct {
	info   hangoutsConversationInfo
	names  map[string]string // of the participants, by id
	source json.RawMessage
	key    string
	events bool
}

// openHangouts accepts both layouts: the current
// {"conversation":{"conversation":{…}},"events":[…]} and the older
// {"conversation_state":{"conversation":{…},"event":[…]}}.
func openHangouts(el json.RawMessage) (hangoutsConversation, error) {
	var outer struct {
		Conversation json.RawMessage  `json:"conversation"`
		Events       bundle.ArrayMark `json:"events"`
		State        json.RawMessage  `json:"conversation_state"`
	}
	var current struct {
		Conversation hangoutsConversationInfo `json:"conversation"`
	}
	if err := json.Unmarshal(el, &outer); err != nil {
		return hangoutsConversation{}, err
	}
	if err := decodeIfThere(outer.Conversation, &current); err != nil {
		return hangoutsConversation{}, err
	}
	c := hangoutsConversation{info: current.Conversation, source: el, key: "events", events: bool(outer.Events)}
	if c.info.ID.ID == "" && !c.events && len(outer.State) > 0 {
		var state struct {
			Conversation json.RawMessage  `json:"conversation"`
			Event        bundle.ArrayMark `json:"event"`
		}
		if err := json.Unmarshal(outer.State, &state); err != nil {
			return c, err
		}
		if err := decodeIfThere(state.Conversation, &c.info); err != nil {
			return c, err
		}
		c.source, c.key, c.events = outer.State, "event", bool(state.Event)
	}
	c.names = make(map[string]string, len(c.info.ParticipantData))
	for _, p := range c.info.ParticipantData {
		if p.FallbackName != "" {
			c.names[p.ID.ChatID] = domain.TruncateUTF8(p.FallbackName, domain.MaxTitleBytes)
		}
	}
	return c, nil
}

func decodeIfThere(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		return nil
	}
	return bundle.DecodeRecord(raw, v)
}

// record is what all events say of the conversation, bounded.
func (c hangoutsConversation) record() hangoutsRecord {
	r := hangoutsRecord{
		Thread: domain.CompactExternalID(c.info.ID.ID),
		Name:   domain.TruncateUTF8(c.info.Name, domain.MaxTitleBytes),
		Title:  "Hangouts message",
	}
	var names strings.Builder
	for _, p := range c.info.ParticipantData {
		if p.FallbackName == "" {
			continue
		}
		if names.Len() > domain.MaxTitleBytes {
			break
		}
		if names.Len() > 0 {
			names.WriteString(", ")
		}
		names.WriteString(p.FallbackName)
	}
	if r.Name != "" {
		r.Title = "Message in " + r.Name
	} else if names.Len() > 0 {
		r.Title = "Hangouts with " + domain.TruncateUTF8(names.String(), domain.MaxTitleBytes)
	}
	return r
}

// sender is the name of who sent the event, if the conversation says it.
func (c hangoutsConversation) sender(event json.RawMessage) string {
	var from struct {
		SenderID struct {
			ChatID string `json:"chat_id"`
		} `json:"sender_id"`
	}
	if json.Unmarshal(event, &from) != nil {
		return ""
	}
	return c.names[from.SenderID.ChatID]
}

func normalizeHangoutsEvent(base domain.Event, raw provider.RawRecord) ([]domain.Event, error) {
	var r hangoutsRecord
	if err := json.Unmarshal(raw.Payload, &r); err != nil {
		return nil, err
	}
	var e hangoutsEvent
	if err := json.Unmarshal(r.Event, &e); err != nil {
		return nil, err
	}
	ev := fresh(base)
	ev.OccurredAt = epoch(e.Timestamp, time.Microsecond)
	ev.ThreadExternalID = "g.hangouts:" + r.Thread
	ev.Actor = firstNonEmpty(r.Sender, e.SenderID.ChatID, "unknown")
	meta(ev, "conversation", r.Name)
	meta(ev, "conversation_id", r.Thread)
	key := firstNonEmpty(e.EventID, r.Thread+":"+e.Timestamp.String()+":"+e.SenderID.ChatID+"#"+strconv.Itoa(r.Index))
	if e.ChatMessage == nil {
		// Calls, renames, membership changes: kept visible, not modelled.
		ev.Type, ev.Category = "google.unknown", domain.CategoryOther
		ev.Title = "Hangouts event " + firstNonEmpty(e.EventType, "(untyped)")
		meta(ev, "member", raw.Member)
		meta(ev, "event_type", e.EventType)
		ev.ExternalID = "g.hangouts.event:" + key
		return one(ev), nil
	}
	var b strings.Builder
	var links []string
	for _, s := range e.ChatMessage.MessageContent.Segment {
		switch s.Type {
		case "LINE_BREAK":
			b.WriteByte('\n')
		default:
			b.WriteString(s.Text)
			if s.LinkData.LinkTarget != "" {
				links = append(links, s.LinkData.LinkTarget)
			}
		}
	}
	for _, a := range e.ChatMessage.MessageContent.Attachment {
		if u := a.EmbedItem.PlusPhoto.URL; u != "" {
			ev.AddMedia(domain.Media{URL: u})
		}
	}
	ev.Type, ev.Category = "google.hangouts.message", domain.CategoryMessage
	ev.Title = r.Title
	ev.Body = b.String()
	meta(ev, "links", strings.Join(links, " "))
	ev.ExternalID = "g.hangouts.message:" + key
	return one(ev), nil
}
