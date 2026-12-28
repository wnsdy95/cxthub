import { Component, type RefObject } from 'react';

/** What the reader can have a place in: where it is, its items, and what stands over them at the top. */
const LISTS = [
  { items: '.app-stage a.anchor-commit, .app-stage summary[data-fold]', head: '.anchor-commits-head', picks: true },
  { items: '.app-stage [data-event-index]', head: '.anchor-conversation-bar', picks: false },
  { items: '.app-side a.app-side-item', head: undefined, picks: false },
] as const;

interface Place { scroller: Element; items: { item: HTMLElement; top: number }[]; focused?: HTMLElement }

/** What scrolls the element: a pane of its own on a wide screen, the page on a narrow one. */
function scrollerOf(element: Element): Element {
  for (let at = element.parentElement; at && at !== document.body; at = at.parentElement) {
    if (/auto|scroll/.test(getComputedStyle(at).overflowY)) return at;
  }
  return document.scrollingElement ?? document.documentElement;
}

function placesIn(page: Element, chosen?: string): Place[] {
  return LISTS.flatMap(({ items: selector, head, picks }) => {
    const all = [...page.querySelectorAll<HTMLElement>(selector)];
    if (all.length === 0) return [];
    const scroller = scrollerOf(all[0]);
    const whole = scroller === document.scrollingElement;
    const box = scroller.getBoundingClientRect();
    const covered = head ? page.querySelector(head)?.getBoundingClientRect().bottom ?? 0 : 0;
    const top = Math.max(whole ? 0 : box.top, covered), bottom = whole ? window.innerHeight : box.bottom;
    const seen = all.map((item) => ({ item, at: item.getBoundingClientRect() })).filter(({ at }) => at.height > 0 && at.bottom > top && at.top < bottom);
    const focused = all.find((item) => item === document.activeElement);
    const first = [
      seen.find(({ item }) => item === focused),
      picks && chosen ? seen.find(({ item }) => item.dataset.commit === chosen) : undefined,
      // At the top nothing was scrolled to: what is new there is seen. Whole items stand before one that is cut off.
      ...(scroller.scrollTop > 0 ? [...seen.filter(({ at }) => at.top >= top), ...seen] : []),
    ].filter((each) => each !== undefined);
    return first.length > 0 ? [{ scroller, items: first.map(({ item, at }) => ({ item, top: at.top })), focused }] : [];
  });
}

/**
 * Keeps what the reader has focused, picked or scrolled to where it is on the screen when `of` becomes something else
 * and rows come in above it. `folded` names, for each commit in a fold, the commit the fold stands under. A browser with scroll anchoring does a part of this itself; Safari does none of it.
 */
export class KeepPlace extends Component<{ within: RefObject<HTMLElement>; of: unknown; chosen?: string; folded?: ReadonlyMap<string, string> }> {
  getSnapshotBeforeUpdate(before: Readonly<KeepPlace['props']>): Place[] | null {
    const page = before.of === this.props.of ? null : this.props.within.current?.closest('.app-body');
    return page ? placesIn(page, before.chosen) : null;
  }

  componentDidUpdate(before: Readonly<KeepPlace['props']>, _state: unknown, places: Place[] | null) {
    for (const { scroller, items, focused } of places ?? []) {
      // A row that moved past others in the list loses the focus on the way.
      if (focused?.isConnected && document.activeElement === document.body) focused.focus({ preventScroll: true });
      // A commit that was put in a closed fold hands the focus to the line that says so, and a fold that stands under
      // another commit now, or is gone, to the one that holds its commits or to a commit of it.
      if (focused && !focused.isConnected && document.activeElement === document.body) {
        const { commit, fold } = focused.dataset;
        const sha = commit ?? [...before.folded ?? []].find(([, at]) => at === fold)?.[0] ?? '';
        const find = (name: string, value = '') => this.props.within.current?.querySelector<HTMLElement>(`[data-${name}="${CSS.escape(value)}"]`);
        const line = () => find('fold', this.props.folded?.get(sha));
        (commit ? find('commit', sha) ?? line() : line() ?? find('commit', sha))?.focus({ preventScroll: true });
      }
      const kept = items.find(({ item }) => item.isConnected);
      const moved = kept ? kept.item.getBoundingClientRect().top - kept.top : 0;
      if (Math.abs(moved) >= 1) scroller.scrollTop += moved;
    }
  }

  render() { return null; }
}
