# The pictures of the site

`take.mjs` takes every screenshot of the docs and the social card from the code as it is; its head says how to run it.
Take them again when the interface changes. `exports.py` writes the exports it imports: those of Mira Example, who does
not exist. The Saturday comes from the front matter of `content/_index.md`, the rest is filler.

The pictures of a released version are in `versions/`. To take those, check out the tag and run `take.mjs` there; it
writes them into `site/content/` of that checkout, from where they go to `versions/vX.Y/content/` on `main`. The tags of
0.1 have neither this directory nor Playwright. From the root of the repository:

```sh
git worktree add --detach ../archivist-0.1 v0.1.1
cp -r site/screenshots ../archivist-0.1/site/
ln -s "$PWD/frontend/node_modules" ../archivist-0.1/frontend/node_modules
node ../archivist-0.1/site/screenshots/take.mjs home-day timeline search event import login-oidc account-linked-logins
cp -r ../archivist-0.1/site/content/images site/versions/v0.1/content/
cp -r ../archivist-0.1/site/content/docs/images site/versions/v0.1/content/docs/
git worktree remove --force ../archivist-0.1
```

`heron.jpg` and `assets/images/heron.webp` are from
[Grey heron (Ardea cinerea), Federsee](https://commons.wikimedia.org/wiki/File:Grey_heron_(Ardea_cinerea),_Federsee.jpg)
by Hobbyfotowiki on Wikimedia Commons, dedicated to the public domain (CC0 1.0), cropped and made smaller.
