---
title: Archivist
statement: Archivist is a self-hosted archive for the data exports of your accounts.
lead: >-
  Google Takeout, WhatsApp, Instagram, Reddit and ten other services let you export your own data.
  Archivist reads these exports, keeps the originals, and puts every message, post, search, play and trip on one timeline
  that you can search and filter.

# One invented day. The exports were generated, imported into Archivist 0.1.0, and the events, their types and record
# ids below are what it made of them. Counts and years are those of the whole invented archive.
day:
  heading: One Saturday from seven exports
  intro: >-
    Mira Example does not exist. Her exports are synthetic, the events are what Archivist made of them. Tick boxes to see
    what came out of which export. Open a file name to see the record as the service wrote it; long ones are shortened.
  events: 16
  boxes:
    - { id: google, name: Google, file: takeout-20240302T101512Z-001.zip, years: 2017–2024, count: "13,625" }
    - { id: instagram, name: Instagram, file: instagram-mira.example-2024-02-27-a1B2c3D4.zip, years: 2018–2024, count: "3,662" }
    - { id: whatsapp, name: WhatsApp, file: WhatsApp Chat with Jana.zip, years: 2020–2024, count: "5,402" }
    - { id: reddit, name: Reddit, file: export_mira_example_20240225.zip, years: 2016–2024, count: "2,562" }
    - { id: spotify, name: Spotify, file: my_spotify_data.zip, years: 2019–2024, count: "9,004" }
    - { id: chatgpt, name: ChatGPT, file: chatgpt-2024-02-28-export.zip, years: 2023–2024, count: "622" }
    - { id: telegram, name: Telegram, file: DataExport_2024-02-26.zip, years: 2021–2024, count: "1,703" }
  entries:
    - time: "06:51"
      box: google
      title: Purchased Offline Trail Maps
      type: google.play.activity
      file: My Activity/Google Play Store/MyActivity.json
      id: g.play.activity:2023-09-16T06:51:08Z:da7f0eeac405bd52
      record: |
        {
          "header": "Google Play Store",
          "title": "Purchased Offline Trail Maps",
          "titleUrl": "https://play.google.com/store/apps/details?id=org.example.maps",
          "time": "2023-09-16T06:51:08.000Z",
          "products": ["Google Play Store"],
          "activityControls": ["Web & App Activity"]
        }
    - time: "08:12"
      box: google
      title: Traveled cycling (23.4 km)
      type: google.location.trip
      file: Semantic Location History/2023/2023_SEPTEMBER.json
      id: g.location.trip:2023-09-16T08:12:00Z:59e027c288361b98
      record: |
        {
          "activitySegment": {
            "startLocation": { "latitudeE7": 512000000, "longitudeE7": 137000000 },
            "endLocation": { "latitudeE7": 513100000, "longitudeE7": 138200000 },
            "duration": {
              "startTimestamp": "2023-09-16T08:12:00.000Z",
              "endTimestamp": "2023-09-16T09:23:00.000Z"
            },
            "distance": 23400,
            "activityType": "CYCLING",
            "confidence": "HIGH"
          }
        }
    - time: "09:23"
      box: google
      title: Visited Alder Reservoir
      type: google.location.visit
      file: Semantic Location History/2023/2023_SEPTEMBER.json
      id: g.location.visit:2023-09-16T09:23:00Z:d491c1a82cc4130a
      record: |
        {
          "placeVisit": {
            "location": {
              "latitudeE7": 513100000, "longitudeE7": 138200000,
              "placeId": "ChIJSYNTHETIC0000000000000", "name": "Alder Reservoir"
            },
            "duration": {
              "startTimestamp": "2023-09-16T09:23:00.000Z",
              "endTimestamp": "2023-09-16T10:15:00.000Z"
            },
            "placeConfidence": "HIGH_CONFIDENCE",
            "visitConfidence": 90
          }
        }
    - time: "09:41"
      box: instagram
      title: Instagram post
      body: 23 km before breakfast. The reservoir had no one on it but a heron.
      picture: { src: images/reservoir.webp, alt: A drawing of a bicycle on the shore of a lake with mountains behind it }
      type: instagram.post
      file: your_instagram_activity/media/posts_1.json
      id: post:media/posts/202309/378114902_n.jpg
      record: |
        {
          "media": [
            {
              "uri": "media/posts/202309/378114902_n.jpg",
              "creation_timestamp": 1694857280,
              "title": "23 km before breakfast. The reservoir had no one on it but a heron."
            }
          ]
        }
    - time: "10:27"
      box: whatsapp
      title: Jana
      body: Are you back? I have rolls
      type: whatsapp.message
      file: WhatsApp Chat with Jana.txt
      id: msg:f902160498c1891e8f02:1
      record: |
        9/16/23, 10:27 AM - Jana: Are you back? I have rolls
    - time: "10:29"
      box: whatsapp
      title: Mira
      body: Ten minutes. The rear wheel clicks and I am riding slowly
      type: whatsapp.message
      file: WhatsApp Chat with Jana.txt
      id: msg:f61fbf2e7bb0defc13af:1
      record: |
        9/16/23, 10:29 AM - Mira: Ten minutes. The rear wheel clicks and I am riding slowly
    - time: "11:04"
      box: google
      title: Searched Google
      body: rear wheel clicks under load
      type: google.search
      file: My Activity/Search/MyActivity.json
      id: g.search:2023-09-16T11:04:31Z:5801c846270df0a9
      record: |
        {
          "header": "Search",
          "title": "Searched for rear wheel clicks under load",
          "titleUrl": "https://www.google.com/search?q=rear+wheel+clicks+under+load",
          "time": "2023-09-16T11:04:31.000Z",
          "products": ["Search"],
          "activityControls": ["Web & App Activity"]
        }
    - time: "12:18"
      box: reddit
      title: Rear wheel clicks once per turn, only under load
      body: Spokes feel even. New cassette in June. What do I check first?
      type: reddit.post
      file: posts.csv
      id: post:16k8w3q
      record: |
        id,permalink,date,ip,subreddit,gildings,title,url,body
        16k8w3q,https://www.reddit.com/r/bikewrench/comments/16k8w3q/rear_wheel_clicks_once_per_turn_under_load/,2023-09-16 12:18:44 UTC,,bikewrench,0,"Rear wheel clicks once per turn, only under load",,Spokes feel even. New cassette in June. What do I check first?
    - time: "13:02"
      box: chatgpt
      events: 2
      title: Cassette lockring torque
      body: How tight does a cassette lockring have to be? Most lockrings are marked 40 Nm. Read the number on yours and use a torque wrench.
      type: chatgpt.message, two of them
      file: conversations.json
      id: msg:dcfb8cfe-c165-4eb9-a1db-f0c619770332 and the answer
      record: |
        "message": {
          "id": "dcfb8cfe-c165-4eb9-a1db-f0c619770332",
          "author": { "role": "user", "metadata": {} },
          "create_time": 1694869370.5,
          "content": {
            "content_type": "text",
            "parts": ["How tight does a cassette lockring have to be?"]
          },
          "status": "finished_successfully"
        }
    - time: "15:40"
      box: google
      title: Truing a wheel without a stand
      type: google.youtube.watch
      file: YouTube and YouTube Music/history/watch-history.json
      id: yt.watch:2023-09-16T15:40:12Z:5c7c3f88ec2cb581
      record: |
        {
          "header": "YouTube",
          "title": "Watched Truing a wheel without a stand",
          "titleUrl": "https://www.youtube.com/watch?v=f46f77f4950",
          "subtitles": [{ "name": "Example Workshop", "url": "https://www.youtube.com/channel/UCsynthetic" }],
          "time": "2023-09-16T15:40:12.000Z",
          "products": ["YouTube"],
          "activityControls": ["YouTube watch history"]
        }
    - time: "18:06"
      box: spotify
      events: 4
      title: 4 tracks played
      body: Night Train, Harbour Lights, Low Water, Slow Morning
      type: spotify.play, four of them
      file: Spotify Extended Streaming History/Streaming_History_Audio_2023_4.json
      id: play:1694887570:8ab88add4526:221000 and three more
      record: |
        {
          "ts": "2023-09-16T18:06:10Z",
          "platform": "android",
          "ms_played": 221000,
          "master_metadata_track_name": "Night Train",
          "master_metadata_album_artist_name": "The Placeholders",
          "master_metadata_album_album_name": "Rails",
          "spotify_track_uri": "spotify:track:2222222222222222222222"
        }
    - time: "19:47"
      box: telegram
      title: Tom
      body: I have the cassette tool. Come by tomorrow at ten, bring the wheel.
      type: telegram.message
      file: DataExport_2024-02-26/result.json
      id: msg:2002:1441
      record: |
        {
          "id": 1441,
          "type": "message",
          "date": "2023-09-16T19:47:05",
          "date_unixtime": "1694893625",
          "from": "Tom",
          "from_id": "user2002",
          "text": "I have the cassette tool. Come by tomorrow at ten, bring the wheel."
        }
