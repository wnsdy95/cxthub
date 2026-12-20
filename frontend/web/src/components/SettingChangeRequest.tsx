// A request, from someone who may not change a setting, that the people who may change it.
// The server e-mails them; this form never learns who they are.
import { useId, useState, type FormEvent } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { ApiError, api } from '../api';
import { repositoryRoleLabel } from '../accountText';
import { useT } from '../i18n';
import { trackedOutcome } from '../telemetry/events';
import type { SettingChangeKind } from '../types';
import { AppLink } from './AppLink';
import { LoadingNote, useDateFormat } from './SpaceParts';

/** The most characters a note may hold; the server refuses more. */
export const SETTING_CHANGE_MESSAGE_LIMIT = 500;

type Translate = ReturnType<typeof useT>;

export interface SettingChoice {
  setting: string;
  label: string;
  values: Array<{ value: string; label: string }>;
}

/** The repository settings a request may name, with the values each may take, as the server lists them. */
export function repositorySettingChoices(t: Translate): SettingChoice[] {
  return [
    { setting: 'visibility', label: t('settings.visibility'), values: [{ value: 'private', label: t('common.private') }, { value: 'public', label: t('common.public') }] },
    { setting: 'public_role', label: t('settings.nonMemberRole'), values: [{ value: 'viewer', label: t('settings.roleViewerWeb') }, { value: 'puller', label: t('settings.rolePullerWeb') }] },
    { setting: 'secrets_policy', label: t('about.secretsSettings'), values: [{ value: 'members', label: t('settings.policyMaintainer') }, { value: 'owner', label: t('settings.policyOwner') }] },
    { setting: 'settings_policy', label: t('settings.settingsPolicy'), values: [{ value: 'members', label: t('settings.policyMaintainer') }, { value: 'owner', label: t('settings.policyOwner') }] },
    { setting: 'gh_visibility_sync', label: t('settings.ghSync'), values: [{ value: 'on', label: t('settingRequest.on') }, { value: 'off', label: t('settingRequest.off') }] },
  ];
}

/**
 * The organization settings a request may name. An admin may change all but the default repository role,
 * which is an owner's alone: an admin is offered that one only.
 */
export function organizationSettingChoices(t: Translate, adminCanChange: boolean): SettingChoice[] {
  const baseAccess: SettingChoice = {
    setting: 'default_repository_role',
    label: t('organization.baseAccess'),
    values: [{ value: 'none', label: t('organization.noBaseAccess') }, ...['viewer', 'puller', 'member', 'maintainer', 'owner'].map((role) => ({ value: role, label: repositoryRoleLabel(t, role) }))],
  };
  if (adminCanChange) return [baseAccess];
  return [
    { setting: 'repository_creation', label: t('organization.repositoryCreation'), values: [{ value: 'admins', label: t('organization.adminsOnly') }, { value: 'members', label: t('organization.allMembers') }] },
    { setting: 'default_repository_visibility', label: t('organization.defaultVisibility'), values: [{ value: 'private', label: t('common.private') }, { value: 'public', label: t('common.public') }] },
    { setting: 'allow_public_repositories', label: t('organization.allowPublic'), values: [{ value: 'true', label: t('common.yes') }, { value: 'false', label: t('common.no') }] },
    baseAccess,
  ];
}

/** What to tell the requester when the server refuses, in the UI's language: never the server's English. */
export function settingChangeErrorText(t: Translate, error: unknown): string {
  if (!(error instanceof ApiError)) return t('settingRequest.failed');
  if (error.status === 429) return t('settingRequest.rateLimited');
  if (error.code === 'email_unavailable') return t('settingRequest.emailUnavailable');
  if (error.code === 'setting_change_allowed') return t('settingRequest.allowed');
  if (error.code === 'setting_change_no_recipient') return t('settingRequest.noRecipient');
  if (error.status === 403) return t('settingRequest.forbidden');
  if (error.status === 400) return t('settingRequest.invalid');
  return t('settingRequest.failed');
}

/** The words a request's setting and value are shown with, from the choices the form offers. */
export function settingChangeLabels(t: Translate, kind: SettingChangeKind, setting: string, value: string): { setting: string; value: string } {
  const choice = (kind === 'repository' ? repositorySettingChoices(t) : organizationSettingChoices(t, false)).find((entry) => entry.setting === setting);
  return { setting: choice?.label ?? setting, value: choice?.values.find((entry) => entry.value === value)?.label ?? value };
}

