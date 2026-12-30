#!/usr/bin/env python3
"""Writes the seven exports of Mira Example, who does not exist, as the services would send them.

Usage: exports.py DIRECTORY

The Saturday of the home page comes from the records in content/_index.md, so the page and its screenshots show the same
day. The rest is filler from a fixed seed: the same ZIPs come out every time.
"""
import json
import random
import re
import sys
import zipfile
from datetime import datetime, timedelta, timezone
from pathlib import Path

SITE = Path(__file__).resolve().parent.parent
SATURDAY = datetime(2023, 9, 16, tzinfo=timezone.utc)
END = datetime(2024, 2, 24, tzinfo=timezone.utc)
rng = random.Random(16092023)

TRACKS = [("Night Train", "The Placeholders", "Rails"), ("Harbour Lights", "The Placeholders", "Rails"),
          ("Low Water", "Fixture Quartet", "Tides"), ("Slow Morning", "Fixture Quartet", "Tides"),
          ("Gravel Road", "Ada Sample", "Uphill"), ("Second Breakfast", "Ada Sample", "Uphill")]
VIDEOS = ["Truing a wheel without a stand", "Sourdough for people with jobs", "How canal locks work",
          "Sharpening a kitchen knife", "Fixing a leaking tap", "A night train to Vienna", "Pruning an old apple tree"]
SEARCHES = ["train to leipzig sunday", "how long to boil beetroot", "bike shop open saturday", "alder reservoir circular route",
            "tent pole repair sleeve", "library opening hours", "tomato leaves curling", "chain wear indicator"]
CHAT = ["Did you water the tomatoes?", "Yes, this morning", "Train is late, start without me", "Bring the blue thermos",
        "Found your glove, it was in the pannier", "Soup or pasta?", "Soup", "I am at the platform", "Two more stops",
        "The neighbour has our parcel", "Can you send me the route?", "Sent. The last hill is steep"]
POSTS = ["First frost on the allotment.", "The canal is empty for repairs.", "New bar tape, badly wrapped.",
         "Forty jars of plums.", "The night train was on time."]
COMMENTS = ["Check the freehub before you buy a wheel.", "Same here, it was a loose spoke.", "Grease the threads, always.",
            "I use an old inner tube for that.", "Which tyre width is that?"]
SUBREDDITS = ["bikewrench", "allotment", "Breadit", "trains"]
QUESTIONS = [("Beetroot soup for six", "How much beetroot for six people?", "About 1.2 kg, before peeling."),
             ("Packing list for a hut", "What do I need for two nights in a hut?", "A sleeping bag liner, a head torch and slippers."),
             ("Apple tree pruning", "When do I prune an old apple tree?", "In late winter, on a dry day without frost.")]


def saturday():
    """The records of the home page, by the file they are in."""
    text = (SITE / "content/_index.md").read_text()
    out = {}
    for entry in text.split("\n    - time: ")[1:]:
        entry += "\n"
        file = re.search(r"^      file: (.+)$", entry, re.M)[1]
        record = re.search(r"^      record: \|\n((?:        .*\n|\n)+)", entry, re.M)[1]
        out.setdefault(file, []).append(re.sub(r"^ {8}", "", record, flags=re.M).strip())
    return out


def times(first_year, per_month):
    """Times from the first year on, about so many a month, none on the Saturday."""
    at = datetime(first_year, 1, 9, 7, tzinfo=timezone.utc)
    while True:
        at += timedelta(minutes=rng.expovariate(1 / (30 * 24 * 60 / per_month)))
        if at >= END:
            return
        if at.date() != SATURDAY.date():
            yield at.replace(hour=rng.choice([7, 8, 9, 11, 12, 13, 16, 17, 18, 19, 20, 21]), microsecond=0)


def iso(at):
    return at.strftime("%Y-%m-%dT%H:%M:%SZ")


def activity(product, title, at, url):
    return {"header": product, "title": title, "titleUrl": url, "time": iso(at), "products": [product]}


def google(day):
    youtube = [json.loads(r) for r in day["YouTube and YouTube Music/history/watch-history.json"]]
    youtube += [activity("YouTube", f"Watched {rng.choice(VIDEOS)}", at, f"https://www.youtube.com/watch?v={rng.getrandbits(44):011x}")
                for at in times(2017, 45)]
    search = [json.loads(r) for r in day["My Activity/Search/MyActivity.json"]]
    for at in times(2018, 30):
        words = rng.choice(SEARCHES)
        search.append(activity("Search", f"Searched for {words}", at, "https://www.google.com/search?q=" + words.replace(" ", "+")))
    places = "Semantic Location History/2023/2023_SEPTEMBER.json"
    return {
        "Takeout/YouTube and YouTube Music/history/watch-history.json": youtube,
        "Takeout/My Activity/Search/MyActivity.json": search,
        "Takeout/My Activity/Google Play Store/MyActivity.json": [json.loads(r) for r in day["My Activity/Google Play Store/MyActivity.json"]],
        f"Takeout/{places}": {"timelineObjects": [json.loads(r) for r in day[places]]},
    }


def instagram(day):
    name = "your_instagram_activity/media/posts_1.json"
    posts = [json.loads(r) for r in day[name]]
    files = {posts[0]["media"][0]["uri"]: (SITE / "screenshots/heron.jpg").read_bytes()}
    for i, at in enumerate(times(2018, 3)):
        posts.append({"media": [{"uri": f"media/posts/{at:%Y%m}/{370000000 + i}_n.jpg", "creation_timestamp": int(at.timestamp()),
                                 "title": rng.choice(POSTS)}]})
    likes = [{"title": rng.choice(["allotment.example", "canal.example", "slow.trains"]),
              "string_list_data": [{"href": f"https://www.instagram.com/p/{rng.getrandbits(40):010x}/", "value": "\u00e2\u009d\u00a4",
                                    "timestamp": int(at.timestamp())}]} for at in times(2018, 25)]
    return files | {name: posts, "your_instagram_activity/likes/liked_posts.json": {"likes_media_likes": likes}}