---

## The same day in the app

![The timeline of Archivist filtered to 16 September 2023: a search box, date fields and filters on the left, a stacked bar of the day's sources above, and the day's events as cards, newest first](images/home-day.webp)

Each event keeps its place in its own service and joins the others by time. You narrow the timeline by words, dates,
source, category and type, or by clicking into the bars above it. The address in the browser carries the filters, so a
view can be bookmarked. [How search and filters work](/docs/timeline/)

Archivist stores the ZIP you uploaded next to the events. When a later release reads a file better, *Reprocess* runs the
new reader over the stored original, and you do not request the export again. A file that no reader knows becomes an
entry of its own.

## Run it

You need Docker with the Compose plugin, version 2.24 or newer. The stack is two containers, the app and PostgreSQL, and
listens on `127.0.0.1:8080`.

```sh
git clone --branch v{{< version >}} https://github.com/johnnycube/archivist
cd archivist
cp .env.example .env
echo 'COMPOSE_FILE=docker-compose.yml:deploy/compose.registry.yml' >> .env
echo 'ARCHIVIST_IMAGE=ghcr.io/johnnycube/archivist:{{< version >}}' >> .env
docker compose up -d
docker compose exec app /app/archivist admin create-user -email you@example.org
```

The last command prints a password. [Getting started](/docs/getting-started/) goes on from there to the first import,
and [Run it behind a reverse proxy](/docs/production/) to a server that other people use.

