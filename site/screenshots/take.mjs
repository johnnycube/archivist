// Takes every picture of the app in the docs, and the social card, from the code as it is: exports.py writes the exports
// of Mira Example, a server with an empty store in memory reads them, Chromium shows it.
//
//   make web && node site/screenshots/take.mjs [name …]      home-day, event, …; without a name all of them
//
// Needs Go, Python 3, ImageMagick (magick), `npm ci` in frontend/ and Chromium (E2E_CHROMIUM=/usr/bin/chromium-browser,
// or `npx playwright install chromium`).
import { execFileSync, spawn } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { createServer } from 'node:http';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const site = resolve(import.meta.dirname, '..');
const { chromium } = createRequire(join(site, '../frontend/package.json'))('@playwright/test');
const port = 18190;
const app = `http://127.0.0.1:${port}`;
const issuer = `http://127.0.0.1:${port + 1}`;
const work = mkdtempSync(join(tmpdir(), 'archivist-screenshots-'));
const wanted = process.argv.slice(2);

const exportsOf = {
  google: ['takeout-20240302T101512Z-001.zip', 'mira@example.org'],
  instagram: ['instagram-mira.example-2024-02-27-a1B2c3D4.zip', 'mira.example'],
  whatsapp: ['WhatsApp Chat with Jana.zip', 'Jana'],
  reddit: ['export_mira_example_20240225.zip', 'mira_example'],
  spotify: ['my_spotify_data.zip', 'mira'],
  chatgpt: ['chatgpt-2024-02-28-export.zip', 'mira'],
  telegram: ['DataExport_2024-02-26.zip', 'mira']
};

// The provider "Example login" as far as the pictures need it: Archivist asks for this document when it starts.
const provider = createServer((req, res) => {
  res.setHeader('Content-Type', 'application/json');
  res.end(
    JSON.stringify({
      issuer,
      authorization_endpoint: `${issuer}/auth`,
      token_endpoint: `${issuer}/token`,
      jwks_uri: `${issuer}/keys`,
      response_types_supported: ['code'],
      subject_types_supported: ['public'],
      id_token_signing_alg_values_supported: ['RS256']
    })
  );
});

async function until(what, ready) {
  for (let i = 0; i < 300; i++) {
    if (server.exitCode !== null) throw new Error('the server has ended');
    if (await ready().catch(() => false)) return;
    await new Promise((done) => setTimeout(done, 200));
  }
  throw new Error(`${what} takes longer than a minute`);
}

async function open(browser, width, height, storageState) {
  const context = await browser.newContext({
    baseURL: app,
    viewport: { width, height },
    deviceScaleFactor: 1.5,
    locale: 'en-GB',
    timezoneId: 'UTC',
    reducedMotion: 'reduce',
    storageState
  });
  return context.newPage();
}

async function save(target, file, options) {
  if (wanted.length && !wanted.some((name) => file.includes(`/${name}.`))) return;
  const png = join(work, 'shot.png');
  await target.screenshot({ path: png, ...options });
  execFileSync('magick', [png, '-strip', '-quality', '82', join(site, file)]);
  console.log(file);
}

async function importAll(page) {
  for (const [source, [file, label]] of Object.entries(exportsOf)) {
    await page.goto('/import');
    await page.getByLabel('Source').selectOption(source);
    await page.getByLabel('Connection label').fill(label);
    await page.getByLabel(/Archive/).setInputFiles(join(work, file));
    await page.getByRole('button', { name: 'Import', exact: true }).click();
    await until(`the import from ${source}`, async () => {
      const { jobs } = await (await page.request.get('/api/imports')).json();
      return jobs.some((job) => job.source === source && job.status === 'done');
    });
  }
}

