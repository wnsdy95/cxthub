// The divider between the commits and what is open: how far it moves. Its place is a share of the width, in percent,
// and neither pane gets narrower than the design system allows.

/** Where the divider stands until it is moved. */
export const SPLIT_DEFAULT = 47;
/** The least width of the commits, and of what is open with the rule beside it, in pixels, as the tokens have them. */
const LIST_MIN = 360;
const PANE_MIN = 401;

export function splitLimits(width: number): { min: number; max: number } {
  if (!(width > 0)) return { min: SPLIT_DEFAULT, max: SPLIT_DEFAULT };
  const min = Math.min(100, Math.ceil((LIST_MIN / width) * 100));
  return { min, max: Math.max(min, Math.floor(((width - PANE_MIN) / width) * 100)) };
}

/** The share inside the limits, as exact as the pointer that asked for it. */
export function clampShare(split: number, width: number): number {
  const { min, max } = splitLimits(width);
  return Math.min(max, Math.max(min, split));
}

/** In whole percent, as the divider tells it. */
export function clampSplit(split: number, width: number): number {
  return Math.round(clampShare(split, width));
}

/** The share that puts the line on a whole pixel, so that the line and its handle stay sharp. */
export function onPixel(split: number, width: number): number {
  return width > 0 ? (Math.round((clampShare(split, width) / 100) * width) / width) * 100 : split;
}

/** Where a key moves the divider, or undefined for a key that does not. */
export function splitAfterKey(key: string, shift: boolean, split: number, width: number): number | undefined {
  const { min, max } = splitLimits(width);
  const step = shift ? 10 : 2;
  switch (key) {
    case 'ArrowLeft': return clampSplit(split - step, width);
    case 'ArrowRight': return clampSplit(split + step, width);
    case 'Home': return min;
    case 'End': return max;
    case 'Enter': return clampSplit(SPLIT_DEFAULT, width);
    default: return undefined;
  }
}

/** The stored place of the divider; anything that is not a share of the width is the usual one. */
export function splitFromStored(stored: string | null): number {
  const value = Number(stored);
  return stored !== null && stored.trim() !== '' && value >= 0 && value <= 100 ? value : SPLIT_DEFAULT;
}
