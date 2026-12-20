import { useMemo, useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import type { CreatedUploadToken } from '../types';
import { UPLOAD_TOKEN_ENV, UPLOAD_TOKEN_HEADER, cloudSetupScript, uploadTokenHost } from '../uploadTokens';
import { CopyCommand } from './CopyCommand';
import { ErrorText, useDateFormat } from './SpaceParts';
import { copiedCommand, errorCategory, track } from '../telemetry/events';

/** Upload tokens: make one (shown once), list, revoke. A token only uploads sessions. */
export function UploadTokens() {
  const t = useT();
  const qc = useQueryClient();
  const { dateTime } = useDateFormat();
  const tokens = useQuery({ queryKey: ['upload-tokens'], queryFn: api.listUploadTokens });
  const repositories = useQuery({ queryKey: ['repositories'], queryFn: api.listRepositories });
  const [name, setName] = useState('');
  const [made, setMade] = useState<CreatedUploadToken | null>(null);
  const create = useMutation({
    mutationFn: (tokenName: string) => api.createUploadToken(tokenName),
    onError: (error) => track('token_changed', { token_type: 'upload', action: 'created', result: 'failure', error_category: errorCategory(error) }),
    onSuccess: async (token) => {
      track('token_changed', { token_type: 'upload', action: 'created', result: 'success' });
      setMade(token);
      setName('');
      await qc.invalidateQueries({ queryKey: ['upload-tokens'] });
    },
  });
  const revoke = useMutation({
    mutationFn: (id: string) => api.revokeUploadToken(id),
    onError: (error) => track('token_changed', { token_type: 'upload', action: 'revoked', result: 'failure', error_category: errorCategory(error) }),
    onSuccess: async (_, id) => {
      track('token_changed', { token_type: 'upload', action: 'revoked', result: 'success' });
      if (made?.id === id) setMade(null);
      await qc.invalidateQueries({ queryKey: ['upload-tokens'] });
    },
  });
  function submit(event: FormEvent) {
    event.preventDefault();
    if (name.trim()) create.mutate(name.trim());
  }
  const list = tokens.data ?? [];
  return (
    <section className="account-card" aria-labelledby="account-upload-tokens-title">
      <h3 id="account-upload-tokens-title">{t('uploadTokens.title')}</h3>
      <p className="hint">{t('uploadTokens.hint')}</p>
      <form className="upload-token-form" onSubmit={submit}>
        <label>
          <span>{t('uploadTokens.name')}</span>
          <input value={name} maxLength={80} placeholder={t('uploadTokens.namePlaceholder')} onChange={(e) => setName(e.target.value)} />
        </label>
        <button type="submit" disabled={!name.trim() || create.isPending}>{create.isPending ? t('uploadTokens.making') : t('uploadTokens.make')}</button>
      </form>
      {made && <MadeToken token={made} repositories={repositories.data ?? []} onDone={() => setMade(null)} />}
      {list.map((token) => (
        <div key={token.id} className="settings-slot">
          <div className="settings-slot-info">
            <strong>{token.name}</strong>
            <code>…{token.hint}</code>
            <em>
              {t('uploadTokens.made', { at: dateTime(token.created_at) })}
              {' · '}
              {token.last_used_at
                ? t('uploadTokens.lastUsed', { at: dateTime(token.last_used_at), machine: token.last_machine || t('uploadTokens.unknownMachine') })
                : t('uploadTokens.neverUsed')}
            </em>
          </div>
          <button type="button" className="ghost mini" disabled={revoke.isPending}
            onClick={() => { if (confirm(t('uploadTokens.revokeConfirm', { name: token.name }))) revoke.mutate(token.id); }}>
            {t('uploadTokens.revoke')}
          </button>
        </div>
      ))}
      {tokens.isSuccess && list.length === 0 && !made && <p className="account-empty-state">{t('uploadTokens.empty')}</p>}
      <ErrorText error={tokens.error ?? create.error ?? revoke.error} />
    </section>
  );
}

function MadeToken({ token, repositories, onDone }: { token: CreatedUploadToken; repositories: { owner_username: string; slug: string }[]; onDone: () => void }) {
  const t = useT();
  const origin = location.origin;
  const [picked, setPicked] = useState(0);
  const repository = repositories[picked];
  const script = useMemo(
    () => cloudSetupScript(origin, repository?.owner_username ?? '<owner>', repository?.slug ?? '<repository>'),
    [origin, repository],
  );
  return (
    <div className="upload-token-made" role="status">
      <p className="warn-red">{t('uploadTokens.once')}</p>
      <CopyCommand text={token.token} onCopy={copiedCommand('upload_token')} />
      <h4>{t('uploadTokens.claudeTitle')}</h4>
      <ol>
        <li>{t('uploadTokens.claudeSecret')}
          <dl className="upload-token-fields">
            <dt>{t('uploadTokens.host')}</dt><dd><code>{uploadTokenHost(origin)}</code></dd>
            <dt>{t('uploadTokens.header')}</dt><dd><code>{UPLOAD_TOKEN_HEADER}</code></dd>
            <dt>{t('uploadTokens.prefix')}</dt><dd>{t('uploadTokens.noPrefix')}</dd>
            <dt>{t('uploadTokens.value')}</dt><dd>{t('uploadTokens.theTokenAbove')}</dd>
          </dl>
        </li>
        <li>{t('uploadTokens.claudeScript')}
          {repositories.length > 1 && (
            <select aria-label={t('uploadTokens.repository')} value={picked} onChange={(e) => setPicked(Number(e.target.value))}>
              {repositories.map((r, index) => <option key={`${r.owner_username}/${r.slug}`} value={index}>{r.owner_username}/{r.slug}</option>)}
            </select>
          )}
          <CopyCommand text={script} onCopy={copiedCommand('upload_script')} />
          <p className="hint">{t('uploadTokens.claudeFolder')}</p>
        </li>
      </ol>
      <h4>{t('uploadTokens.otherTitle')}</h4>
      <p>{t('uploadTokens.otherBody', { env: UPLOAD_TOKEN_ENV })}</p>
      <CopyCommand text={`${UPLOAD_TOKEN_ENV}=${token.token}`} onCopy={copiedCommand('upload_token_env')} />
      <button type="button" className="ghost mini" onClick={onDone}>{t('uploadTokens.done')}</button>
    </div>
  );
}
