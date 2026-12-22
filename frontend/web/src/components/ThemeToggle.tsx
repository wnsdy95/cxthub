import { useId } from 'react';
import { useT } from '../i18n';
import { THEMES, useTheme } from '../theme';

/** Auto, Light or Dark: three radio buttons on the app bar. */
export function ThemeToggle() {
  const t = useT();
  const name = useId();
  const { theme, setTheme } = useTheme();
  return (
    <fieldset className="ds-theme">
      <legend className="ds-vh">{t('theme.legend')}</legend>
      {THEMES.map((value) => (
        <label key={value}>
          <input type="radio" name={name} value={value} checked={theme === value} onChange={() => setTheme(value)} />
          {t(`theme.${value}`)}
        </label>
      ))}
    </fieldset>
  );
}
