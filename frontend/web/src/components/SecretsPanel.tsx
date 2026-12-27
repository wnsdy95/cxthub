// SecretsPanel shares .cxtsecrets through end-to-end encryption. The rail shows only
// status and encrypted save/load actions; secret input, passphrase, and details stay in
// the settings modal. Plaintext, passphrases, and keys never leave the browser. Only a
// PBKDF2 (600k) + AES-256-GCM envelope reaches the server, and teammates decrypt it with
// `cxt secrets pull -p <pw>`.
import { useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useSecretsEnvelope } from '../hooks';
import { ApiError, api } from '../api';
import { encryptSecrets, decryptSecrets, fingerprint } from '../secretscrypto';
import { generatePassphrase, passphraseError } from '../passphrase';
import { saveBlob } from '../zip';
import { useT, Rich } from '../i18n';
import { useDateFormat } from './SpaceParts';
import { Part, Said, Told, failed, type NameOf, type Outcome } from './AboutParts';
import { Check, Field, type FieldControl } from './Form';
import { Sheet } from './Sheet';
import { trackFailure, trackSuccess } from '../telemetry/events';

// Chromium File System Access API support for writing .cxtsecrets directly to a selected local folder.
declare global {
  interface Window {
    showDirectoryPicker?: (opts?: { mode?: 'read' | 'readwrite' }) => Promise<FileSystemDirectoryHandle>;
  }
}

