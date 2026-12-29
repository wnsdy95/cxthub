import { useT } from '../i18n';
import { copiedCommand, copiedSetup } from '../telemetry/events';
import { CopyCommand } from './CopyCommand';

/** How cxt is installed, as the README and the landing page give it. */
export const CXT_INSTALL = 'curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh';
/** The same on Windows, in PowerShell. */
export const CXT_INSTALL_WINDOWS = 'irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex';

/** From nothing to the first upload: install cxt, then connect a clone. `place` is the page, as analytics names it. */
export function SetupSteps({ address, place }: { address: string; place: Parameters<typeof copiedSetup>[0] }) {
  const t = useT();
  return (
    <ol className="ds-steps">
      <li>
        <p>{t('anchored.emptySetupInstall')}</p> <CopyCommand text={CXT_INSTALL} onCopy={copiedCommand('install_unix')} />
        <p>{t('anchored.emptySetupInstallWindows')}</p> <CopyCommand text={CXT_INSTALL_WINDOWS} onCopy={copiedCommand('install_windows')} />
      </li>
      <li><p>{t('anchored.emptySetupRun')}</p> <CopyCommand text={`cxt setup ${address}`} onCopy={copiedSetup(place)} /></li>
    </ol>
  );
}