## What it reads

[Reddit](/docs/sources/reddit/), [X (Twitter)](/docs/sources/twitter/), [Instagram](/docs/sources/instagram/),
[Facebook](/docs/sources/facebook/), [Google Takeout](/docs/sources/google/) with YouTube, Search, Maps, Chrome, Keep,
Chat and Photos, [WhatsApp](/docs/sources/whatsapp/), [Telegram](/docs/sources/telegram/),
[Snapchat](/docs/sources/snapchat/), [Discord](/docs/sources/discord/), [TikTok](/docs/sources/tiktok/),
[Spotify](/docs/sources/spotify/), [LinkedIn](/docs/sources/linkedin/), [Mastodon](/docs/sources/mastodon/),
[ChatGPT](/docs/sources/chatgpt/) and
[Claude](/docs/sources/claude/).

Each page says where to request the export, which format to choose and what Archivist makes of it. Read it before you
ask for your data: several services send HTML unless you pick JSON, and Archivist cannot read the HTML.

## What it does not do

Archivist fetches nothing. It has no connection to your accounts and no API keys; you request every export yourself and
upload the file, again whenever you want newer data.

Only the Facebook reader was written against a real export. The other 13 were written from the documented formats and
tested with synthetic files, and the import form marks them as experimental. Expect gaps, and keep the ZIP until you
have looked at the result.

There is no mobile app, no second factor, no password reset by email, and no encryption of the stored data: the archive
is as private as the disk and the server it is on. Read [Security and privacy](/docs/security/) before you put years of
messages on a machine.

Use something else if you want a photo library (Immich, PhotoPrism), an archive for Gmail, calendar or contacts
(Archivist leaves those parts of a Takeout unread), or if you want to look at one export once: choose HTML when you
request it, and the service sends you pages that open in a browser.