async function takeAll(browser) {
  let page = await open(browser, 640, 600);
  await page.goto('/');
  await page.getByText('Continue with Example login').waitFor();
  await save(page, 'content/docs/images/login-oidc.webp');

  const answer = await page.request.post('/api/auth/signup', { data: { email: 'mira@example.org', password: 'one heron, no bicycle' } });
  if (!answer.ok()) throw new Error(`signup: ${answer.status()} ${await answer.text()}`);
  await importAll(page);
  const login = await page.context().storageState();
  const day = 'from=2023-09-16&to=2023-09-16';

  const shots = [
    ['content/images/home-day.webp', 1180, 830, `/?${day}`],
    ['content/docs/images/timeline.webp', 1180, 760, '/'],
    ['content/docs/images/search.webp', 1180, 800, `/?q=cassette&${day}`],
    ['content/docs/images/import.webp', 1180, 900, '/import'],
    ['content/docs/images/event.webp', 1100, 1000, `/?source=instagram&${day}`]
  ];
  for (const [file, width, height, path] of shots) {
    page = await open(browser, width, height, login);
    await page.goto(path);
    await page.waitForLoadState('networkidle');
    if (file.includes('/event.')) {
      await page.locator('.ev').first().click();
      await page.locator('.modal img').waitFor();
      await page.waitForLoadState('networkidle');
    }
    await save(page, file);
  }

  page = await open(browser, 820, 900, login);
  await page.goto('/account');
  const logins = page.locator('section, .panel, .card').filter({ has: page.getByRole('heading', { name: 'Linked logins' }) }).last();
  await logins.waitFor();
  await save(logins, 'content/docs/images/account-linked-logins.webp');

  page = await browser.newPage({ viewport: { width: 1200, height: 630 } });
  await page.setContent(readFileSync(join(site, 'screenshots/card.html'), 'utf8').replace('FONT', readFileSync(join(site, 'static/fonts/Bitter.woff2'), 'base64')));
  await page.evaluate(() => document.fonts.ready);
  await save(page, 'assets/og/card.png');
}

let server;
let browser;
const clean = () => {
  server?.kill();
  provider.close();
  rmSync(work, { recursive: true, force: true });
};
for (const signal of ['SIGINT', 'SIGTERM']) {
  process.once(signal, () => {
    clean();
    process.exit(1);
  });
}
try {
  execFileSync('python3', [join(site, 'screenshots/exports.py'), work]);
  execFileSync('go', ['build', '-o', join(work, 'archivist'), './cmd/server'], { cwd: join(site, '..'), stdio: 'inherit' });
  await new Promise((done, failed) => provider.once('error', failed).listen(port + 1, '127.0.0.1', done));
  // Whoever answers on the port must be the server started here: it gets an account and the exports.
  // nosemgrep: typescript.react.security.react-insecure-request.react-insecure-request -- the server on this machine
  if (await fetch(app).then(() => true, () => false)) throw new Error(`port ${port} is in use`);
  server = spawn(join(work, 'archivist'), {
    cwd: work,
    stdio: ['ignore', 'ignore', 'inherit'],
    // Nothing of the shell's: no database, no store, no mail server.
    env: {
      PATH: process.env.PATH,
      HOME: work,
      ADDR: `127.0.0.1:${port}`,
      DATABASE_URL: 'memory',
      DATA_DIR: join(work, 'data'),
      COOKIE_SECURE: '0',
      ALLOW_SIGNUP: '1',
      ARCHIVIST_OIDC_PROVIDERS: 'example',
      ARCHIVIST_OIDC_EXAMPLE_NAME: 'Example login',
      ARCHIVIST_OIDC_EXAMPLE_ISSUER: issuer,
      ARCHIVIST_OIDC_EXAMPLE_CLIENT_ID: 'archivist',
      ARCHIVIST_OIDC_EXAMPLE_CLIENT_SECRET: 'not a secret',
      ARCHIVIST_OIDC_EXAMPLE_REDIRECT_URL: `${app}/api/auth/oidc/example/callback`
    }
  });
  await until('the start of the server', async () => {
    // nosemgrep: typescript.react.security.react-insecure-request.react-insecure-request -- the server on this machine
    return (await fetch(`${app}/readyz`)).ok;
  });
  browser = await chromium.launch(process.env.E2E_CHROMIUM ? { executablePath: process.env.E2E_CHROMIUM } : {});
  await takeAll(browser);
} finally {
  await browser?.close();
  clean();
}
