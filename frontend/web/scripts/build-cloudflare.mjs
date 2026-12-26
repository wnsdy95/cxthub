// The build for Cloudflare Workers: the ordinary build, and beside it the rules of vercel.mjs in Cloudflare's forms. A missing
// or wrong setting fails it, as it fails a build on Vercel.
import { spawnSync } from 'node:child_process';
import { writeFileSync } from 'node:fs';

if (process.env.CXT_WEB_PROXY_SECRET) {
  throw new Error('CXT_WEB_PROXY_SECRET belongs to the Worker, not to its build: enter it as a secret under Settings > Variables and Secrets, and remove it from the build variables');
}
const { WEB_PROXY_HEADER, config } = await import('../vercel.mjs');
const { headersFile, redirectsFile, siteOf } = await import('../cloudflare/site.mjs');
const site = siteOf(config, WEB_PROXY_HEADER);
const files = { 'cloudflare/site.json': `${JSON.stringify(site, null, 2)}\n`, 'dist/_headers': headersFile(site), 'dist/_redirects': redirectsFile(site) };

const root = new URL('..', import.meta.url);
const built = spawnSync('npm', ['run', 'build'], { cwd: root, stdio: 'inherit', shell: process.platform === 'win32' });
if (built.status !== 0) process.exit(built.status ?? 1);
for (const [path, text] of Object.entries(files)) writeFileSync(new URL(path, root), text);
console.log(`Cloudflare: ${Object.keys(files).join(', ')}`);
