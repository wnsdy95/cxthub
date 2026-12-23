// About mirrors GitHub's repository About panel as a view of the sessions tab. It shows
// description, website, and topics, with an edit modal. TeamSettings and SecretsPanel (its own file)
// are independent sections below it, each with its own settings modal.
import { useEffect, useState, type FormEvent } from 'react';
import type { Repo } from '../types';
import { useUpdateAbout, usePutSettings, useSettingsBundle } from '../hooks';
import { buildZip, b64ToBytes, saveBlob } from '../zip';
import { useT, Rich } from '../i18n';
import { Part, Said, Told, failed, type NameOf, type Outcome } from './AboutParts';
import { Failure } from './Failure';
import { Field, FileButton } from './Form';
import { Sheet } from './Sheet';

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
