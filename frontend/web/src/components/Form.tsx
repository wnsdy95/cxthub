// The parts every form and settings page is made of, as SPEC.md draws them (sections 8, 9, 37, 38, 40, 41, 52, 56).
import { useEffect, useId, useRef, useState, type InputHTMLAttributes, type ReactNode, type SelectHTMLAttributes } from 'react';
import { arriveAtSection } from '../arrival';
import { useT } from '../i18n';
import { askBeforeLeaving } from '../leaving';
import { CopyButton } from './CopyCommand';
import { useAsk } from './Sheet';
import { useUnread } from './Skeleton';

export function Chevron() {
  return <svg viewBox="0 0 12 12" aria-hidden="true"><path d="m2 4 4 4 4-4" /></svg>;
}

/** The platform's select with the design system's edge. `small` is the one in a row of a list or a toolbar. */
export function Select({ small, className, ...select }: SelectHTMLAttributes<HTMLSelectElement> & { small?: boolean }) {
  return <span className={`ds-sel${small ? ' ds-sel-s' : ''}`}><select className={className ? `ds-input ${className}` : 'ds-input'} {...select} /><Chevron /></span>;
}

export interface FieldControl { id: string; 'aria-describedby'?: string; 'aria-invalid'?: true }

/** The form whose field was refused: focus goes to that field, which names what is wrong with it. With a count, each time it was. */
export function useFocusRefused(refused: boolean | number) {
  const form = useRef<HTMLFormElement>(null);
  useEffect(() => { if (refused) form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus(); }, [refused]);
  return form;
}

/** A label, its control, a hint under it and what is wrong with it. `children` puts the ids on the control. */
export function Field({ label, hint, error, narrow, children }: { label: ReactNode; hint?: ReactNode; error?: ReactNode; narrow?: boolean; children: (control: FieldControl) => ReactNode }) {
  const id = useId();
  const described = [hint ? `${id}-hint` : '', error ? `${id}-error` : ''].filter(Boolean).join(' ');
  return (
    <div className={`ds-field${narrow ? ' ds-field-s' : ''}`}>
      <label htmlFor={id}>{label}</label>
      {children({ id, 'aria-describedby': described || undefined, 'aria-invalid': error ? true : undefined })}
      {hint && <p className="ds-hint" id={`${id}-hint`}>{hint}</p>}
      {error && <p className="ds-err" id={`${id}-error`}>{error}</p>}
    </div>
  );
}

/** A checkbox, or a radio in a group, with its words as the target. */
export function Check({ label, hint, type = 'checkbox', title, ...input }: { label: ReactNode; hint?: ReactNode } & Omit<InputHTMLAttributes<HTMLInputElement>, 'children'>) {
  const id = useId();
  return (
    <label className="ds-check" title={title}>
      <input type={type} aria-describedby={hint ? `${id}-hint` : undefined} {...input} />
      {type === 'radio' ? <b>{label}</b> : <span>{label}</span>}
      {hint && <span className="ds-hint" id={`${id}-hint`}>{hint}</span>}
    </label>
  );
}

/** A setting that acts at once and saves itself: the word On or Off stands beside it. */
export function Switch({ label, hint, error, checked, busy, disabled, onChange }: {
  label: ReactNode; hint?: ReactNode; error?: ReactNode; checked: boolean; busy?: boolean; disabled?: boolean; onChange: (checked: boolean) => void;
}) {
  const t = useT();
  const id = useId();
  return (
    <div className="ds-switch-row">
      <span id={id}>{label}</span>
      <button type="button" className="ds-switch" role="switch" aria-checked={checked} aria-busy={busy || undefined} aria-labelledby={id} aria-describedby={hint ? `${id}-hint` : undefined}
        disabled={disabled} onClick={() => { if (!busy) onChange(!checked); }}>
        <span aria-hidden="true">{t(checked ? 'common.on' : 'common.off')}</span><i aria-hidden="true" />
      </button>
      {hint && <span className="ds-hint" id={`${id}-hint`}>{hint}</span>}
      {error && <span className="ds-err" role="alert">{error}</span>}
    </div>
  );
}

/** Asks before the page is left while a form holds what was typed and not saved. Draw what it returns: the question. A form that is only a shape holds nothing. `sent`: what is asked while the form is on its way. */
export function useLeaveGuard(typed: boolean, sent?: string): ReactNode {
  const t = useT();
  const dirty = !useUnread() && typed;
  const [ask, sheet] = useAsk();
  useEffect(() => {
    if (!dirty) return;
    return askBeforeLeaving((go) => ask({ text: sent ?? t('settings.leaveConfirm'), action: t(sent ? 'common.close' : 'settings.leaveDo'), keep: t('settings.leaveStay'), run: go }));
  }, [dirty, ask, t, sent]);
  return sheet;
}

