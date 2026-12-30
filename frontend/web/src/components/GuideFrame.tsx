// What every page of the guide and every article has around its text: at the left the list of all pages, which stays in sight,
// and under it, on its own, what this page holds. In a narrow window that is said before the text, and the list comes after it.
import { useEffect, useRef, useState, type MouseEvent, type ReactNode, type RefObject } from 'react';
import { ACTS, arriveAtSection, wasThere } from '../arrival';
import { ARTICLES, articlePath } from '../articles';
import { useListFade, type ListFade } from '../edgeFade';
import type { GuideList } from '../guide';
import '../guideHeads';
import { GUIDE_PAGES, guidePath } from '../guidePages';
import { useT } from '../i18n';
import { applyPageMeta, pageMeta } from '../pageMeta';
import { parseRoute, replacePath } from '../route';
import { AppLink } from './AppLink';

export interface Heading { id: string; title: string; level: 1 | 2 | 3 }

/**
 * A page begins at the section its address names, or at the top. But not where its text was there before the app, from the
 * file of the address: who reads it may be further down by now. `another`: that text was of another page.
 */
export function useArrival(another = false): void {
  // The app has asked for the head of this page before it was read (App.tsx).
  useEffect(() => applyPageMeta(pageMeta(parseRoute())), []);
  useEffect(() => {
    if (wasThere() && !another) return;
    const end = arriveAtSection();
    if (!end) window.scrollTo({ top: 0, left: 0 });
    return end;
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, as the page begins.
  }, []);
}

/** The address chosen in the list from the keyboard, until its page is there. That page has a list of its own, and the focus goes on in it. After a click it does not: the keys that scroll would move the list. */
let pressed: string | undefined;

/** Brings the current item of a list into sight in it, where the window is too low to show all of the list. */
function showIn(list: HTMLElement): void {
  const here = list.querySelector('[aria-current]');
  if (!here) return;
  const box = here.getBoundingClientRect(), room = list.getBoundingClientRect();
  // At an edge that hides more the item would be there, but faded.
  const { scrollPaddingTop, scrollPaddingBottom } = getComputedStyle(list);
  if (box.bottom > room.bottom - (parseFloat(scrollPaddingBottom) || 0) || box.top < room.top + (parseFloat(scrollPaddingTop) || 0)) list.scrollTop += box.top + box.height / 2 - (room.top + room.height / 2);
}

/**
 * Under a list that goes on: how many of its items are further down, or, at its end, further up. Pressed, it goes there.
 * It is for the eye and the pointer: the keyboard and a screen reader go through the list itself.
 */
