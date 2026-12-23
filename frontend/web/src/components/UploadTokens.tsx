import { useMemo, useRef, useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useT } from '../i18n';
import type { CreatedUploadToken } from '../types';
import { UPLOAD_TOKEN_ENV, UPLOAD_TOKEN_HEADER, cloudSetupScript, uploadTokenHost } from '../uploadTokens';
import { AskRow } from './AskRow';
import { CopyCommand } from './CopyCommand';
import { Field, Section, Select } from './Form';
import { ShownOnce } from './ShownOnce';
import { ErrorText, useDateFormat } from './SpaceParts';
import { ButtonShape, RowsShape } from './Shapes';
import { Read } from './Skeleton';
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
  const nameField = useRef<HTMLInputElement>(null);
  return (
    <Section anchor="upload-tokens" title={t('uploadTokens.title')} lead={t('uploadTokens.hint')}>
      <div className="ds-stack ds-wide">
        <form onSubmit={submit}>
          <Field label={t('uploadTokens.name')}>{(control) => (
            <div className="ds-with-btn">
              <input {...control} ref={nameField} className="ds-input" value={name} maxLength={80} placeholder={t('uploadTokens.namePlaceholder')} onChange={(e) => setName(e.target.value)} />
              <button type="submit" className="ds-btn ds-btn-1" disabled={!name.trim() || create.isPending} aria-busy={create.isPending || undefined}>{create.isPending ? t('uploadTokens.making') : t('uploadTokens.make')}</button>
            </div>
          )}</Field>
        </form>
        {made && <MadeToken token={made} repositories={repositories.data ?? []} onDone={() => { setMade(null); nameField.current?.focus(); }} />}
        <Read keep pending={tokens.isPending} shape={<RowsShape name="CI: ledger-core …cd01" lines={[`${t('uploadTokens.made', { at: 'Dec 22, 2026, 9:12 AM' })} · ${t('uploadTokens.neverUsed')}`]} acts={<ButtonShape>{t('uploadTokens.revoke')}</ButtonShape>} />}>{list.length > 0 && <ul className="ds-rows">
          {list.map((token) => (
            <AskRow key={token.id} action={t('uploadTokens.revoke')} name={token.name} question={t('uploadTokens.revokeConfirm', { name: token.name })} keep={t('settings.keepToken')} busy={revoke.isPending} onDo={() => revoke.mutate(token.id)}>
              <div>
                <p className="ds-name">{token.name} <code>…{token.hint}</code></p>
                <p className="ds-meta ds-any">
                  {t('uploadTokens.made', { at: dateTime(token.created_at) })}
                  {' · '}
                  {token.last_used_at
                    ? t('uploadTokens.lastUsed', { at: dateTime(token.last_used_at), machine: token.last_machine || t('uploadTokens.unknownMachine') })
                    : t('uploadTokens.neverUsed')}
                </p>
              </div>
            </AskRow>
          ))}
        </ul>}
        {tokens.isSuccess && list.length === 0 && !made && <p className="ds-soft">{t('uploadTokens.empty')}</p>}</Read>
        <ErrorText error={tokens.error ?? create.error ?? revoke.error} />
      </div>
    </Section>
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
    <ShownOnce key={token.id} title={t('uploadTokens.new', { name: token.name })} note={t('uploadTokens.once')} onDone={onDone}>
      <CopyCommand text={token.token} onCopy={copiedCommand('upload_token')} />
      <h5 className="ds-h3">{t('uploadTokens.claudeTitle')}</h5>
      <ol className="ds-steps">
        <li><div className="ds-stack ds-stack-s">
          <p>{t('uploadTokens.claudeSecret')}</p>
          <dl className="ds-dl">
            <dt>{t('uploadTokens.host')}</dt><dd><code>{uploadTokenHost(origin)}</code></dd>
            <dt>{t('uploadTokens.header')}</dt><dd><code>{UPLOAD_TOKEN_HEADER}</code></dd>
            <dt>{t('uploadTokens.prefix')}</dt><dd>{t('uploadTokens.noPrefix')}</dd>
            <dt>{t('uploadTokens.value')}</dt><dd>{t('uploadTokens.theTokenAbove')}</dd>
          </dl>
        </div></li>
        <li><div className="ds-stack ds-stack-s">
          <p>{t('uploadTokens.claudeScript')}</p>
          {repositories.length > 1 && (
            <Field label={t('uploadTokens.repository')}>{(control) => <Select {...control} value={picked} onChange={(e) => setPicked(Number(e.target.value))}>
              {repositories.map((r, index) => <option key={`${r.owner_username}/${r.slug}`} value={index}>{r.owner_username}/{r.slug}</option>)}
            </Select>}</Field>
          )}
          <CopyCommand text={script} onCopy={copiedCommand('upload_script')} />
          <p className="ds-meta">{t('uploadTokens.claudeFolder')}</p>
        </div></li>
      </ol>
      <h5 className="ds-h3">{t('uploadTokens.otherTitle')}</h5>
      <p className="ds-small">{t('uploadTokens.otherBody', { env: UPLOAD_TOKEN_ENV })}</p>
      <CopyCommand text={`${UPLOAD_TOKEN_ENV}=${token.token}`} onCopy={copiedCommand('upload_token_env')} />
    </ShownOnce>
  );
}
