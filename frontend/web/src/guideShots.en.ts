// The pictures of the guide in English: only their addresses are read with the page (parts.ts). `npm run guide:shots` makes them.
import type { GuideShots } from './guide';
import size from './assets/guide/en.json';

const files = import.meta.glob<string>('./assets/guide/en/*.webp', { eager: true, query: '?url', import: 'default' });
export const shots: GuideShots = { url: Object.fromEntries(Object.entries(files).map(([path, url]) => [path.slice(path.lastIndexOf('/') + 1, -'.webp'.length), url])), size };
