---
title: LinkedIn data export in Archivist
linkTitle: LinkedIn
description: Request the complete LinkedIn data archive, import it into Archivist, and search messages, connections, posts, comments and reactions.
weight: 7
---

Archivist reads the CSV files of LinkedIn's data archive: messages, connections, posts, comments, reactions and the stages
of your career. Ask for the larger archive, and wait for the second of the two emails LinkedIn sends.

## Request it

1. Open [Download my data](https://www.linkedin.com/mypreferences/d/download-my-data), or **Me**, **Settings & Privacy**,
   **Data privacy**, **Get a copy of your data**.
2. Choose **Download larger data archive**, not the tick boxes for single topics.
3. Choose **Request archive** and enter your password.

The first email comes after about 10 minutes and leads to a partial archive. The complete one follows within 24 hours;
for some kinds of data LinkedIn names 48 hours. It can be downloaded for 72 hours. [LinkedIn's help](https://www.linkedin.com/help/linkedin/answer/a1339364) has the details.

## Import it

Choose the source **LinkedIn** and upload `Complete_LinkedInDataExport_….zip` unchanged.

## What Archivist makes of it

| File | Event |
|---|---|
| `messages.csv` | `linkedin.message` |
| `Connections.csv`, `Invitations.csv` | `linkedin.connection`, `linkedin.invitation` |
| `Shares.csv`, `Comments.csv`, `Reactions.csv` | `linkedin.post`, `linkedin.comment`, `linkedin.reaction` |
| `Company Follows.csv`, `Member_Follows.csv`, `Hashtag_Follows.csv` | `linkedin.follow` |
| `Saved_Items.csv` | `linkedin.save` |
| `SearchQueries.csv` | `linkedin.search` |
| `Positions.csv`, `Education.csv` | `linkedin.position`, `linkedin.education` |

Everything else becomes `linkedin.unknown`, one entry per file: profile, skills, recommendations, ads, job applications.

## Good to know

Some files have days without a time, such as the date of a connection, and positions and education have only a month or a
year. Such an event stands at the beginning of that day, month or year. Times without a zone are taken as UTC.
