// About mirrors GitHub's repository About panel as a view of the sessions tab. It shows
// description, website, and topics, with an edit modal. TeamSettings and SecretsPanel
// are independent sections below it, each with its own settings modal.
import { useEffect, useState, type FormEvent, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import type { Repo } from '../types';
import { useUpdateAbout, usePutSettings, useSettingsBundle, useSecretsEnvelope } from '../hooks';
import { ApiError, api } from '../api';
import { encryptSecrets, decryptSecrets, fingerprint } from '../secretscrypto';
import { generatePassphrase, passphraseError } from '../passphrase';
import { buildZip, b64ToBytes, saveBlob } from '../zip';
import { useT, Rich } from '../i18n';
import { Failure } from './Failure';
import { Check, Field, FileButton, type FieldControl } from './Form';
import { Sheet } from './Sheet';
import { trackFailure, trackSuccess } from '../telemetry/events';

// Chromium File System Access API support for writing .cxtsecrets directly to a selected local folder.
declare global {
  interface Window {
    showDirectoryPicker?: (opts?: { mode?: 'read' | 'readwrite' }) => Promise<FileSystemDirectoryHandle>;
  }
}

/** One part of the details: its name, and at the right the button that opens the sheet that edits it. */
function Part({ title, badge, edit, onEdit, children }: { title: string; badge?: string; edit?: string | false; onEdit?: () => void; children: ReactNode }) {
  return (
    <section className="app-details-part" aria-label={title}>
      <div className="ds-row ds-row-end">
        <div className="ds-row"><h3 className="ds-h2">{title}</h3>{badge && <span className="ds-b ds-b-ok">{badge}</span>}</div>
        {edit && <button type="button" className="ds-btn ds-btn-s" onClick={onEdit}>{edit}</button>}
      </div>
      {children}
    </section>
  );
}

/** What came of something the person did here: a success in words, or what was wrong. */
type Outcome = { ok: boolean; text: string; error?: unknown };
function Said({ outcome }: { outcome: Outcome | null }) {
  if (!outcome) return null;
  if (outcome.error) return <Failure message={outcome.text || undefined} error={outcome.error} />;
  return <p className={outcome.ok ? 'ds-small' : 'ds-err'} role={outcome.ok ? 'status' : 'alert'}>{outcome.text}</p>;
}
/** A mistake this page found itself, already in the reader's words. */
class Told extends Error {}
const failed = (error: unknown): Outcome => (error instanceof Told ? { ok: false, text: error.message } : { ok: false, text: '', error });

function normalizeWebsiteInput(raw: string): string | null {
  const value = raw.trim();
  if (!value) return '';
  if (value.length > 2048 || /[\u0000-\u0020\u007f\\]/.test(value)) return null;
  const withScheme = value.includes('://') ? value : `https://${value}`;
  try {
    const url = new URL(withScheme);
    if (url.protocol === 'http:' || url.protocol === 'https:') {
      if (!url.hostname || url.username || url.password) return null;
      const normalized = url.pathname === '/' && !url.search && !url.hash ? url.origin : url.href;
      return normalized.length <= 2048 ? normalized : null;
    }
  } catch {
    return null;
  }
  return null;
}

function displayWebsite(raw: string): { href: string; label: string } | null {
  const href = normalizeWebsiteInput(raw);
  if (!href) return null;
  const label = href.replace(/^https?:\/\//, '');
  return { href, label };
}

// Convert a folder upload into bundle files. The top-level folder must match
// kind (claude|agents|codex); remove that segment to produce each relative path.
async function readFolder(
  files: FileList,
  kind: string,
  t: ReturnType<typeof useT>,
): Promise<{ path: string; content_b64: string }[]> {
  const out: { path: string; content_b64: string }[] = [];
  for (const f of Array.from(files)) {
    const rel = (f as File & { webkitRelativePath?: string }).webkitRelativePath || f.name;
    const segs = rel.split('/');
    if (segs[0] !== kind) {
      throw new Told(t('about.folderNameErr', { kind, got: segs[0] }));
    }
    const path = segs.slice(1).join('/');
    if (!path || path.startsWith('.git/')) continue;
    const b64 = await new Promise<string>((res, rej) => {
      const r = new FileReader();
      r.onload = () => res(String(r.result).split(',')[1] ?? '');
      r.onerror = rej;
      r.readAsDataURL(f);
    });
    out.push({ path, content_b64: b64 });
  }
  if (out.length === 0) throw new Told(t('about.noFiles'));
  return out;
}

export function About({ repo, canEdit }: { repo: Repo; canEdit: boolean }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const [desc, setDesc] = useState(repo.description ?? '');
  const [website, setWebsite] = useState(repo.website ?? '');
  const [topics, setTopics] = useState((repo.topics ?? []).join(' '));
  const [websiteErr, setWebsiteErr] = useState('');
  const save = useUpdateAbout();

  useEffect(() => {
    setDesc(repo.description ?? '');
    setWebsite(repo.website ?? '');
    setTopics((repo.topics ?? []).join(' '));
  }, [repo.id, repo.description, repo.website, repo.topics]);

  function submit(e: FormEvent) {
    e.preventDefault();
    const normalizedWebsite = normalizeWebsiteInput(website);
    if (normalizedWebsite === null) {
      setWebsiteErr(t('about.urlInvalid'));
      return;
    }
    setWebsiteErr('');
    save.mutate(
      {
        repoId: repo.id,
        description: desc,
        website: normalizedWebsite,
        topics: topics.split(/\s+/).filter(Boolean),
      },
      { onSuccess: () => setOpen(false) },
    );
  }

  const empty = !repo.description && !repo.website && !(repo.topics ?? []).length;
  const websiteDisplay = repo.website ? displayWebsite(repo.website) : null;

  return (
    <Part title={t('about.label')} edit={canEdit && t('about.editDetails')} onEdit={() => { save.reset(); setOpen(true); }}>
      {empty ? <p className="ds-soft">{t('about.empty')}</p> : <>
        {repo.description && <p className="ds-read ds-any">{repo.description}</p>}
        {repo.website && (websiteDisplay
          ? <p><a className="ds-any" href={websiteDisplay.href} target="_blank" rel="noopener noreferrer">{websiteDisplay.label}</a></p>
          : <p className="ds-any">{repo.website}</p>)}
        {(repo.topics ?? []).length > 0 && <p className="ds-row">{(repo.topics ?? []).map((topic) => <span key={topic} className="ds-tag">{topic}</span>)}</p>}
      </>}
      {open && (
        <Sheet title={t('about.editDetails')} onClose={() => setOpen(false)}>
          <form onSubmit={submit} className="ds-form">
            <Field label={t('about.description')}>{(control) => <input {...control} className="ds-input" value={desc} onChange={(e) => setDesc(e.target.value)} placeholder={t('about.descPlaceholder')} />}</Field>
            <Field label={t('about.website')} error={websiteErr}>{(control) => (
              <input {...control} className="ds-input" value={website} placeholder={t('about.urlPlaceholder')} onChange={(e) => { setWebsite(e.target.value); if (websiteErr) setWebsiteErr(''); }} />
            )}</Field>
            <Field label={t('about.topics')} hint={t('about.topicsHint')}>{(control) => <input {...control} className="ds-input" value={topics} onChange={(e) => setTopics(e.target.value)} placeholder="context ai team" />}</Field>
            {save.error && <Failure error={save.error} />}
            <div className="ds-row">
              <button type="submit" className="ds-btn ds-btn-1 ds-btn-l" disabled={save.isPending} aria-busy={save.isPending || undefined}>{save.isPending ? t('common.saving') : t('about.saveChanges')}</button>
              <button type="button" className="ds-btn ds-btn-l" onClick={() => setOpen(false)}>{t('common.cancel')}</button>
            </div>
          </form>
        </Sheet>
      )}
    </Part>
  );
}

// TeamSettings manages shared .claude/.agents/.codex defaults in the side menu.
// Pullers can view status and download. Public repositories keep the management
// affordance visible, but deny it before mounting the dialog when canWrite is false.
/** Names an account by the member list, for who uploaded something; an account that is not listed is "a member". */
export type NameOf = (account: string) => string;

export function TeamSettings({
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
  const [open, setOpen] = useState(false);
  const [denied, setDenied] = useState(false);
  return (
    <Part title={t('about.teamSettings')} edit={(canWrite || showLockedControl) && t('about.uploadTeamSettings')} onEdit={() => { setDenied(!canWrite); setOpen(canWrite); }}>
      <p className="ds-small ds-read"><Rich>{t('about.teamDefaultsHint')}</Rich></p>
      <ul className="ds-rows">{KINDS.map((kind) => <SettingsRow key={kind} repoId={repoId} kind={kind} nameOf={nameOf} />)}</ul>
      {denied && <p className="ds-err" role="alert">{t('about.teamSettingsAccessDenied')}</p>}
      {open && (
        <Sheet title={t('about.uploadTeamSettings')} onClose={() => setOpen(false)}>
          <p className="ds-read"><Rich>{t('about.teamGuideIntro')}</Rich></p>
          <ul className="ds-bullets ds-small ds-read">
            {(['about.teamGuide1', 'about.teamGuide2', 'about.teamGuide3', 'about.teamGuide4'] as const).map((key) => <li key={key}><Rich>{t(key)}</Rich></li>)}
          </ul>
          <ul className="ds-rows">{KINDS.map((kind) => <SettingsSlot key={kind} repoId={repoId} kind={kind} nameOf={nameOf} />)}</ul>
          <button type="button" className="ds-btn ds-btn-1" onClick={() => setOpen(false)}>{t('common.close')}</button>
        </Sheet>
      )}
    </Part>
  );
}

const KINDS = ['claude', 'agents', 'codex'] as const;
type Kind = (typeof KINDS)[number];

/** A folder's name, how many files it holds and who uploaded them. */
function FolderState({ kind, bundle, nameOf }: { kind: Kind; bundle: ReturnType<typeof useSettingsBundle>['data']; nameOf: NameOf }) {
  const t = useT();
  return (
    <div>
      <p className="ds-mono">.{kind}/</p>
      <p className="ds-meta">{bundle ? `${t('about.filesN', { count: bundle.files.length })}${bundle.updated_by ? ` \u00b7 ${t('about.byName', { name: nameOf(bundle.updated_by) })}` : ''}` : t('common.unset')}</p>
    </div>
  );
}

/** One shared folder in the details, with its download. */
function SettingsRow({ repoId, kind, nameOf }: { repoId: string; kind: Kind; nameOf: NameOf }) {
  const t = useT();
  const bundle = useSettingsBundle(repoId, kind, true).data;
  function download() {
    if (!bundle) return;
    saveBlob(buildZip(bundle.files.map((f) => ({ path: `${kind}/${f.path}`, bytes: b64ToBytes(f.content_b64) }))), `${kind}-settings.zip`);
  }
  return (
    <li>
      <FolderState kind={kind} bundle={bundle} nameOf={nameOf} />
      {bundle && <div className="ds-acts"><button type="button" className="ds-btn ds-btn-s" onClick={download}>{t('about.download')}<span className="ds-vh"> .{kind}</span></button></div>}
    </li>
  );
}

/** The same folder in the sheet, where it can be replaced. */
function SettingsSlot({ repoId, kind, nameOf }: { repoId: string; kind: Kind; nameOf: NameOf }) {
  const t = useT();
  const put = usePutSettings();
  const bundle = useSettingsBundle(repoId, kind, true).data;
  const [outcome, setOutcome] = useState<Outcome | null>(null);

  async function onFolder(files: FileList | null) {
    if (!files || files.length === 0) return;
    setOutcome(null);
    try {
      put.mutate({ repoId, kind, files: await readFolder(files, kind, t) }, {
        onSuccess: (result) => setOutcome({ ok: true, text: t('about.uploaded', { count: result.files }) }),
        onError: (error) => setOutcome(failed(error)),
      });
    } catch (error) {
      setOutcome(failed(error));
    }
  }
  // The attribute that picks a folder is not in React's types.
  const folder = { webkitdirectory: '' } as object;
  return (
    <li>
      <FolderState kind={kind} bundle={bundle} nameOf={nameOf} />
      <div className="ds-acts">
        <FileButton {...folder} multiple disabled={put.isPending} aria-label={`${bundle ? t('about.replace') : t('about.pickFolder')} .${kind}`} onChange={(event) => void onFolder(event.target.files)}>
          {put.isPending ? t('about.uploading') : bundle ? t('about.replace') : t('about.pickFolder')}
        </FileButton>
      </div>
      {outcome && <div className="ds-full"><Said outcome={outcome} /></div>}
    </li>
  );
}

// SecretsPanel shares .cxtsecrets through end-to-end encryption. The rail shows only
// status and encrypted save/load actions; secret input, passphrase, and details stay in
// the settings modal. Plaintext, passphrases, and keys never leave the browser. Only a
// PBKDF2 (600k) + AES-256-GCM envelope reaches the server, and teammates decrypt it with
// `cxt secrets pull -p <pw>`.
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
      const changed = x instanceof ApiError && x.code === 'secrets_conflict';
      if (changed) setConflict(true);
      setMsg(changed ? { ok: false, text: t('secrets.editConflict') } : failed(x));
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
      const changed = x instanceof ApiError && x.code === 'secrets_conflict';
      if (changed) setConflict(true);
      setMsg(changed ? { ok: false, text: t('secrets.editConflict') } : failed(x));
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
      done(t('about.decrypted') + (env.updated_at ? ` (${env.updated_at.slice(0, 10)})` : ''));
    } catch (x) {
      const changed = x instanceof ApiError && x.code === 'secrets_conflict';
      if (changed) setConflict(true);
      setMsg(changed ? { ok: false, text: t('secrets.editConflict') } : failed(x));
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
      const changed = x instanceof ApiError && x.code === 'secrets_conflict';
      if (changed) setConflict(true);
      setMsg(changed ? { ok: false, text: t('secrets.editConflict') } : failed(x));
    } finally {
      setBusy(false);
    }
  }

  const status = envelope.data
    ? [t('about.configured'), envelope.data.fingerprint && t('about.fingerprint', { id: envelope.data.fingerprint }), envelope.data.updated_at?.slice(0, 10), envelope.data.updated_by && t('about.byName', { name: nameOf(envelope.data.updated_by) })].filter(Boolean).join(' \u00b7 ')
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
