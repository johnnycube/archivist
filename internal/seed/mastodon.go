package seed

import (
	"fmt"

	"github.com/johnnycube/archivist/internal/domain"
)

// mastodon is an account on a server of its own: posts, replies, boosts, the
// undated likes and bookmarks of the archive, a few direct messages.
func mastodon(g *gen) {
	mastodonStatuses(g)
	mastodonMarks(g)
	mastodonAccount(g)
}

const (
	mastoHost  = "social.example"
	mastoMe    = "https://" + mastoHost + "/users/janedoe"
	mastoActor = "@janedoe@" + mastoHost
)

var mastoServers = []string{"fosstodon.example", "hachyderm.example", "mastodon.example", "chaos.example"}

// mastoRemote is somebody else's status: the author's handle and its address.
func mastoRemote(i int) (handle, uri string) {
	h, s := handles[i%len(handles)], mastoServers[i%len(mastoServers)]
	return "@" + h + "@" + s, fmt.Sprintf("https://%s/users/%s/statuses/11%016d", s, h, hash64(fmt.Sprint(h, i))%1e16)
}

func mastoTarget(rel domain.Relation, uri string) []domain.Target {
	return []domain.Target{{Relation: rel, TargetSource: "mastodon", TargetExternalID: "status:" + uri, TargetURL: uri}}
}

func mastodonStatuses(g *gen) {
	const src, host, me, actor = "mastodon", mastoHost, mastoMe, mastoActor
	servers, remote, target := mastoServers, mastoRemote, mastoTarget
	for i := 0; i < 70; i++ {
		num := fmt.Sprintf("11%016d", g.counts[src+"/status"]+1)
		g.id(src, "status")
		uri := me + "/statuses/" + num
		ev := domain.Event{
			SourceID: src, ExternalID: "status:" + uri, Type: "mastodon.post", Category: domain.CategoryContent,
			OccurredAt: g.since(2022), Actor: actor, Title: "Post", Body: g.pick(tweets), ThreadExternalID: "status:" + uri,
			Metadata: map[string]any{"visibility": "public", "url": "https://" + host + "/@janedoe/" + num, "language": "en"},
		}
		switch {
		case g.chance(0.2): // reply
			handle, parent := remote(i)
			ev.Type, ev.Title = "mastodon.reply", "Reply to a post on "+servers[i%len(servers)]
			ev.Body = handle[:len(handle)-len(servers[i%len(servers)])-1] + " " + g.pick([]string{"that matches what I saw.", "thank you, bookmarked.", "have you tried the export instead?", "agreed, mostly.", "this fixed it for me too."})
			ev.ParentExternalID, ev.Targets = "status:"+parent, target(domain.RelationRepliedTo, parent)
			ev.Metadata["in_reply_to"], ev.Metadata["mentions"] = parent, []string{handle}
		case g.chance(0.08): // followers only, behind a warning
			ev.Title = "CW: " + g.pick([]string{"Food", "Politics", "Spoilers", "Long post"})
			ev.Metadata["visibility"], ev.Metadata["content_warning"], ev.Metadata["sensitive"] = "private", ev.Title[4:], true
		case g.chance(0.06): // poll
			ev.Title, ev.Body = "Poll", "Tabs or spaces?\n\n• Tabs (12)\n• Spaces (19)"
			ev.Metadata["poll"] = map[string]any{"multiple": false, "options": []map[string]any{{"name": "Tabs", "votes": 12}, {"name": "Spaces", "votes": 19}}}
		case g.chance(0.12): // with a picture
			ev.Media = []domain.Media{g.picture(src, fmt.Sprintf("media_attachments/files/%s/original/%s.png", num[2:8], short(uri)[:12]), pictureStyle(i%4))}
			ev.Metadata["media_descriptions"] = []string{"A generated picture of the demo archive"}
			ev.Metadata["hashtags"] = []string{"photography"}
		}
		g.add(ev)
	}

	for i, text := range []string{"shall we move the call to Thursday?", "sent you the notes by mail.", "see you at the meetup!"} {
		handle, _ := remote(i + 3)
		uri := fmt.Sprintf("%s/statuses/12%016d", me, i+1)
		g.add(domain.Event{
			SourceID: src, ExternalID: "status:" + uri, Type: "mastodon.direct", Category: domain.CategoryMessage,
			OccurredAt: g.since(2024), Actor: actor, Title: "Direct message", Body: handle + " " + text, ThreadExternalID: "status:" + uri,
			Metadata: map[string]any{"visibility": "direct", "mentions": []string{handle}},
		})
	}
}

// mastodonMarks are the boosts and what the archive lists as addresses
// without a date: likes and bookmarks.
func mastodonMarks(g *gen) {
	const src, me, actor = "mastodon", mastoMe, mastoActor
	servers, remote, target := mastoServers, mastoRemote, mastoTarget
	for i := 0; i < 24; i++ {
		_, uri := remote(i + 100)
		at := g.since(2022)
		g.add(domain.Event{
			SourceID: src, ExternalID: fmt.Sprintf("boost:%s/statuses/13%016d/activity", me, i+1), Type: "mastodon.boost", Category: domain.CategoryContent,
			OccurredAt: at, Actor: actor, Title: "Boosted a post on " + servers[(i+100)%len(servers)],
			Targets: target(domain.RelationShared, uri), Metadata: map[string]any{"visibility": "public", "boosted": uri},
		})
	}
	for i := 0; i < 30; i++ {
		_, uri := remote(i + 200)
		g.add(domain.Event{
			SourceID: src, ExternalID: "like:" + uri, Type: "mastodon.like", Category: domain.CategoryReaction,
			Title: "Liked a post on " + servers[(i+200)%len(servers)], Targets: target(domain.RelationLiked, uri), Metadata: map[string]any{"status": uri},
		})
	}
	for i := 0; i < 8; i++ {
		_, uri := remote(i + 200) // some of what was liked
		g.add(domain.Event{
			SourceID: src, ExternalID: "bookmark:" + uri, Type: "mastodon.bookmark", Category: domain.CategorySave,
			Title: "Bookmarked a post on " + servers[(i+200)%len(servers)], Targets: target(domain.RelationSaved, uri), Metadata: map[string]any{"status": uri},
		})
	}
}

func mastodonAccount(g *gen) {
	const src, host, me, actor = "mastodon", mastoHost, mastoMe, mastoActor
	g.add(domain.Event{
		SourceID: src, ExternalID: "profile:" + me, Type: "mastodon.profile", Category: domain.CategoryProfile,
		OccurredAt: g.since(2022).AddDate(-1, 0, 0), Actor: actor, Title: "Mastodon profile · " + self.Name,
		Body:  "Archives everything, deletes nothing. Go, Svelte, sourdough.",
		Media: []domain.Media{g.picture(src, "avatar.png", styleBlocks), g.picture(src, "header.png", styleLandscape)},
		Metadata: map[string]any{
			"url": "https://" + host + "/@janedoe", "username": "janedoe", "display_name": self.Name,
			"fields": []map[string]string{{"name": "Web", "value": "janedoe.example"}, {"name": "Pronouns", "value": "she/her"}},
		},
	})
	g.add(domain.Event{
		SourceID: src, ExternalID: "unknown:activity:" + short(me + "/delete")[:16], Type: "mastodon.unknown", Category: domain.CategoryOther,
		Title:    "Unrecognized Mastodon record",
		Metadata: map[string]any{"reason": `activity of type "Delete"`, "member": "outbox.json", "bytes": 164, "preview": `{"id":"` + me + `/statuses/1100000000000000000/activity","type":"Delete","actor":"` + me + `"}`},
	})
}
