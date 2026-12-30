// The texts about trials, in files of their own: they are read once the server offers a trial, and until then nothing is
// said of one.
import { useEffect, useState } from 'react';
import { part, type Part } from '../onDemand';
import { stayWithout } from '../reload';
import { format, lookup, useLocale, type Leaves, type Locale, type Vars } from './index';
import type { TrialTexts } from './locales/ko.trial';

export type TrialT = (key: Leaves<TrialTexts>, vars?: Vars) => string;

const never = () => false;
export const TRIAL_TEXTS: Record<Locale, Part<TrialTexts>> = {
  ko: part(never, async () => (await import('./locales/ko.trial')).koTrial),
  en: part(never, async () => (await import('./locales/en.trial')).enTrial),
};

/** Says a text about trials in the reader's language. Undefined while the texts are not `wanted` or not read, null when they cannot be. */
export function useTrialT(wanted: boolean): TrialT | null | undefined {
  const locale = useLocale();
  const file = TRIAL_TEXTS[locale];
  const [failed, setFailed] = useState(false);
  const [, setRead] = useState<Locale>();
  useEffect(() => {
    if (!wanted) return;
    let here = true;
    file.load().then(() => { if (here) setRead(locale); }, async () => { if (await stayWithout(() => here)) setFailed(true); });
    return () => { here = false; };
  }, [wanted, file, locale]);
  // After a change of the browser's language the earlier one stays until the new one is read: a form keeps what was typed.
  const texts = file.now ?? TRIAL_TEXTS.en.now ?? TRIAL_TEXTS.ko.now;
  if (!wanted) return undefined;
  return texts ? (key, vars) => format(lookup(texts, key) ?? key, vars) : failed ? null : undefined;
}
