// The side menu of the sessions tab: every list of the repository's sessions, its worktrees, branches and pull
// requests, and what the repository is about.
import type { CSSProperties, ReactNode } from 'react';
import type { AnchoredSelection } from '../route';
import type { AnchoredIndex } from '../anchoredSessions';
import { laneColor } from '../anchoredGraphStyle';
import { computerText } from '../computerName';
import { copiedSetup } from '../telemetry/events';
import { useT } from '../i18n';
import type { AnchoredReading } from './AnchoredParts';
import { AppLink } from './AppLink';
import { CopyButton } from './CopyCommand';
import { Count, Line, Read } from './Skeleton';

type AnchoredHref = (selection?: AnchoredSelection) => string;

export function AnchoredMenu({ index, shown, href, member, waiting, countSessions, reading, lanes, setupAddress, details }: {
  index: AnchoredIndex; shown?: AnchoredSelection; href: AnchoredHref; member: boolean;
  /** How many pushes wait for a session; not given while that is not known. */
  waiting?: number;
  /** False while the sessions could not be read: a count would then say there are none. */
  countSessions: boolean;
  /** What is still being read. No list is said to be empty before all that fills it was read. */
  reading: AnchoredReading;
  /** The lane of each branch's newest commit in the graph, by the commit. */
  lanes: Map<string, number>;
  setupAddress?: string;
  /** Whether the repository has a page of details to open. */
  details: boolean;
}) {
  const t = useT();
  const machines = new Set(index.worktrees.map(worktree => worktree.machine)).size;
  const count = (of: number) => (countSessions ? <Count of={of} /> : reading.sessions && <Count of={undefined} />);
  /** The names of a list that is still read; its room stays, since more stands under it. */
  const names = (pending: boolean, likely: string[], swatch: boolean, list: ReactNode) => (
    <Read page keep pending={pending} className="" shape={<ul>{likely.map(name => (
      <li key={name}><span className="app-side-item">{swatch && <span className="app-side-swatch ds-sk-box ds-sk-full" />}<span className="app-side-name"><Line>{name}</Line></span></span></li>
    ))}</ul>}>{list}</Read>
  );
  const item = (selection: AnchoredSelection, on: boolean, children: ReactNode, more?: { title?: string; nav?: string }) => (
    <AppLink className="app-side-item" href={href(selection)} aria-current={on ? 'page' : undefined} title={more?.title} data-nav={more?.nav}>{children}</AppLink>
  );
  return (
    <>
      <section>
        <ul>
          <li>{item({ kind: 'all' }, shown?.kind === 'all', <><span className="app-side-name">{t('anchored.allSessions')}</span>{count(index.roots.length)}</>)}</li>
          {member && (
            <li>
              {/* Only what the caller can open counts, a commit by a push and a part by a commit and a push: what is still being worked on, set aside or not yet stored as open by the server does not. */}
              {item({ kind: 'held' }, shown?.kind === 'held', <><span className="app-side-name">{t('anchored.held')} <span className="ds-meta">{t('anchored.heldOnlyYou')}</span></span>
                {count(index.held.counted)}</>)}
            </li>
          )}
          {/* The pushes without a session that still wait for a computer with cxt to report them; counted once they were read. */}
          <li>{item({ kind: 'waiting' }, shown?.kind === 'waiting', <><span className="app-side-name">{t('anchored.waitingTitle')}</span>
            {waiting === undefined ? reading.origins && <Count of={undefined} /> : <span className="ds-count"><span aria-hidden="true">{waiting}</span><span className="ds-vh">{t('anchored.waitingCount', { count: waiting })}</span></span>}</>, { nav: 'waiting' })}</li>
        </ul>
      </section>
      {member && (
        <section>
          <h2>{t('anchored.worktrees')}</h2>
          {names(index.worktrees.length === 0 && (reading.sessions || reading.worktrees), ['checkout-service', 'checkout-service-main'], false, <>
          {index.worktrees.length === 0 && countSessions && <p className="app-side-hint">{t('anchored.noWorktrees')}</p>}
          <ul>
            {index.worktrees.map(worktree => {
              const on = shown?.kind === 'worktree' && shown.name === worktree.name && (shown.machine ?? '') === worktree.machine;
              const machine = computerText(worktree.machine, undefined, t('anchored.aMember'), t);
              return (
                <li key={worktree.key}>
                  {item({ kind: 'worktree', name: worktree.name, ...(worktree.machine ? { machine: worktree.machine } : {}) }, on, (
                    <span className="app-side-name">
                      {worktree.name}
                      {/* The machine tells worktrees apart only when there is more than one. */}
                      {machines > 1 && machine && <span className="ds-meta"> {machine}</span>}
                      {worktree.removed && <span className="ds-meta"> {t('anchored.removedWorktree')}</span>}
                    </span>
                  ), { title: [worktree.name, machine].filter(Boolean).join(' · ') })}
                </li>
              );
            })}
          </ul></>)}
        </section>
      )}
      <section>
        <h2>{t('anchored.branches')}</h2>
        {names(index.branches.length === 0 && (reading.sessions || reading.remote || reading.lifetimes), ['main', 'retry-queue', 'retry-backoff'], true, <>
        {index.branches.length === 0 && countSessions && <p className="app-side-hint">{t('anchored.noBranches')}</p>}
        <ul>
          {index.branches.map(branch => {
            const lane = branch.head ? lanes.get(branch.head) : undefined;
            return (
              <li key={branch.name}>
                {item({ kind: 'branch', name: branch.name }, shown?.kind === 'branch' && shown.name === branch.name, (
                  <>
                    <span className="app-side-swatch" style={lane === undefined ? undefined : { '--c': laneColor(lane) } as CSSProperties} aria-hidden="true" />
                    <span className="app-side-name">
                      {branch.name}
                      {branch.earlier.length > 0 && <span className="ds-meta"> {t('anchored.earlierUses', { count: branch.earlier.length })}</span>}
                    </span>
                  </>
                ), { title: branch.name })}
              </li>
            );
          })}
        </ul></>)}
      </section>
      {index.pulls.length === 0 && reading.remote && (
        <section>
          <h2>{t('anchored.pulls')}</h2>
          <Read page pending className="" shape={<ul>{['Make retries safe', 'Back off between tries', 'Sign webhooks'].map(title => (
            <li key={title}><span className="app-side-item"><code><Line>#00</Line></code><span className="app-side-name"><Line>{title}</Line></span></span></li>
          ))}</ul>} />
        </section>
      )}
      {index.pulls.length > 0 && (
        <section>
          <h2>{t('anchored.pulls')}</h2>
          <ul>
            {index.pulls.map(pull => (
              <li key={pull.number}>
                {item({ kind: 'pull', number: pull.number }, shown?.kind === 'pull' && shown.number === pull.number, (
                  <><code>#{pull.number}</code><span className="app-side-name">{pull.title}</span><span className="ds-count">{t(`anchored.pullState_${pull.state}`)}</span></>
                ), { title: pull.title })}
              </li>
            ))}
          </ul>
        </section>
      )}
      <section>
        <ul>
          {index.archived.size > 0 && <li>{item({ kind: 'archived' }, shown?.kind === 'archived', <><span className="app-side-name">{t('anchored.archivedSessions')}</span><span className="ds-count">{index.archived.size}</span></>)}</li>}
          {details && <li>{item({ kind: 'details' }, shown?.kind === 'details', <span className="app-side-name">{t('repositorySidebar.title')}</span>)}</li>}
        </ul>
        {setupAddress && (
          <>
            <h2>{t('dashboard.setupAddress')}</h2>
            <p className="app-side-setup setup-address">
              <code>{setupAddress}</code>
              <CopyButton text={setupAddress} label={t('dashboard.setupAddress')} onCopy={copiedSetup('setup_address')} />
            </p>
          </>
        )}
      </section>
    </>
  );
}
