// Draws the pictures that a link to cxthub.io shows in a chat or a post. They are not part of the build, whose computer has no
// browser: draw them again when what is on them changes, and look at them.
//
//   node scripts/link-preview.mjs site              public/link-preview.png: the first line of the landing page and one of its
//                                                   invented commits
//   node scripts/link-preview.mjs articles          public/guide/<slug>.png for each article that is new or has another title
//   node scripts/link-preview.mjs articles --all    the same for all of them, for a change of how they look
//
// All of it is in the design system's own values. article-pictures.json keeps the title that is on each picture, which
// tests/page-meta.test.ts holds against the title of the article.
import { mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { crc32, deflateSync } from 'node:zlib';
import { chromium } from '@playwright/test';
import { build } from 'esbuild';

const root = new URL('../', import.meta.url);
const read = (path) => readFileSync(new URL(path, root));
const face = (family, weight, file) =>
  `@font-face{font-family:"${family}";font-weight:${weight};src:url(data:font/woff2;base64,${read(`node_modules/@fontsource/${file}`).toString('base64')}) format("woff2")}`;
const logo = `data:image/svg+xml;base64,${read('src/assets/cxt-mark-dark-theme.svg').toString('base64')}`;
const escaped = (text) => text.replaceAll('&', '&amp;').replaceAll('<', '&lt;');

const pageOf = (styles, below) => `<!doctype html><html lang="en" data-theme="light"><meta charset="utf-8"><title>link preview</title><style>
${read('design-system/tokens.css')}
${face('Arimo', 400, 'arimo/files/arimo-latin-400-normal.woff2')}
${face('Arimo', 700, 'arimo/files/arimo-latin-700-normal.woff2')}
${face('Roboto Mono', 400, 'roboto-mono/files/roboto-mono-latin-400-normal.woff2')}
${face('Roboto Mono', 700, 'roboto-mono/files/roboto-mono-latin-700-normal.woff2')}
*{box-sizing:border-box;margin:0}
body{width:1200px;height:630px;overflow:hidden;background:var(--color-slab);color:var(--color-on-slab);font-family:Arimo;letter-spacing:-.02em}
.mono{font-family:"Roboto Mono";letter-spacing:0}
header{display:flex;align-items:center;gap:18px;padding:48px 64px 0;font-size:36px}
header img{width:56px;height:56px}
header .mono{margin-left:auto;font-size:26px;color:var(--color-on-slab-soft)}
h1{padding:38px 64px 0;font-size:104px;font-weight:400;line-height:1.08;letter-spacing:-.035em}
.row{position:absolute;left:0;right:0;bottom:0;background:var(--ref-neutral-0);color:var(--ref-neutral-900)}
.row b{font-size:29px}
${styles}</style>
<header><img src="${logo}" alt=""><span>CXTHub</span><span class="mono">cxthub.io</span></header>
${below}</html>`;

const SITE = pageOf(`.what{padding:26px 64px 0;font-size:31px;line-height:1.3;color:var(--color-on-slab-soft)}
.row{height:132px;padding:28px 64px 0 126px}
.row .mono{position:absolute;right:64px;top:31px;font-size:23px;color:var(--ref-neutral-700)}
.row p{margin-top:10px;font-size:23px;color:var(--ref-neutral-700);display:flex;align-items:center;gap:12px}
.row i{width:14px;height:14px;background:var(--ref-orange-500)}
.row svg{position:absolute;left:64px;top:0}
`, `<h1>Where the code goes,<br>the context follows.</h1>
<p class="what">Claude Code and Codex sessions, kept with the Git commits they produced.</p>
<div class="row"><svg width="40" height="132" fill="none"><path d="M20 0V132" stroke="var(--ref-green-600)" stroke-width="5"/><circle cx="20" cy="45" r="11" fill="var(--ref-green-600)"/></svg>
<b>Skip duplicate events in the retry queue</b><span class="mono">b7d20f6e91</span><p>alex <i></i> Claude · the conversation behind this commit</p></div>`);

/** The title of an article, as large as it fits, over the name of the guide. No line ends within a name or at a hyphen. */
const article = (title) => pageOf(`body{display:flex;flex-direction:column}
.title{flex:1;display:flex;align-items:center;min-height:0;margin-bottom:96px}
h1{padding:0 64px;line-height:1.12;text-wrap:balance}
h1 span{white-space:nowrap}
.row{display:flex;align-items:center;height:96px;padding:0 64px}
`, `<div class="title"><h1>${escaped(title).replace(/Claude Code|\S+-\S+/g, '<span>$&</span>')}</h1></div>
<div class="row"><b>Guide for teams</b></div>`);

const [what, ...options] = process.argv.slice(2);
if ((what !== 'site' && what !== 'articles') || options.some((option) => option !== '--all' || what === 'site')) {
  console.error('Say what to draw: `site`, `articles` or `articles --all`.');
  process.exit(1);
}

const browser = await chromium.launch(process.env.CHROMIUM ? { executablePath: process.env.CHROMIUM } : {});
const tab = await browser.newPage({ viewport: { width: 1200, height: 630 } });
const open = async (page) => {
  await tab.setContent(page);
  await tab.evaluate(() => document.fonts.ready);
};
/** The largest size at which the title leaves some room around it. */
const fit = () => tab.evaluate(() => {
  const heading = document.querySelector('h1');
  for (let size = 92; size >= 40; size -= 2) {
    heading.style.fontSize = `${size}px`;
    if (heading.scrollHeight <= heading.parentElement.clientHeight - 48 && heading.scrollWidth <= heading.clientWidth) return;
  }
  throw new Error('the title has no room');
});

/** The same picture in 64 shades from the darkest to the lightest of its two grounds, a third as large: there are many of them. */
const SHADES = 64;
async function inShades(png) {
  const { size: [width, height], ends, pixels } = await tab.evaluate(async ({ source, shades }) => {
    const image = await createImageBitmap(await (await fetch(source)).blob());
    const drawing = new OffscreenCanvas(image.width, image.height).getContext('2d');
    drawing.drawImage(image, 0, 0);
    const { data } = drawing.getImageData(0, 0, image.width, image.height);
    const [dark, light] = [document.body, document.querySelector('.row')].map((element) => getComputedStyle(element).backgroundColor.match(/\d+/g).slice(0, 3).map(Number));
    let text = '';
    for (let at = 0; at < data.length; at += 4) text += String.fromCharCode(Math.max(0, Math.min(shades - 1, Math.round(((data[at] - dark[0]) / (light[0] - dark[0])) * (shades - 1)))));
    return { size: [image.width, image.height], ends: [dark, light], pixels: btoa(text) };
  }, { source: `data:image/png;base64,${png.toString('base64')}`, shades: SHADES });
  const part = (kind, data) => {
    const body = Buffer.concat([Buffer.from(kind, 'latin1'), data]);
    const [length, sum] = [data.length, crc32(body)].map((number) => { const four = Buffer.alloc(4); four.writeUInt32BE(number); return four; });
    return Buffer.concat([length, body, sum]);
  };
  const head = Buffer.alloc(13);
  head.writeUInt32BE(width, 0);
  head.writeUInt32BE(height, 4);
  head.set([8, 3], 8); // Eight bits a pixel, each the number of a colour.
  const colours = Buffer.from(Array.from({ length: SHADES }, (_, shade) => ends[0].map((dark, at) => Math.round(dark + ((ends[1][at] - dark) * shade) / (SHADES - 1)))).flat());
  const numbers = Buffer.from(pixels, 'base64');
  const rows = Buffer.concat(Array.from({ length: height }, (_, row) => Buffer.concat([Buffer.alloc(1), numbers.subarray(row * width, (row + 1) * width)])));
  return Buffer.concat([Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]), part('IHDR', head), part('PLTE', colours), part('IDAT', deflateSync(rows, { level: 9 })), part('IEND', Buffer.alloc(0))]);
}