def whatsapp(day):
    lines = [(SATURDAY + timedelta(hours=10), line) for line in day["WhatsApp Chat with Jana.txt"]]
    for at in times(2020, 60):
        hour = at.strftime("%I:%M %p").lstrip("0")
        lines.append((at, f"{at.month}/{at.day}/{at:%y}, {hour} - {rng.choice(['Mira', 'Jana'])}: {rng.choice(CHAT)}"))
    lines.sort(key=lambda line: line[0])
    return {"WhatsApp Chat with Jana.txt": "\n".join(text for _, text in lines) + "\n"}


def reddit(day):
    posts = day["posts.csv"][0] + "\n"
    comments = "id,permalink,date,ip,subreddit,gildings,link,parent,body,media\n"
    for i, at in enumerate(times(2016, 12)):
        sub, base = rng.choice(SUBREDDITS), f"{rng.getrandbits(30):x}"
        link = f"https://www.reddit.com/r/{sub}/comments/{base}/thread/"
        comments += f'k{i:05x},{link}k{i:05x}/,{at:%Y-%m-%d %H:%M:%S} UTC,,{sub},0,{link},t3_{base},"{rng.choice(COMMENTS)}",\n'
    return {"posts.csv": posts, "comments.csv": comments}


def play(at, track):
    title, artist, album = track
    return {"ts": iso(at), "platform": "android", "ms_played": 221000, "master_metadata_track_name": title,
            "master_metadata_album_artist_name": artist, "master_metadata_album_album_name": album,
            "spotify_track_uri": f"spotify:track:{TRACKS.index(track) + 1:022d}"}


def spotify(day):
    name = "Spotify Extended Streaming History/Streaming_History_Audio_2023_4.json"
    plays = [json.loads(r) for r in day[name]]
    plays += [play(SATURDAY + timedelta(hours=18, minutes=10 + 4 * i), track) for i, track in enumerate(TRACKS[1:4])]
    for at in times(2019, 45):
        first = rng.randrange(len(TRACKS))
        plays += [play(at + timedelta(minutes=4 * i), TRACKS[(first + i) % len(TRACKS)]) for i in range(rng.randint(1, 5))]
    return {name: plays}


def conversation(number, title, question, answer, at, first="", second=""):
    ids = [first or f"q-{number}", second or f"a-{number}"]
    message = lambda i, role, text, seconds: {
        "id": ids[i], "author": {"role": role, "metadata": {}}, "create_time": at.timestamp() + seconds,
        "content": {"content_type": "text", "parts": [text]}, "status": "finished_successfully", "weight": 1, "metadata": {}, "recipient": "all"}
    return {"title": title, "conversation_id": f"c-{number}", "create_time": at.timestamp(), "update_time": at.timestamp() + 5, "current_node": "a",
            "mapping": {"root": {"id": "root", "parent": None, "children": ["q"], "message": None},
                        "q": {"id": "q", "parent": "root", "children": ["a"], "message": message(0, "user", question, 0)},
                        "a": {"id": "a", "parent": "q", "children": [], "message": message(1, "assistant", answer, 4)}}}


def chatgpt(day):
    first = json.loads("{" + day["conversations.json"][0] + "}")["message"]
    chats = [conversation(0, "Cassette lockring torque", first["content"]["parts"][0],
                          "Most lockrings are marked 40 Nm. Read the number on yours and use a torque wrench.",
                          datetime.fromtimestamp(first["create_time"], timezone.utc), first["id"])]
    chats += [conversation(i + 1, *rng.choice(QUESTIONS), at) for i, at in enumerate(times(2023, 12))]
    return {"conversations.json": chats}


def telegram(day):
    messages = [json.loads(r) for r in day["DataExport_2024-02-26/result.json"]]
    for i, at in enumerate(times(2021, 30)):
        name, user = rng.choice([("Tom", "user2002"), ("Mira", "user1001")])
        messages.append({"id": 2000 + i, "type": "message", "date": at.strftime("%Y-%m-%dT%H:%M:%S"), "date_unixtime": str(int(at.timestamp())),
                         "from": name, "from_id": user, "text": rng.choice(CHAT)})
    return {"DataExport_2024-02-26/result.json": {
        "personal_information": {"user_id": 1001, "first_name": "Mira"},
        "chats": {"list": [{"name": "Tom", "type": "personal_chat", "id": 2002, "messages": messages}]}}}


# file name of the export, as in the front matter of content/_index.md
EXPORTS = {google: "takeout-20240302T101512Z-001.zip", instagram: "instagram-mira.example-2024-02-27-a1B2c3D4.zip",
           whatsapp: "WhatsApp Chat with Jana.zip", reddit: "export_mira_example_20240225.zip", spotify: "my_spotify_data.zip",
           chatgpt: "chatgpt-2024-02-28-export.zip", telegram: "DataExport_2024-02-26.zip"}


def main():
    out = Path(sys.argv[1])
    out.mkdir(parents=True, exist_ok=True)
    day = saturday()
    for make, name in EXPORTS.items():
        with zipfile.ZipFile(out / name, "w", zipfile.ZIP_DEFLATED) as archive:
            for path, data in make(day).items():
                if not isinstance(data, (str, bytes)):
                    data = json.dumps(data, indent=1)
                archive.writestr(zipfile.ZipInfo(path, (2024, 3, 2, 10, 15, 12)), data)


if __name__ == "__main__":
    main()
