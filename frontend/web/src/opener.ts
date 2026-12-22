// What opened a sheet or a band, so that closing it can give the focus back. The focused element alone does not say it:
// Safari gives a button no focus when it is clicked, and the focus is then on the page or on a box around the button.
const CONTROL = 'a[href], button, input, select, textarea, summary, [tabindex]:not([tabindex="-1"])';

let pressed: HTMLElement | null = null;

/** Of the control pressed last and the element with the focus, the one that opened something. */
export function chooseOpener<E extends { contains(other: E): boolean }>(last: E | null, focused: E | null): E | null {
  return last && (!focused || focused.contains(last)) ? last : focused;
}

if (typeof document !== 'undefined') {
  document.addEventListener('click', (event) => {
    pressed = event.target instanceof Element ? event.target.closest<HTMLElement>(CONTROL) : null;
  }, true);
}

/** The control that opened what is being shown now, or null. */
export function openerNow(): HTMLElement | null {
  const focused = document.activeElement instanceof HTMLElement && document.activeElement !== document.body ? document.activeElement : null;
  return chooseOpener<HTMLElement>(pressed?.isConnected ? pressed : null, focused);
}

export function focusOpener(opener: HTMLElement | null): void {
  if (opener?.isConnected) opener.focus();
}
