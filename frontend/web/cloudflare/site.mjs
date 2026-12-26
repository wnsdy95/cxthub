// The rules of vercel.mjs, in the forms Cloudflare Workers reads. vercel.mjs stays the only place where a route or a header is
// written, so that both hosts answer alike and going back needs no change. A rule in a form this file does not know fails the
// build: it is never left out.
const DEEP = '/:path*';

// Vercel adds this header to its custom domains by itself; Cloudflare does not.
const HTTPS_ONLY = ['Strict-Transport-Security', 'max-age=63072000'];

export function siteOf({ redirects, rewrites, headers, ...others }, proxyHeader) {
  const unknown = (what) => new Error(`cloudflare/site.mjs cannot write this rule of vercel.mjs: ${JSON.stringify(what)}`);
  if (Object.keys(others).length) throw unknown(others);

  const [page, assets, ...otherHeaders] = headers;
  if (page?.source !== '/(.*)' || assets?.source !== '/assets/(.*)' || otherHeaders.length) throw unknown(headers);
  const pairs = (entry) => entry.headers.map(({ key, value }) => [key, value]);

  const files = rewrites.at(-1);
  if (files?.source !== '/((?!assets/).*)' || files.destination !== '/index.html') throw unknown(files);

  return {
    proxyHeader,
    headers: [...pairs(page), HTTPS_ONLY],
    assetHeaders: pairs(assets),
    redirects: Object.fromEntries(redirects.map((redirect) => {
      if (redirect.permanent !== false || /[:*(]/.test(redirect.source)) throw unknown(redirect);
      return [redirect.source, redirect.destination];
    })),
    // In the order of vercel.mjs: the first rule that matches decides.
    forwarded: rewrites.slice(0, -1).map((rewrite) => {
      const { origin } = new URL(rewrite.destination);
      const below = rewrite.source.endsWith(DEEP);
      const path = below ? rewrite.source.slice(0, -DEEP.length) : rewrite.source;
      if (rewrite.destination !== origin + rewrite.source || /[:*(]/.test(path) || path !== path.toLowerCase()) throw unknown(rewrite);
      return { path, below, origin };
    }),
  };
}

/** The `_headers` file: what Cloudflare adds to a file it answers without the Worker. */
export function headersFile(site) {
  const rule = (path, pairs) => [path, ...pairs.map(([key, value]) => `  ${key}: ${value}`)];
  const lines = [...rule('/*', site.headers), ...rule('/assets/*', site.assetHeaders)];
  // Cloudflare's limit. A longer line would be left out, and with it, for example, the whole content security policy.
  if (lines.some((line) => line.length > 2000)) throw new Error('a line of _headers is longer than the 2,000 characters Cloudflare reads');
  return `${lines.join('\n')}\n`;
}

/** The `_redirects` file. */
export function redirectsFile(site) {
  return Object.entries(site.redirects).map(([from, to]) => `${from} ${to} 307\n`).join('');
}
