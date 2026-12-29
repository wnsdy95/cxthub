// The landing page and the prices as the files of their addresses hold them (src/components/StaticPages.tsx).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { ARTICLES, articlePath } from '../src/articles';
import { DEFAULT_CATALOG, cycleTotal, planOf, usd } from '../src/billing';
import { landingHtml, pricingHtml } from '../src/components/StaticPages';
import { en } from '../src/i18n/locales/en';
import { ko } from '../src/i18n/locales/ko';

const read = (html: string) => html.replace(/<[^>]+>/g, ' ').replaceAll('&#x27;', "'").replaceAll('&quot;', '"').replaceAll('&lt;', '<').replaceAll('&gt;', '>').replaceAll('&amp;', '&').replace(/\s+/g, ' ');
const headings = (html: string, level: number) => [...html.matchAll(new RegExp(`<h${level}[ >][^]*?</h${level}>`, 'g'))].map(([each]) => read(each).trim());
const links = (html: string) => [...html.matchAll(/<a [^>]*href="([^"]*)"/g)].map((match) => match[1]);

test('the file of the landing page holds its headings, its text and its links, for who is not signed in', async () => {
  const html = await landingHtml();
  const text = read(html);
  assert.deepEqual(headings(html, 1), [`${en.landing.heroTitle1} ${en.landing.heroTitle2}`]);
  for (const heading of [en.landing.eyebrow, en.landing.graphTitle, en.landing.storyTitle, en.landing.featuresLabel, en.pricing.title, en.landing.guide]) assert.ok(headings(html, 2).includes(heading), heading);
  for (const heading of [en.landing.stepInstallTitle, en.landing.f1Title, en.landing.f6Title]) assert.ok(headings(html, 3).includes(heading), heading);
  for (const words of [en.landing.heroSub, en.landing.graphAsk, en.landing.stepRepository, en.landing.sourceBody, en.article.about, 'cxt setup https://cxthub.io/<creator>/<repository>']) assert.ok(text.includes(words), words);
  assert.ok(text.split(' ').length > 1200, `${text.split(' ').length} words`);
  for (const address of ['/', '/pricing', '/guide', '#workflow', 'https://github.com/wnsdy95/cxthub']) assert.ok(links(html).includes(address), address);
  assert.ok(!text.includes(en.landing.goRepositories) && !text.includes(en.landing.stepRepositorySignedIn));
});

test('the landing page links to four articles by the names of the list, and says in Korean that they are in English', async () => {
  const html = await landingHtml();
  const chosen = ['claude-code-shared-memory', 'share-claude-code-sessions', 'entire-cli-alternative', 'raw-context-vs-summary'];
  const [list] = /<ul class="pub-list" lang="en">[^]*?<\/ul>/.exec(html)!;
  assert.deepEqual([...list.matchAll(/<a href="([^"]*)">([^<]*)<\/a>/g)].map(([, href, name]) => [href, name]),
    chosen.map((slug) => ARTICLES.find((article) => article.slug === slug)!).map(({ slug, name }) => [articlePath(slug), name]));
  assert.match(ko.article.about, /\uc601\uc5b4/);
});

test('the file of the prices holds what the page has built in, and nothing that only some visitors are shown', async () => {
  const html = await pricingHtml();
  const text = read(html);
  assert.deepEqual(headings(html, 1), [en.pricing.title]);
  for (const heading of [en.pricing.name_basic, en.pricing.compareTitle, en.pricing.faqTitle]) assert.ok(headings(html, 2).includes(heading), heading);
  for (const tier of ['basic', 'pro', 'enterprise'] as const) {
    const price = usd(cycleTotal(planOf(DEFAULT_CATALOG, tier).monthly!.regular, 1));
    const [plan] = new RegExp(`<article class="pub-plan" data-tier="${tier}"[^]*?</article>`).exec(html)!;
    assert.match(read(plan), new RegExp(` ${price.replace('$', '\\$')} `), `${tier}: ${price}`);
  }
  for (const words of [en.pricing.subtitle, en.pricing.faq_refund_a, en.pricing.storageBody, en.pricing.legalNote]) assert.ok(text.includes(words), words);
  assert.ok(text.split(' ').length > 1600, `${text.split(' ').length} words`);
  // The launch offer is on only when the server says so.
  for (const words of [en.pricing.promoMonthly, en.pricing.promoUntil.split('{')[0]!, en.pricing.ctaAuthed, en.pricing.unavailable]) assert.ok(!text.includes(words), words);
});
