import { spawnSync } from 'node:child_process';

/** The Content-Security-Policy that cxthub.io sends with its pages, from the one place that has the site's rules (vercel.mjs). */
export function siteCsp(): string {
  const configUrl = new URL('../vercel.mjs', import.meta.url).href;
  const result = spawnSync(process.execPath, ['--input-type=module', '--eval',
    `const { config } = await import(${JSON.stringify(configUrl)}); process.stdout.write(JSON.stringify(config));`,
  ], {
    encoding: 'utf8',
    env: {
      ...process.env,
      CXT_API_ORIGIN: 'https://api.example.test',
      CXT_MCP_ORIGIN: 'https://mcp.example.test',
      VITE_FIREBASE_API_KEY: 'AIzaSyExampleFirebaseWebApiKey123456',
      VITE_FIREBASE_AUTH_DOMAIN: 'example-firebase-project.firebaseapp.com',
      VITE_FIREBASE_PROJECT_ID: 'example-firebase-project',
    },
  });
  if (result.status !== 0) throw new Error(result.stderr || result.error?.message);
  const config = JSON.parse(result.stdout) as {
    headers: { source: string; headers: { key: string; value: string }[] }[];
  };
  const csp = config.headers.find(entry => entry.source === '/(.*)')?.headers
    .find(header => header.key.toLowerCase() === 'content-security-policy')?.value;
  if (!csp) throw new Error('Production Vercel configuration must supply an enforcing CSP');
  return csp;
}
