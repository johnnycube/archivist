# Reddit

How to request the export, and what Archivist reads from it, is in the
documentation: <https://archivist.johanneskueber.com/docs/sources/reddit/>
(source: [`site/content/docs/sources/reddit.md`](../site/content/docs/sources/reddit.md)).

For contributors:

- Reddit is a `Bundle` provider. The developer API is not used: its listings
  end after about 1,000 entries and do not cover votes, saves and messages.
- `providers/reddit/reddit.go` has one extractor per known CSV. Another file is
  one `csv(...)` line and a `Normalize` case; until then it is captured as
  `reddit.unknown`, and reprocessing an import maps it later.
- The `link` and `parent` columns of `comments.csv` (a post URL or a
  `t1_`/`t3_` fullname) are reduced to the `post:<id>` and `comment:<id>` ids of
  the provider's own events, so replies and threads resolve within the archive.
- The tests use synthetic fixtures only; see [`platforms.md`](./platforms.md).