/**
 * A request as its recipient reads it, from the e-mail's link (/settings/requests/{id}): who asked, what, when,
 * and the note, which the e-mail does not carry. To anyone but the requester and those who may change the setting,
 * the server answers that it does not exist.
 */
export function SettingChangeRequestPage({ id }: { id: string }) {
  const t = useT();
  const { dateTime } = useDateFormat();
  const query = useQuery({ queryKey: ['settingChangeRequest', id], queryFn: () => api.getSettingChangeRequest(id), retry: false });
  const request = query.data;
  const labels = request ? settingChangeLabels(t, request.kind, request.setting, request.value) : null;
  return (
    <main className="invitation-page setting-change-page">
      <h1>{t('settingRequest.pageTitle')}</h1>
      {query.isLoading && <LoadingNote />}
      {query.error && <p className="err" role="alert">{query.error instanceof ApiError && query.error.status === 404 ? t('settingRequest.pageMissing') : t('settingRequest.failed')}</p>}
      {request && labels && (
        <>
          <p>{t('settingRequest.pageAsked', { who: request.requester_username, setting: labels.setting, target: request.target_name, value: labels.value })}</p>
          <p className="hint">{t('settingRequest.pageAt', { when: dateTime(request.created_at) })}</p>
          <h2 className="profile-section">{t('settingRequest.pageNote')}</h2>
          {request.message ? <blockquote className="setting-change-note">{request.message}</blockquote> : <p className="hint">{t('settingRequest.pageNoNote')}</p>}
          <p><AppLink className="account-secondary-button" href={request.target_path}>{t('settingRequest.pageOpen')}</AppLink></p>
        </>
      )}
    </main>
  );
}

export function SettingChangeRequest({ kind, targetId, choices }: { kind: SettingChangeKind; targetId: string; choices: SettingChoice[] }) {
  const t = useT();
  const id = useId();
  const [setting, setSetting] = useState(choices[0]?.setting ?? '');
  const choice = choices.find((entry) => entry.setting === setting) ?? choices[0];
  const [value, setValue] = useState(choice?.values[0]?.value ?? '');
  const [message, setMessage] = useState('');
  const send = useMutation({
    mutationFn: () => api.requestSettingChange(kind, targetId, { setting, value, message }),
    ...trackedOutcome('setting_change_requested', { scope: kind }),
    onSuccess: () => setMessage(''),
  });
  if (!choice) return null;
  const remaining = SETTING_CHANGE_MESSAGE_LIMIT - [...message].length;

  function pick(next: string) {
    setSetting(next);
    setValue(choices.find((entry) => entry.setting === next)?.values[0]?.value ?? '');
    send.reset();
  }
  function submit(event: FormEvent) {
    event.preventDefault();
    if (remaining < 0 || send.isPending) return;
    send.mutate();
  }

  return (
    <form className="form setting-change-request" onSubmit={submit} aria-labelledby={`${id}-title`}>
      <h3 id={`${id}-title`} className="profile-section">{t('settingRequest.title')}</h3>
      <p className="hint">{t('settingRequest.hint')}</p>
      <label className="policy-row">
        <span>{t('settingRequest.setting')}</span>
        <select value={choice.setting} onChange={(event) => pick(event.target.value)}>
          {choices.map((entry) => <option key={entry.setting} value={entry.setting}>{entry.label}</option>)}
        </select>
      </label>
      <label className="policy-row">
        <span>{t('settingRequest.value')}</span>
        <select value={value} onChange={(event) => { setValue(event.target.value); send.reset(); }}>
          {choice.values.map((entry) => <option key={entry.value} value={entry.value}>{entry.label}</option>)}
        </select>
      </label>
      <label className="setting-change-message">
        <span>{t('settingRequest.message')}</span>
        <textarea value={message} rows={3} placeholder={t('settingRequest.messagePlaceholder')} onChange={(event) => setMessage(event.target.value)} aria-describedby={`${id}-remaining`} />
        <small id={`${id}-remaining`} className={remaining < 0 ? 'err' : 'hint'}>{t('settingRequest.remaining', { count: remaining })}</small>
      </label>
      <div className="modal-actions">
        {send.isSuccess && <span className="ok-msg" role="status">{t('settingRequest.sent')}</span>}
        {send.isError && <span className="err" role="alert">{settingChangeErrorText(t, send.error)}</span>}
        <button type="submit" disabled={send.isPending || remaining < 0}>{send.isPending ? t('settingRequest.sending') : t('settingRequest.send')}</button>
      </div>
    </form>
  );
}
