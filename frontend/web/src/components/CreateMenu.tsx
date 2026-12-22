import { accountCreationPath, repositoryCreationPath } from '../route';
import { useT } from '../i18n';
import { AppLink } from './AppLink';
import { BarMenu } from './BarMenu';

/** What a signed-in reader can create, from any page. */
export function CreateMenu() {
  const t = useT();
  return (
    <BarMenu icon label={t('createMenu.title')} trigger={<svg className="ds-icon" viewBox="0 0 16 16" aria-hidden="true"><path d="M8 2v12M2 8h12" /></svg>}>
      <ul>
        <li><AppLink href={repositoryCreationPath()}>{t('createMenu.repository')}</AppLink></li>
        <li><AppLink href={accountCreationPath('organizations')}>{t('createMenu.organization')}</AppLink></li>
        <li><AppLink href={accountCreationPath('enterprises')}>{t('createMenu.enterprise')}</AppLink></li>
      </ul>
    </BarMenu>
  );
}
