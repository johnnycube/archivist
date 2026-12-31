# High-volume events are folded on the timeline, not hidden

- Status: accepted
- Date: 2026-12-31

## Context

A listening or watch history (`spotify.play`, `google.youtube.watch`,
`tiktok.watch`) can hold hundreds of thousands of events, more than
everything else a person has. The platform list left open how such events
should appear, as they can bury a message or a photo of the same day.

Since then the timeline folds runs on the server (`app.CollapseRule`), the
overview draws one small chart per source on a compressed scale when one of
them dominates, and category, type, source and connection are filters. The
question was whether consumption events need more: to be hidden by default, a
daily summary instead of the events, or a sampled import.

## Decision

They get no other treatment than folding.

- **Every event is imported and shown.** Nothing is sampled, and nothing is
  hidden by default: a timeline that leaves something out without saying so
  looks like an import that lost it.
- **Runs are folded.** Three or more consumption events of one source and type
  in a row, on one day and at most 30 minutes apart, are one card with the
  count and some titles; it opens to its events. It is on by default and can be
  switched off in the browser.
- **Nothing is stored for it.** Folding is a rule at read time. Another rule
  needs no migration and no new import.

## Consequences

- An evening of music is one card, and so a day with thousands of plays is a
  handful of them.
- Two histories at the same time, such as videos while music plays, interrupt
  each other's runs and fold less. The filters help there.
- The filters say what to show. There is none for "everything but": who wants to
  see all but music selects the other sources or categories.
- Search, export and the counts are about events, not cards.
- A daily summary stays possible, as another rule at read time.