if (what === 'site') {
  await open(SITE);
  await tab.screenshot({ path: fileURLToPath(new URL('public/link-preview.png', root)) });
}
else {
  const RECORD = new URL('./article-pictures.json', import.meta.url);
  const drawn = (() => { try { return JSON.parse(readFileSync(RECORD, 'utf8')); } catch { return {}; } })();
  const { outputFiles: [{ text }] } = await build({ absWorkingDir: fileURLToPath(root), entryPoints: ['src/guideHeads.ts'], bundle: true, format: 'esm', write: false, logLevel: 'error' });
  const { ARTICLE_HEADS } = await import(`data:text/javascript;base64,${Buffer.from(text).toString('base64')}`);
  mkdirSync(new URL('public/guide/', root), { recursive: true });
  for (const slug of Object.keys(drawn).filter((slug) => !ARTICLE_HEADS[slug])) rmSync(new URL(`public/guide/${slug}.png`, root), { force: true });
  for (const [slug, { title }] of Object.entries(ARTICLE_HEADS)) {
    if (!options.length && drawn[slug] === title) continue;
    await open(article(title));
    await fit();
    writeFileSync(new URL(`public/guide/${slug}.png`, root), await inShades(await tab.screenshot()));
    console.log(`public/guide/${slug}.png`);
  }
  writeFileSync(RECORD, `${JSON.stringify(Object.fromEntries(Object.entries(ARTICLE_HEADS).map(([slug, { title }]) => [slug, title])), null, 2)}\n`);
}
await browser.close();
