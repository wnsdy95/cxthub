import { useT, type MsgKey } from '../i18n';
import { Section } from './Form';
import { atLeast, ROLE_CAPABILITIES, ROLES, type RoleCapability } from '../roles';

const CAPABILITY_KEYS: Record<RoleCapability, MsgKey> = {
  viewContext: 'settings.capabilityViewContext',
  pullTeamAssets: 'settings.capabilityPullTeamAssets',
  pushContext: 'settings.capabilityPushContext',
  manageTeamAssets: 'settings.capabilityManageTeamAssets',
  administerRepository: 'settings.capabilityAdministerRepository',
};

export function RoleCapabilities() {
  const t = useT();
  return (
    <Section title={t('settings.roleCapabilitiesTitle')} lead={t('settings.roleLadder')}>
     <div className="ds-stack ds-wide">
      {/* Each role adds one thing, so a narrow window lists that instead of a table wider than itself. One of the two is
          drawn at any width, and the other is not read out either. */}
      <div className="ds-stack ds-stack-s ds-wide role-list">
        <p className="ds-meta">{t('settings.roleIncludesAbove')}</p>
        <ul className="ds-rows" aria-label={t('settings.roleCapabilitiesTable')}>
          {ROLE_CAPABILITIES.map(({ id, minimumRole }) => <li key={id}><div><p className="ds-name">{t(`roles.${minimumRole}_name`)}</p><p>{t(CAPABILITY_KEYS[id])}</p></div></li>)}
        </ul>
      </div>
      <div className="ds-stack ds-stack-s ds-wide role-table">
      <div className="ds-tbl-box" role="region" tabIndex={0} aria-label={t('settings.roleCapabilitiesTable')}>
        <table className="ds-tbl">
          <caption className="ds-vh">{t('settings.roleCapabilitiesTable')}</caption>
          <thead>
            <tr>
              <th scope="col">{t('settings.capabilityColumn')}</th>
              {ROLES.map((role) => (
                <th scope="col" key={role} title={t(`roles.${role}` as MsgKey)}>
                  {t(`roles.${role}_name`)}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {ROLE_CAPABILITIES.map((capability) => {
              const label = t(CAPABILITY_KEYS[capability.id]);
              return (
                <tr key={capability.id}>
                  <th scope="row">{label}</th>
                  {ROLES.map((role) => {
                    const allowed = atLeast(role, capability.minimumRole);
                    return (
                      <td key={role}>
                        {allowed ? <svg className="ds-icon ds-icon-s" viewBox="0 0 12 12" aria-hidden="true"><path d="m2 6 3 3 5-6" /></svg> : <span className="ds-no" aria-hidden="true">−</span>}
                        <span className="ds-vh">{t(allowed ? 'settings.capabilityAllowed' : 'settings.capabilityDenied', { role: t(`roles.${role}_name`), capability: label })}</span>
                      </td>
                    );
                  })}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      <p className="ds-meta ds-read">{t('settings.roleIncludesLeft')}</p>
      </div>
      <p className="ds-meta ds-read">{t('settings.roleCapabilitiesHint')}</p>
     </div>
    </Section>
  );
}