/** The last row of a settings form: how it stands, and Save. Leaving the page with changes asks first: a link of the app here, closing the tab in the browser's words. */
export function SaveBar({ dirty, saving, disabled, idle, children }: { dirty: boolean; saving: boolean; disabled?: boolean; /** Said while nothing has changed; "Saved" when not given. */ idle?: string; children?: ReactNode }) {
  const t = useT();
  const sheet = useLeaveGuard(dirty);
  return (
    <div className={`ds-savebar${dirty ? ' is-dirty' : ''}`}>
      <span role="status">{dirty ? t('settings.unsaved') : idle ?? t('settings.saved')}</span>
      {children}
      <button type="submit" className="ds-btn ds-btn-1" aria-busy={saving || undefined} disabled={!dirty || saving || disabled}>{saving ? t('common.saving') : t('common.save')}</button>
      {sheet}
    </div>
  );
}

/** One section of a settings page: its name at the left and what it holds at the right. */
export function Section({ title, lead, children, className, anchor }: { title: ReactNode; lead?: ReactNode; children: ReactNode; className?: string; /** Where a link of the page's list leads (SectionList). */ anchor?: string }) {
  const id = useId();
  return (
    <section className={`ds-sec ds-sec-2${className ? ` ${className}` : ''}`} id={anchor} aria-labelledby={id}>
      <header><h2 id={id}>{title}</h2>{lead && <p className="ds-meta">{lead}</p>}</header>
      {children}
    </section>
  );
}

/** What only the person who sets up the other end needs, closed under the text for everybody else. */
export function Details({ title, children }: { title: string; children: ReactNode }) {
  return <details className="ds-stack-details ds-small ds-read"><summary>{title}</summary>{children}</details>;
}

/**
 * The sections of a long page, at its top. They are plain links to a place on the page and not the app's own: the page is
 * not left, so nothing is asked about what was typed. The sections are drawn after the browser has looked for the one
 * the address names, so it is looked for once more.
 */
export function SectionList({ sections }: { sections: readonly (readonly [anchor: string, title: string])[] }) {
  const t = useT();
  useEffect(() => arriveAtSection(), []);
  return (
    <nav className="section-list" aria-label={t('legal.onThisPage')}>
      <ul>{sections.map(([anchor, title]) => <li key={anchor}><a className="ds-link" href={`#${anchor}`}>{title}</a></li>)}</ul>
    </nav>
  );
}

/** A notice with its level said in a word, never by color alone. */
export function Note({ level, word, role = 'note', className, children }: { level?: 'info' | 'ok' | 'warn' | 'bad'; word: ReactNode; role?: 'note' | 'status' | 'alert'; className?: string; children: ReactNode }) {
  return <div className={`ds-note${level ? ` ds-note-${level}` : ''}${className ? ` ${className}` : ''}`} role={role}><b>{word}</b><div>{children}</div></div>;
}

/** A button drawn over a real file input, so the browser's own "No file chosen" is never shown. */
export function FileButton({ children, small = true, ...input }: { children: ReactNode; small?: boolean } & InputHTMLAttributes<HTMLInputElement>) {
  return <label className={`ds-btn${small ? ' ds-btn-s' : ''} ds-file`}>{children}<input type="file" {...input} /></label>;
}

/** A secret that is typed: hidden, with a button that shows it. */
export function SecretInput({ name, ...input }: { /** What it is, for the button's name. */ name: string } & Omit<InputHTMLAttributes<HTMLInputElement>, 'type' | 'name'>) {
  const t = useT();
  const [shown, setShown] = useState(false);
  return (
    <div className="ds-with-btn">
      <input className="ds-input" autoComplete="off" spellCheck={false} {...input} type={shown ? 'text' : 'password'} />
      <button type="button" className="ds-btn" aria-pressed={shown} onClick={() => setShown(!shown)}>{t(shown ? 'common.hide' : 'common.show')}<span className="ds-vh"> {name}</span></button>
    </div>
  );
}

/** A value made here to be pasted elsewhere: it can be read and copied, not changed. */
export function CopyField({ label, value, hint }: { label: string; value: string; hint?: ReactNode }) {
  return (
    <Field label={label} hint={hint}>{(control) => (
      <div className="ds-with-btn">
        <input {...control} className="ds-input ds-mono" readOnly value={value} onFocus={(event) => event.currentTarget.select()} />
        <CopyButton text={value} label={label} target={(button) => button.parentElement?.querySelector('input') ?? null} />
      </div>
    )}</Field>
  );
}