export function SecretsPanel({
  repoId,
  canWrite,
  showLockedControl = false,
  nameOf,
}: {
  repoId: string;
  canWrite: boolean;
  showLockedControl?: boolean;
  nameOf: NameOf;
}) {
  const t = useT();
  const { date } = useDateFormat();
  const [open, setOpen] = useState(false);
  const [lines, setLines] = useState('');
  const [pass, setPass] = useState('');
  const [newPass, setNewPass] = useState('');
  const [showPass, setShowPass] = useState(false);
  const [rotate, setRotate] = useState(false);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<Outcome | null>(null);
  const wrong = (text: string) => setMsg({ ok: false, text });
  const done = (text: string) => setMsg({ ok: true, text });
  const [baseline, setBaseline] = useState<{ repo: string; revision: string; fingerprint?: string } | null>(null);
  const [previousDrafts, setPreviousDrafts] = useState<string[]>([]);
  const [conflict, setConflict] = useState(false);
  useEffect(() => { setBaseline(null); setLines(''); setPreviousDrafts([]); setPass(''); setNewPass(''); setOpen(false); setConflict(false); }, [repoId]);
  /** What failed. Another person's change meanwhile is said as that, and holds back saving until it is loaded. */
  const refused = (error: unknown) => {
    const changed = error instanceof ApiError && error.code === 'secrets_conflict';
    if (changed) setConflict(true);
    setMsg(changed ? { ok: false, text: t('secrets.editConflict') } : failed(error));
  };
  const envelope = useSecretsEnvelope(repoId);
  const qc = useQueryClient();

  async function openEditor() {
    setOpen(true);
    setMsg(null);
    if (baseline?.repo === repoId) return; // Keep the original baseline when reopening a draft.
    setBusy(true);
    try {
      const env = await api.getSecrets(repoId);
      if (env && !env.revision) throw new Told(t('secrets.revisionRequired'));
      setBaseline({ repo: repoId, revision: env?.revision ?? 'absent', fingerprint: env?.fingerprint });
    } catch (x) { setMsg(failed(x)); }
    finally { setBusy(false); }
  }

  async function requireEnvelope() {
    const env = await api.getSecrets(repoId);
    if (!env) throw new Told(t('secrets.notConfigured'));
    return env;
  }

  async function save() {
    if (!pass || !lines.trim()) {
      setOpen(true);
      wrong(!pass ? t('about.needPass') : t('about.needSecrets'));
      return;
    }
    const pe = passphraseError(pass); // Enforce 4+ word passphrase, 12+ characters
    if (pe) {
      setOpen(true);
      wrong(t(pe));
      return;
    }
    setBusy(true);
    setMsg(null);
    try {
      // Team passphrase consistency: If a fingerprint already exists, the input passphrase's fingerprint must match to proceed (mismatched replaces the tab). The server also re-verifies with 409.
      if (!baseline || baseline.repo !== repoId) throw new Told(t('secrets.revisionRequired'));
      const existing = baseline.fingerprint;
      if (existing && (await fingerprint(pass, repoId)) !== existing) {
        wrong(t('secrets.mismatch', { id: existing }));
        return;
      }
      const env = await encryptSecrets(pass, lines.endsWith('\n') ? lines : lines + '\n', repoId);
      const result = await api.putSecrets(repoId, env, baseline.revision);
      setBaseline({ repo: repoId, revision: result.revision, fingerprint: env.fingerprint });
      setConflict(false);
      qc.invalidateQueries({ queryKey: ['secrets', repoId] });
      done(t('about.encryptedSaved'));
      setLines('');
      trackSuccess('repository_setting_changed', { setting: 'secrets' });
    } catch (x) {
      trackFailure('repository_setting_changed', { setting: 'secrets' }, x);
      refused(x);
    } finally {
      setBusy(false);
    }
  }

  // Re-encrypt exactly the revision just decrypted. Same-key concurrent edits conflict too.
  async function rotateSecrets() {
    if (!pass) {
      wrong(t('about.needPassDecrypt'));
      return;
    }
    const pe = passphraseError(newPass); // enforces new passphrase format
    if (pe) {
      wrong(t(pe));
      return;
    }
    setBusy(true);
    setMsg(null);
    try {
      const cur = await requireEnvelope();
      const plain = await decryptSecrets(pass, cur, repoId, t); // decrypts with current passphrase (throws if incorrect)
      const env = await encryptSecrets(newPass, plain, repoId); // re-encrypts with new passphrase
      if (!cur.revision) throw new Told(t('secrets.revisionRequired'));
      await api.putSecrets(repoId, env, cur.revision, true, cur.fingerprint ?? '');
      // Retain an open content draft and its old revision: rotation must not bless stale edits.
      qc.invalidateQueries({ queryKey: ['secrets', repoId] });
      done(t('secrets.rotated'));
      setPass('');
      setNewPass('');
      setRotate(false);
    } catch (x) {
      refused(x);
    } finally {
      setBusy(false);
    }
  }

  async function load() {
    if (!pass) {
      setOpen(true);
      wrong(t('about.needPassDecrypt'));
      return;
    }
    setBusy(true);
    setMsg(null);
    try {
      const env = await requireEnvelope();
      if (!env.revision) throw new Told(t('secrets.revisionRequired'));
      const latest = await decryptSecrets(pass, env, repoId, t);
      if (lines && lines !== latest) setPreviousDrafts(drafts => drafts.includes(lines) ? drafts : [...drafts, lines]);
      setLines(latest);
      setBaseline({ repo: repoId, revision: env.revision, fingerprint: env.fingerprint });
      setConflict(false);
      setOpen(true); // decryption result confirmed and editable in modal
      done(t('about.decrypted') + (env.updated_at ? ` (${date(env.updated_at)})` : ''));
    } catch (x) {
      refused(x);
    } finally {
      setBusy(false);
    }
  }

  // Local storage — decrypts server envelope in browser and writes directly to the user-selected local connection folder (repo root) as .cxtsecrets. End-to-end: plaintext does not leave the browser network.
  // Browsers without File System Access API fallback to file download.
  async function saveLocal() {
    if (!pass) {
      setOpen(true);
      wrong(t('about.needPassDecrypt'));
      return;
    }
    setBusy(true);
    setMsg(null);
    try {
      const env = await requireEnvelope();
      const text = await decryptSecrets(pass, env, repoId, t);
      if (window.showDirectoryPicker) {
        const dir = await window.showDirectoryPicker({ mode: 'readwrite' });
        let warn = '';
        try {
          await dir.getDirectoryHandle('.git');
        } catch {
          warn = t('about.noGitWarn');
        }
        const fh = await dir.getFileHandle('.cxtsecrets', { create: true });
        const w = await fh.createWritable();
        await w.write(text);
        await w.close();
        done(t('about.savedTo', { dir: dir.name }) + warn);
      } else {
        saveBlob(new Blob([text], { type: 'text/plain' }), 'cxtsecrets');
        done(t('about.noFsApi'));
      }
    } catch (x) {
      if (x instanceof DOMException && x.name === 'AbortError') return; // Folder selection canceled
      refused(x);
    } finally {
      setBusy(false);
    }
  }

  const status = envelope.data
    ? [t('about.configured'), envelope.data.fingerprint && t('about.fingerprint', { id: envelope.data.fingerprint }), date(envelope.data.updated_at), envelope.data.updated_by && t('about.byName', { name: nameOf(envelope.data.updated_by) })].filter(Boolean).join(' \u00b7 ')
    : t('common.unset');
  /** A passphrase field: Show and Hide, and for whoever may write, one made up. */
  const passphrase = (label: string, value: string, set: (value: string) => void, generate: boolean) => (
    <Field label={label}>{(control: FieldControl) => (
      <div className="ds-with-btn">
        <input {...control} className="ds-input" type={showPass ? 'text' : 'password'} value={value} onChange={(e) => set(e.target.value)} autoComplete="new-password" spellCheck={false} />
        <button type="button" className="ds-btn" aria-pressed={showPass} aria-controls={control.id} aria-label={t('secrets.togglePass')} onClick={() => setShowPass((shown) => !shown)}>{showPass ? t('common.hide') : t('common.show')}</button>
        {generate && <button type="button" className="ds-btn" aria-label={t('secrets.generateAria')} onClick={() => { set(generatePassphrase()); setShowPass(true); }}>{t('secrets.generate')}</button>}
      </div>
    )}</Field>
  );

  return (
    <Part title=".cxtsecrets" badge={t('about.e2e')} edit={(canWrite || showLockedControl) && t('about.secretsSettings')}
      onEdit={() => { if (canWrite) void openEditor(); else wrong(t('about.secretsSettingsAccessDenied')); }}>
      <p>{status}</p>
      {/* What is listed here can be written to a clone only once something is set; until then the part says what it is for. */}
      {envelope.data ? (
        <p><button type="button" className="ds-btn ds-btn-s" onClick={saveLocal} disabled={busy} aria-busy={busy || undefined}>{t('about.saveLocal')}</button></p>
      ) : <>
        <p className="ds-small ds-read">{t('about.secretsUnsetHint')}</p>
        {canWrite && <p><button type="button" className="ds-btn ds-btn-s" onClick={() => void openEditor()}>{t('about.secretsSetUp')}</button></p>}
      </>}
      {!open && <Said outcome={msg} />}

      {open && (
        <Sheet title={t('about.secretsSettings')} onClose={() => setOpen(false)}>
          <p className="ds-read"><Rich>{t('about.secretsGuideIntro')}</Rich></p>
          {!rotate && (
            <Field label={t('secrets.editorLabel')}>{(control) => (
              <textarea {...control} className="ds-input ds-mono" rows={5} placeholder={'sk-\u2026\nAKIA\u2026'} disabled={busy || !baseline} value={lines} onChange={(e) => setLines(e.target.value)} spellCheck={false} />
            )}</Field>
          )}
          {previousDrafts.length > 0 && <details open><summary>{t('secrets.previousDraft')}</summary>
            <div className="ds-stack ds-stack-s ds-wide">
              {previousDrafts.map((draft, index) => <textarea key={index} readOnly className="ds-input ds-mono" aria-label={`${t('secrets.previousDraft')} ${index + 1}`} value={draft} />)}
              <p><button type="button" className="ds-btn ds-btn-s" onClick={() => setPreviousDrafts([])}>{t('secrets.clearDraft')}</button></p>
            </div>
          </details>}
          {passphrase(rotate ? t('secrets.curPassPlaceholder') : t('about.passPlaceholder'), pass, setPass, canWrite && !rotate)}
          {rotate && passphrase(t('secrets.newPassPlaceholder'), newPass, setNewPass, canWrite)}
          {canWrite && envelope.data?.fingerprint && (
            <Check label={t('secrets.rotateLabel')} hint={t('secrets.rotateHint')} checked={rotate} onChange={(e) => { setRotate(e.target.checked); if (!e.target.checked) setNewPass(''); }} />
          )}
          <Said outcome={msg} />
          <div className="ds-row">
            {canWrite && (rotate
              ? <button type="button" className="ds-btn ds-btn-1" onClick={rotateSecrets} disabled={busy} aria-busy={busy || undefined}>{t('secrets.rotateAction')}</button>
              : <button type="button" className="ds-btn ds-btn-1" onClick={save} disabled={busy || !baseline || conflict} aria-busy={busy || undefined}>{t('about.encryptSave')}</button>)}
            {!rotate && <button type="button" className="ds-btn" onClick={load} disabled={busy}>{conflict ? t('secrets.loadCompare') : t('about.load')}</button>}
            {!rotate && <button type="button" className="ds-btn" onClick={saveLocal} disabled={busy}>{t('about.saveLocal')}</button>}
            <button type="button" className="ds-btn" onClick={() => setOpen(false)}>{t('common.close')}</button>
          </div>
          <details><summary>{t('about.secretsHow')}</summary>
            <ul className="ds-bullets ds-small ds-read">
              {(['about.secretsGuide1', 'about.secretsGuide2', 'about.secretsGuide3', 'about.secretsGuide4'] as const).map((key) => <li key={key}><Rich>{t(key)}</Rich></li>)}
            </ul>
          </details>
        </Sheet>
      )}
    </Part>
  );
}
