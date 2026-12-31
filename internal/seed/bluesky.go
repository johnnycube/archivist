package seed

import (
	"fmt"

	"github.com/johnnycube/archivist/internal/domain"
)

const (
	bskySource = "bluesky"
	bskyMe     = "did:plc:janedoe0demo0archive0"
	bskyWeb    = "https://bsky.app/profile/"
)

// bskyAccount is somebody else's: the export names nobody but by such an id.
func bskyAccount(i int) string {
	return "did:plc:" + (short(handles[i%len(handles)]) + short("plc"+handles[i%len(handles)]))[:24]
}

// bskyPost is a post of somebody else.
func bskyPost(rel domain.Relation, i int) []domain.Target {
	return []domain.Target{{
		Relation: rel, TargetSource: bskySource, TargetExternalID: "post:" + bskyCID("theirs", i),
		TargetURL: bskyWeb + bskyAccount(i) + "/post/" + short(fmt.Sprint("bsky", i))[:13],
	}}
}

func bskyCID(kind string, i int) string {
	return "bafyrei" + short(fmt.Sprint("bluesky", kind, i))
}

// bluesky is an account that is a few years old: the public records of its
// repository, without pictures and handles.
func bluesky(g *gen) {
	base := func(kind string, i int, since int) domain.Event {
		return domain.Event{SourceID: bskySource, ExternalID: kind + ":" + bskyCID(kind, i), Actor: "self", OccurredAt: g.since(since), Metadata: map[string]any{}}
	}
	for i := range 60 {
		ev := base("post", i, 2023)
		ev.Type, ev.Category, ev.Title, ev.Body, ev.ThreadExternalID = "bluesky.post", domain.CategoryContent, "Post", g.pick(tweets), ev.ExternalID
		ev.Metadata["url"] = bskyWeb + bskyMe + "/post/" + short(fmt.Sprint("mine", i))[:13]
		ev.Metadata["languages"] = []string{"en"}
		switch {
		case g.chance(0.3):
			ev.Type, ev.Title, ev.Targets = "bluesky.reply", "Reply to a post", bskyPost(domain.RelationRepliedTo, i)
			ev.Body = g.pick([]string{"same here.", "this is the way.", "do you have a link?", "saved for the weekend.", "ha, exactly."})
			ev.ParentExternalID = ev.Targets[0].TargetExternalID
			ev.ThreadExternalID = ev.ParentExternalID
		case g.chance(0.15):
			ev.Metadata["images"], ev.Metadata["media_descriptions"] = 1, []string{"A loaf of sourdough on a wooden board"}
			ev.Metadata["hashtags"] = []string{"sourdough"}
		}
		g.add(ev)
	}
	for i := range 45 {
		ev := base("like", i, 2023)
		ev.Type, ev.Category, ev.Title, ev.Targets = "bluesky.like", domain.CategoryReaction, "Liked a post", bskyPost(domain.RelationLiked, 100+i)
		g.add(ev)
	}
	for i := range 12 {
		ev := base("repost", i, 2023)
		ev.Type, ev.Category, ev.Title, ev.Targets = "bluesky.repost", domain.CategoryContent, "Reposted a post", bskyPost(domain.RelationShared, 200+i)
		g.add(ev)
	}
	for i := range min(8, len(handles)) {
		ev, did := base("follow", i, 2023), bskyAccount(i)
		ev.Type, ev.Category, ev.Title = "bluesky.follow", domain.CategoryConnection, "Followed "+did
		ev.Targets = []domain.Target{{Relation: domain.RelationFollowed, TargetSource: bskySource, TargetExternalID: did, TargetURL: bskyWeb + did}}
		g.add(ev)
	}
	bskyRest(g, base)
}

func bskyRest(g *gen, base func(kind string, i int, since int) domain.Event) {
	block := base("block", 0, 2024)
	block.Type, block.Category, block.Title = "bluesky.block", domain.CategoryConnection, "Blocked did:web:spam.example"
	block.Metadata["account"], block.Metadata["url"] = "did:web:spam.example", bskyWeb+"did:web:spam.example"
	g.add(block)
	list := base("list", 0, 2024)
	list.Type, list.Category, list.Title, list.Body = "bluesky.list", domain.CategoryConnection, "Created the list Bakers", "People who bake bread"
	list.Metadata["purpose"], list.Metadata["url"] = "curatelist", bskyWeb+bskyMe+"/lists/3kbakers"
	g.add(list)
	g.add(domain.Event{
		SourceID: bskySource, ExternalID: "profile:" + bskyMe, Type: "bluesky.profile", Category: domain.CategoryProfile,
		OccurredAt: g.since(2023), Actor: "self", Title: "Bluesky profile · " + self.Name, Body: "Archives everything, deletes nothing.",
		Metadata: map[string]any{"did": bskyMe, "url": bskyWeb + bskyMe, "display_name": self.Name},
	})
	gate := base("unknown", 0, 2024)
	gate.Type, gate.Category, gate.Title = "bluesky.unknown", domain.CategoryOther, "Unrecognized Bluesky record"
	gate.Metadata["reason"], gate.Metadata["member"] = `a record of type "app.bsky.feed.threadgate"`, "repo.car"
	g.add(gate)
}
