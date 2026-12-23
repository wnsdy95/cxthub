import type { AnchorHTMLAttributes, Ref } from 'react';
import { leave } from '../leaving';
import { warm } from '../onDemand';
import { navigate } from '../route';

/** A link inside the app. Pointed at or focused, it reads the file of the page it leads to, if that page has its own. */
export function AppLink({ href, onClick, onPointerEnter, onFocus, elementRef, ...props }: AnchorHTMLAttributes<HTMLAnchorElement> & { href: string; elementRef?: Ref<HTMLAnchorElement> }) {
  return <a {...props} ref={elementRef} href={href} onPointerEnter={(event) => {
    onPointerEnter?.(event);
    warm(href);
  }} onFocus={(event) => {
    onFocus?.(event);
    warm(href);
  }} onClick={(event) => {
    onClick?.(event);
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || props.target === '_blank' || props.download) return;
    event.preventDefault();
    leave(() => navigate(href));
  }} />;
}
