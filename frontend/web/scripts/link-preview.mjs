// Draws public/link-preview.png, the picture that a link to cxthub.io shows in a chat or a post: `node scripts/link-preview.mjs`.
// It is made of the first line of the landing page, one of its invented commits and the design system's own values. It is not
// part of the build: run it again when one of them changes, and look at the picture.
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { chromium } from '@playwright/test';

const root = new URL('../', import.meta.url);
const read = (path) => readFileSync(new URL(path, root));
const face = (family, weight, file) =>
  `@font-face{font-family:"${family}";font-weight:${weight};src:url(data:font/woff2;base64,${read(`node_modules/@fontsource/${file}`).toString('base64')}) format("woff2")}`;
const logo = `data:image/svg+xml;base64,${read('src/assets/cxt-mark-dark-theme.svg').toString('base64')}`;

const page = `<!doctype html><html lang="en" data-theme="light"><meta charset="utf-8"><title>link preview</title><style>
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
.what{padding:26px 64px 0;font-size:31px;line-height:1.3;color:var(--color-on-slab-soft)}
.row{position:absolute;left:0;right:0;bottom:0;height:132px;background:var(--ref-neutral-0);color:var(--ref-neutral-900);padding:28px 64px 0 126px}
.row b{font-size:29px}
.row .mono{position:absolute;right:64px;top:31px;font-size:23px;color:var(--ref-neutral-700)}
.row p{margin-top:10px;font-size:23px;color:var(--ref-neutral-700);display:flex;align-items:center;gap:12px}
.row i{width:14px;height:14px;background:var(--ref-orange-500)}
.row svg{position:absolute;left:64px;top:0}
</style>
<header><img src="${logo}" alt=""><span>CXTHub</span><span class="mono">cxthub.io</span></header>
<h1>Where the code goes,<br>the context follows.</h1>
<p class="what">Claude Code and Codex sessions, kept with the Git commits they produced.</p>
<div class="row"><svg width="40" height="132" fill="none"><path d="M20 0V132" stroke="var(--ref-green-600)" stroke-width="5"/><circle cx="20" cy="45" r="11" fill="var(--ref-green-600)"/></svg>
<b>Skip duplicate events in the retry queue</b><span class="mono">b7d20f6e91</span><p>alex <i></i> Claude · the conversation behind this commit</p></div></html>`;

const browser = await chromium.launch(process.env.CHROMIUM ? { executablePath: process.env.CHROMIUM } : {});
const tab = await browser.newPage({ viewport: { width: 1200, height: 630 } });
await tab.setContent(page);
await tab.evaluate(() => document.fonts.ready);
await tab.screenshot({ path: fileURLToPath(new URL('public/link-preview.png', root)) });
await browser.close();
