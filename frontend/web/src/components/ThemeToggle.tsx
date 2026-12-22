import { useId, type ReactNode } from 'react';
import { useT } from '../i18n';
import { THEMES, useTheme } from '../theme';

/** A half-filled circle for the system's own choice, a sun and a moon. */
const ICONS: Record<(typeof THEMES)[number], ReactNode> = {
  auto: <><circle cx="8" cy="8" r="5.5" /><path d="M8 2.5a5.5 5.5 0 0 1 0 11z" fill="currentColor" /></>,
  light: <><circle cx="8" cy="8" r="3" /><path d="M8 1v2M8 13v2M1 8h2M13 8h2M3 3l1.5 1.5M11.5 11.5 13 13M13 3l-1.5 1.5M4.5 11.5 3 13" /></>,
  dark: <path d="M13.5 9.6A5.8 5.8 0 0 1 6.4 2.5a5.8 5.8 0 1 0 7.1 7.1z" />,
};

/** Auto, Light or Dark: three radio buttons on the app bar, each drawn as an icon and named by its word. */
export function ThemeToggle({ words = false }: { /** The words beside the icons, where there is room for them. */ words?: boolean }) {
  const t = useT();
  const name = useId();
  const { theme, setTheme } = useTheme();
  return (
    <fieldset className="ds-theme">
      <legend className="ds-vh">{t('theme.legend')}</legend>
      {THEMES.map((value) => (
        <label key={value} title={t(`theme.${value}`)}>
          <input type="radio" name={name} value={value} checked={theme === value} onChange={() => setTheme(value)} />
          <svg className="ds-icon" viewBox="0 0 16 16" aria-hidden="true">{ICONS[value]}</svg>
          <span className={words ? undefined : 'ds-vh'}>{t(`theme.${value}`)}</span>
        </label>
      ))}
    </fieldset>
  );
}
