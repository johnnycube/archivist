---
title: Reddit data export in Archivist
linkTitle: Reddit
description: Request your complete Reddit history, import the ZIP of CSV files into Archivist, and search posts, comments, votes, saves and messages.
weight: 8
---

Archivist reads the data export of Reddit, a ZIP of CSV files with your complete history: posts, comments, every vote,
everything you saved, messages and chats. Reddit's own pages and its API stop after about 1,000 entries per list, so this
file is the only way to the older ones.

## Request it

1. Log in on the web and open [reddit.com/settings/data-request](https://www.reddit.com/settings/data-request).
2. Choose the law that applies to you. The file is the same.
3. Choose **I want all of my data**, not a range of dates, which leaves out older votes and saves.
4. Submit the request.

Reddit sends a message with the link to your account, after hours or days, at the latest after 30 days. The link works for
a few days. [Reddit's help](https://support.reddithelp.com/hc/en-us/articles/360043048352) has the details.

## Import it

Choose the source **Reddit** and upload the ZIP unchanged.

## What Archivist makes of it

| File | Event |
|---|---|
| `posts.csv`, `comments.csv` | `reddit.post`, `reddit.comment` |
| `drafts.csv`, `scheduled_posts.csv` | `reddit.draft`, `reddit.scheduled_post` |
| `messages.csv`, `message_headers.csv` | `reddit.message` |
| `chat_history.csv` | `reddit.chat` |
| `post_votes.csv`, `comment_votes.csv` | `reddit.vote.up`, `reddit.vote.down` |
| `poll_votes.csv` | `reddit.poll_vote` |
| `saved_posts.csv`, `saved_comments.csv` | `reddit.save` |
| `hidden_posts.csv` | `reddit.hide` |
| `subscribed_subreddits.csv`, `multireddits.csv` | `reddit.subscribe`, `reddit.multireddit` |
| `friends.csv` | `reddit.friend` |
| `moderated_subreddits.csv`, `approved_submitter_subreddits.csv` | `reddit.moderate` |
| `gilded_content.csv`, `gold_received.csv` | `reddit.gild` |

Every other file, such as `statistics.csv`, `ip_logs.csv` or `purchases.csv`, becomes one `reddit.unknown` entry.

## Good to know

Reddit writes votes, saves and subscriptions without a date. They come at the end of the timeline, and you find them with
the filter for the type, not by date. A vote or a save contains the address of the post, not its title or text.
