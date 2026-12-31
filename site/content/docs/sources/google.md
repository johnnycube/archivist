---
title: Google Takeout in Archivist
linkTitle: Google Takeout
description: Request a Google Takeout in the right format, view and search it in Archivist, and see which products it reads, from YouTube to Maps and Chat.
weight: 5
---

Archivist is a self-hosted viewer for a Google Takeout: it puts your searches, watched videos, visited places, notes,
mail and chats on a searchable timeline. Takeout sends My Activity and the YouTube history as HTML unless you change both to JSON.
Archivist reads both, but the JSON has the more exact times.

## Request it

1. Open [takeout.google.com](https://takeout.google.com) and check the account at the top right.
2. Choose **Deselect all**, then tick the products you want from the [table](#what-archivist-makes-of-it).
3. At **My Activity**, open **Multiple formats** and change **Activity records** from HTML to **JSON**.
4. At **YouTube and YouTube Music**, open **Multiple formats** and change **History** from HTML to **JSON**. Under **All
   YouTube data included**, untick **videos**.
5. Choose **Next step**, then **Export once** and the file type **.zip**. Archivist does not read `.tgz`. Choose
   4 GB or less as the file size.
6. Choose **Create export**.

All parts of a Takeout are uploaded together and may have 8 GiB, if the server's operator did not change that, and 20 GiB
[after unpacking](/docs/import/#what-an-import-cannot-exceed). Google Photos exceeds this quickly. Request it in a Takeout
of its own, a few albums at a time.

Google sends a link by email, after minutes for history alone and after hours or days with photos. A download is
available for about a week. [Google's help](https://support.google.com/accounts/answer/3024190) describes the pages.

The language of the Google account decides the names of folders and the sentences in My Activity. English and German are
recognised, French, Spanish and Italian in part. If a product does not show up, switch the account to English and export
again.

## Add your Maps timeline

Since 2024 Google keeps the timeline of your places on the phone, not in Takeout. In Google Maps, open your picture,
**Your Timeline**, the menu, **Location and privacy settings**, **Export Timeline data**. Put the resulting file,
`Timeline.json` from Android or `location-history.json` from an iPhone, into a ZIP under this name and import it with the source Google Takeout. Older Takeouts with `Semantic Location History`
or `Records.json` are read too.

Beside places and trips, `Timeline.json` has a list of raw signals, and an old `Records.json` has every position the phone
reported, which can be millions. Each becomes a `google.location.point`. If places and trips are enough for you, delete
`Records.json` from a copy of the ZIP before the import. This is the one change to a Takeout that does no harm:

```sh
zip -d takeout-20240302T101512Z-001.zip '*/Records.json'
```

## Import it

Choose the source **Google Takeout** and select all files `takeout-…-001.zip`, `-002.zip` and so on in one go.

## What Archivist makes of it

| Product in Takeout | Events |
|---|---|
| My Activity | searches, visited pages, Maps, Play Store, Assistant, Gemini, Discover, ads, Shopping and Books, each with a type of its own such as `google.search`; every other product as `google.activity` |
| YouTube and YouTube Music | `google.youtube.watch`, `.search`, `.comment`, `.like`, `.subscribe`, `.playlist_item` |
| Chrome | `google.chrome.visit` from the history, `google.chrome.bookmark` |
| Location History, Timeline | `google.location.visit`, `google.location.trip`, `google.location.point` |
| Maps, Maps (your places), Saved | `google.maps.saved`, `google.maps.review` |
| Google Play Store | `google.play.purchase`, `.order`, `.install`, `.library`, `.subscription`, `.review` |
| Keep | `google.keep.note` |
| Calendar | `google.calendar.event` with place, people and description |
| Contacts | `google.contacts.contact` with addresses, numbers and notes |
| Mail | `google.mail.message` with sender, recipients, labels and text, and the attachments by name and size |
| Google Chat, Hangouts | `google.chat.message`, `google.hangouts.message` |
| Google Photos | `google.photos.photo` with date, place, people and the picture |

## What stays unread

Drive, Fit, Pay, Tasks, Voice and Home are kept as
`google.unknown`, one entry per file.

- The attachments of a mail stay in the stored ZIP; the timeline shows their names. Of a mail that is only HTML it shows
  the text. Spam and trash are in the export too, with the labels Spam and Trash: select the labels you want under
  **All Mail data included** if you do not want them.
- All mail is one file and is often the largest of a Takeout. Request it on its own if you have many years of it.
- My Activity and the YouTube history as HTML have times in whole seconds, with a time zone like "CET" and in the language
  of the account. Some of these zones are ambiguous: IST is read as Indian time, CST and PST as American. A date
  like 2/3/2024 is read as the 2nd of March. The details of the entry say so. An entry whose time Archivist cannot read has no date and comes at the end of the timeline. If you import
  HTML first and JSON later, each entry is there twice: delete the first import.
- Archivist keeps your questions to Gemini, as `google.gemini.prompt`. An answer that is in the HTML is in the details of the
  question; one in the JSON is only in the stored ZIP.
- The Play Store lists one purchase in several files: as a purchase, as an order, in your library and as an install, so it
  is there up to four times. An app that came with the phone has no date, nor has a subscription. The files were read from
  public descriptions; if a purchase is missing, look for it under `google.unknown`.
- Takeout writes each Keep note twice. The JSON file becomes the note, the HTML file beside it a `google.unknown`.
- Your YouTube subscriptions and the places in your saved lists have no date and come at the end of the timeline.
- A recurring appointment is one event at its first date, with the rule in its details. An occurrence you moved or changed
  is an event of its own. Appointments that are still to come are at the top of the timeline.
- Contacts have no date in the export and come at the end of the timeline. A contact you edited between two exports is
  there twice, as it was and as it is; so are the appointments of a calendar you renamed.
- Pages you visited appear twice if you export both Chrome and My Activity for Chrome.
- The time of a Google Chat message is read from an English sentence. In other languages the message has no date.
- A photo whose file Takeout renamed, for example to `IMG_0001(1).jpg`, appears without its picture.
