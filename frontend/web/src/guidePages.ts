// The pages of the guide for teams (/guide/<slug>), in the order they are read. Their texts, in both languages, are in
// i18n/locales/guide.en.ts and guide.ko.ts, and what search results show of them in guideHeads.ts. This file is in the first
// load of the app.

export const GUIDE_PAGES = [
  { slug: 'what-cxthub-keeps' },
  { slug: 'setup' },
  { slug: 'invite-your-team' },
  { slug: 'a-day-in-a-team' },
  { slug: 'three-people-one-week' },
  { slug: 'agents-in-the-team' },
  { slug: 'read-the-history' },
  { slug: 'hand-over-and-review' },
  { slug: 'secrets' },
  { slug: 'habits' },
] as const satisfies readonly { slug: string }[];

export type GuideSlug = (typeof GUIDE_PAGES)[number]['slug'];
export const guidePageOf = (slug: string) => GUIDE_PAGES.find((page) => page.slug === slug);
export const guidePath = (slug?: GuideSlug): string => (slug ? `/guide/${slug}` : '/guide');
