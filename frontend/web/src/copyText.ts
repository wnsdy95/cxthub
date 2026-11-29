// Copy a command to the clipboard, or, where the browser does not allow it
// (a server reached over plain http, a denied permission), select the text on
// the page so the person can copy it with the keyboard.
export type CopyOutcome = 'copied' | 'selected';

type Clipboard = Pick<globalThis.Clipboard, 'writeText'>;

export function selectText(element: Element | null): void {
  if (!element || typeof document === 'undefined' || typeof window === 'undefined') return;
  const selection = window.getSelection();
  if (!selection) return;
  const range = document.createRange();
  range.selectNodeContents(element);
  selection.removeAllRanges();
  selection.addRange(range);
}

export async function copyOrSelect(
  text: string,
  element: Element | null,
  clipboard: Clipboard | undefined = typeof navigator === 'undefined' ? undefined : navigator.clipboard,
): Promise<CopyOutcome> {
  if (clipboard) {
    try {
      await clipboard.writeText(text);
      return 'copied';
    } catch {
      /* Not allowed here: fall back to selecting the text. */
    }
  }
  selectText(element);
  return 'selected';
}