function Further({ list, now: { fade, more } }: { list: RefObject<HTMLElement | null>; now: ListFade }) {
  const t = useT();
  if (fade === 'none') return null;
  const up = fade === 'top';
  const go = () => {
    const box = list.current!;
    // What stood at the one edge stands at the other then.
    const by = box.clientHeight - 2 * parseFloat(getComputedStyle(box).scrollPaddingBottom);
    box.scrollBy({ top: up ? -by : by, behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
  };
  return <button type="button" className="doc-further" aria-hidden="true" tabIndex={-1} onMouseDown={(event) => event.preventDefault()} onClick={go}>{t(up ? 'article.above' : 'article.below', { count: String(Math.max(1, more)) })}</button>;
}

function Pages({ list, here, after }: { list: GuideList; /** The address of this page. */ here: string; after?: boolean }) {
  const t = useT();
  const box = useRef<HTMLElement>(null);
  const [now, read] = useListFade(box);
  // Its room changes when a band comes at an edge of the window. Whoever does something in the list has it to themselves.
  useEffect(() => {
    const own = box.current;
    if (after || !own) return;
    const watch = new ResizeObserver(() => showIn(own));
    watch.observe(own);
    const end = () => watch.disconnect();
    for (const kind of ACTS) own.parentElement!.addEventListener(kind, end, { passive: true });
    return end;
  }, [after]);
  const press = (event: MouseEvent, address: string) => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    if (address !== here) {
      // Firefox counts one click for the Enter key too.
      if (event.detail === 0 || event.currentTarget.matches(':focus-visible')) pressed = address;
      return;
    }
    // The page is open already: its link leads to its top. The address keeps the mark that a page not to be named may have (UNTOLD in routeTemplate.ts).
    event.preventDefault();
    if (location.hash) replacePath(here + location.search);
    window.scrollTo({ top: 0, left: 0 });
  };
  const item = (address: string, name: string) => <li key={address}><AppLink className="app-side-item" href={address} aria-current={address === here ? 'page' : undefined} onClick={(event) => press(event, address)}>{name}</AppLink></li>;
  return (
    <div className={after ? 'doc-pages is-after' : 'doc-pages'}>
      <nav ref={box} className="doc-list" aria-label={t('landing.guide')} data-fade={now.fade === 'none' ? undefined : now.fade} onScroll={read}>
        <p className="ds-lbl">{t('landing.guide')}</p>
        <ul>{item(guidePath(), list.overview)}{GUIDE_PAGES.map(({ slug }) => item(guidePath(slug), list.names[slug]))}</ul>
        <p className="ds-lbl">{t('article.more')}</p>
        <ul lang="en">{ARTICLES.map(({ slug, name }) => item(articlePath(slug), name))}</ul>
      </nav>
      <Further list={box} now={now} />
    </div>
  );
}

/** How far below the upper edge of the page in the window a heading may stand and still be the one that is read. */
const EDGE = 48;

/** The heading the reader is under. Undefined until the app looks: the file of the page cannot know it. */
function useCurrentHeading(headings: readonly Heading[]): string | undefined {
  const [current, setCurrent] = useState<string>();
  useEffect(() => {
    let asked = 0;
    const look = () => {
      asked = 0;
      const edge = EDGE + (parseFloat(getComputedStyle(document.documentElement).scrollPaddingTop) || 0);
      const nodes = headings.flatMap(({ id }) => document.getElementById(id) ?? []);
      const top = (node: Element) => node.getBoundingClientRect().top;
      // The last sections may be too short to reach the upper edge: at the end of the page it is the one that was asked for, or the last.
      const inSight = nodes.filter((node) => top(node) > edge && top(node) < innerHeight);
      const atEnd = scrollY > 0 && scrollY + innerHeight >= document.documentElement.scrollHeight - 1;
      const under = nodes.filter((node) => top(node) <= edge).at(-1) ?? nodes[0];
      setCurrent(((atEnd && (inSight.find(({ id }) => `#${id}` === location.hash) ?? inSight.at(-1))) || under)?.id);
    };
    const soon = () => { asked ||= requestAnimationFrame(look); };
    look();
    for (const kind of ['scroll', 'resize', 'hashchange'] as const) addEventListener(kind, soon, { passive: true });
    return () => {
      cancelAnimationFrame(asked);
      for (const kind of ['scroll', 'resize', 'hashchange'] as const) removeEventListener(kind, soon);
    };
  }, [headings]);
  return current;
}

function Outline({ headings, lang }: { headings: readonly Heading[]; lang?: string }) {
  const t = useT();
  const current = useCurrentHeading(headings);
  const box = useRef<HTMLElement>(null);
  const [now, read] = useListFade(box);
  useEffect(() => { if (current) showIn(box.current!); }, [current]);
  return (
    <div className="doc-holds">
    <nav ref={box} className="doc-outline" aria-labelledby="doc-outline-title" data-fade={now.fade === 'none' ? undefined : now.fade} onScroll={read}>
      <p id="doc-outline-title" className="ds-lbl">{t('article.contents')}</p>
      <ol lang={lang}>{headings.map(({ id, title, level }) => <li key={id} data-level={level}><a href={`#${id}`} aria-current={id === current ? 'location' : undefined}>{title}</a></li>)}</ol>
    </nav>
    <Further list={box} now={now} />
    </div>
  );
}

/** `headings` begin with the page's own title, whose id names the page. `lang` is that of the text where it is not the reader's. */
export function GuideFrame({ list, here, headings, lead, lang, children }: { list: GuideList; here: string; headings: readonly Heading[]; lead: ReactNode; lang?: string; children: ReactNode }) {
  const [title] = headings;
  const page = useRef<HTMLElement>(null);
  useEffect(() => {
    if (pressed === here) page.current!.querySelector<HTMLElement>('.doc-side [aria-current="page"]')?.focus({ preventScroll: true });
    pressed = undefined;
  }, [here]);
  return (
    <main ref={page} className="doc-body doc-article" aria-labelledby={title!.id}>
      <header className="doc" lang={lang}>
        <h1 id={title!.id} className="doc-title">{title!.title}</h1>
        {lead}
      </header>
      <div className="doc-side">
        <Pages list={list} here={here} />
        <Outline headings={headings} lang={lang} />
      </div>
      <div className="doc">{children}</div>
      <Pages list={list} here={here} after />
    </main>
  );
}
