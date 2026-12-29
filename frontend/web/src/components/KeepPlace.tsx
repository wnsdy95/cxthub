import { Component, type RefObject } from 'react';

/** What the reader can have a place in: where it is, its items, and what stands over them at the top. */
const LISTS = [
  { items: '.app-stage a.anchor-commit, .app-stage summary[data-fold]', head: '.anchor-commits-head', picks: true },
  { items: '.app-stage [data-event-index]', head: '.anchor-conversation-bar', picks: false },
  // Not what is in a closed group: it has no place on the screen.
  { items: '.app-side :is(section > ul, details[open]) a.app-side-item', head: undefined, picks: false },
] as const;

/**
 * `follow` is what the reader chose: it is held where it was also when it is a new element in another part of the list.
 * `focused` is the item with the focus on it or on a link beside it, `active`. `before` are the items over the first one
 * that was seen, the nearest first, and `top` is where that one stood.
 */
interface Place { selector: string; scroller: Element; items: { item: HTMLElement; top: number; follow: boolean }[]; focused?: HTMLElement; active?: HTMLElement; before: HTMLElement[]; top: number }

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
    const active = document.activeElement instanceof HTMLElement ? document.activeElement : undefined;
    const item = active?.closest('.anchor-commit-row')?.querySelector('a.anchor-commit') ?? active?.closest('.anchor-old-branch')?.querySelector('summary') ?? active;
    const focused = all.find((each) => each === item);
    const picked = [seen.find((each) => each.item === focused), picks && chosen ? seen.find((each) => each.item.dataset.commit === chosen) : undefined];
    // At the top nothing was scrolled to: what is new there is seen. Whole items stand before one that is cut off.
    const scrolled = scroller.scrollTop > 0 ? [...seen.filter(({ at }) => at.top >= top), ...seen] : [];
    const items = [...picked, ...scrolled].filter((each) => each !== undefined).map((each) => ({ item: each.item, top: each.at.top, follow: picked.includes(each) }));
    const before = scrolled.length > 0 ? all.slice(0, all.indexOf(seen[0].item)).reverse() : [];
    return items.length > 0 || focused ? [{ selector, scroller, items, focused, active: focused && active, before, top: scrolled[0]?.at.top ?? 0 }] : [];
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
    // A commit that was put in a closed fold is now the line that says so, and a fold that stands under another commit, or
    // is gone, the one that holds its commits or a commit of it.
    const now = (item: HTMLElement) => {
      if (item.isConnected) return item;
      const { commit, fold } = item.dataset;
      const sha = commit ?? [...before.folded ?? []].find(([, at]) => at === fold)?.[0] ?? '';
      const find = (name: string, value = '') => this.props.within.current?.querySelector<HTMLElement>(`[data-${name}="${CSS.escape(value)}"]`) ?? undefined;
      const line = () => find('fold', this.props.folded?.get(sha));
      return commit ? find('commit', sha) ?? line() : line() ?? find('commit', sha);
    };
    // When all that was seen is gone, as when a branch is rebased and what was seen goes into a fold, its place is taken by
    // what now follows the last item before it: the new version, or what comes after the branch.
    const follower = (selector: string, before: HTMLElement[]) => {
      const last = before.find((item) => item.isConnected);
      const all = last ? [...this.props.within.current?.closest('.app-body')?.querySelectorAll<HTMLElement>(selector) ?? []] : [];
      return last && all[all.indexOf(last) + 1];
    };
    for (const { selector, scroller, items, focused, active, before: over, top: first } of places ?? []) {
      // A row that moved past others in the list loses the focus on the way.
      if (focused && document.activeElement === document.body) {
        const row = now(focused), link = active?.dataset.relationTo;
        const beside = link && row?.closest('.anchor-commit-row')?.querySelector<HTMLElement>(`[data-relation-to="${CSS.escape(link)}"]`);
        (active?.isConnected ? active : beside || row)?.focus({ preventScroll: true });
      }
      const kept = items.map(({ item, top, follow }) => ({ item: item.isConnected ? item : follow ? now(item) : undefined, top })).find(({ item }) => item) ?? { item: follower(selector, over), top: first };
      const moved = kept.item ? kept.item.getBoundingClientRect().top - kept.top : 0;
      if (Math.abs(moved) >= 1) scroller.scrollTop += moved;
    }
  }

  render() { return null; }
}
