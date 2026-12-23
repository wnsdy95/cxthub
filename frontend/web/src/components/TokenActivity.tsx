// The token activity section of a personal profile: output tokens per local day of
// the viewer, as an ActivityHeatmap. It stays out of the way when there is nothing
// to show: for a server that has no such endpoint yet (404), and for a visitor when
// the person has no activity or shows it to nobody else.
import { useId, useMemo, useState } from 'react';
import { queryOptions, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { ApiError, api } from '../api';
import { dateOf, dayNumber, HEATMAP_VIEWS, type HeatmapView } from '../activityHeatmap';
import { meQuery, useMe } from '../hooks';
import { Rich, useLocale, useT } from '../i18n';
import { accountPath } from '../route';
import type { User } from '../types';
import { ActivityHeatmap, heatmapFormats } from './ActivityHeatmap';
import { AppLink } from './AppLink';
import { Line, Read } from './Skeleton';

/** A year of days: the calendar's 53 columns hold exactly this range, so "in the last year" is what it sums. */
export const TOKEN_ACTIVITY_DAYS = 365;
const VIEW_KEY = 'cxt.heatmapView';

/** The browser's IANA zone, so the server counts the viewer's own days; UTC when unknown. */
export function browserTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  } catch {
    return 'UTC';
  }
}

/** The answer depends on who asks, so the viewer is part of the key; under 'publicUser' so profile edits refresh it. */
export function tokenActivityKey(username: string, tz: string, viewer: string | undefined) {
  return ['publicUser', username, 'tokenActivity', tz, viewer ?? 'anonymous'] as const;
}

/**
 * The section's query once the account is known. A request sent while it loads
 * carries the viewer's cookie, and its answer would be kept under the anonymous
 * key: such a request is the early read's instead.
 */
export function tokenActivityQuery(username: string, tz: string, account: { isPending: boolean; data?: User | null }) {
  return queryOptions({
    queryKey: tokenActivityKey(username, tz, account.data?.id),
    queryFn: ({ signal }) => api.userTokenActivity(username, { tz, days: TOKEN_ACTIVITY_DAYS }, signal),
    enabled: !account.isPending,
    retry: false,
    staleTime: 5 * 60_000,
  });
}

/**
 * The read sent while the account still loads, so that the page need not wait for
 * /me before it asks. It leaves with the same cookie as /me did, and nothing on the
 * page can sign in or out before /me answers, so its answer is filed under the key
 * the section would have asked under once /me answered: the account /me names, or
 * anonymous when /me fails.
 */
export function earlyTokenActivityQuery(client: QueryClient, username: string, tz: string) {
  return queryOptions({
    // An object where the viewer stands, so no account ID can name this key.
    queryKey: ['publicUser', username, 'tokenActivity', tz, { early: true }] as const,
    queryFn: async ({ signal }) => {
      const [answer, viewer] = await Promise.all([api.userTokenActivity(username, { tz, days: TOKEN_ACTIVITY_DAYS }, signal), firstViewer(client)]);
      client.setQueryData(tokenActivityKey(username, tz, viewer), answer);
      return viewer ?? 'anonymous';
    },
    retry: false,
    staleTime: Infinity,
  });
}

/** Who /me first answers for: the account's ID, or undefined when it is refused. */
async function firstViewer(client: QueryClient): Promise<string | undefined> {
  const state = client.getQueryState<User | null>(meQuery.queryKey);
  if (state?.status === 'success') return state.data?.id;
  if (state?.status === 'error') return undefined;
  // In flight or not yet sent: this is the same request, not a second one.
  return client.fetchQuery(meQuery).then((me) => me?.id, () => undefined);
}

/**
 * What the page knows of the name it shows: a person's, still asked, or no person's
 * (an organization's, or no one's).
 */
export type NameHolder = 'person' | 'pending' | 'other';

/**
 * Whether the section's own query may ask: once the name is known to be a person's,
 * /me has answered and any early read has filed its answer. Nothing is asked while
 * the name is still asked: an organization's name and an unknown one would answer
 * 404, which the browser logs as an error on every organization page. A failed
 * early read does not stop the section's own read, so a passing failure still
 * leaves a person's page its read.
 */
export function sectionMayAsk(holder: NameHolder, accountPending: boolean, early: { isFetching: boolean; isError: boolean }): boolean {
  return holder === 'person' && !accountPending && !early.isFetching;
}

/**
 * The section's answer, asked as soon as the page knows the name: the profile asks it
 * alongside the name itself, before /me answers, and the section reads the same queries.
 */
export function useTokenActivity(username: string, holder: NameHolder = 'person') {
  const client = useQueryClient();
  const account = useMe();
  const tz = useMemo(browserTimeZone, []);
  const early = useQuery({ ...earlyTokenActivityQuery(client, username, tz), enabled: holder === 'person' && account.isPending });
  return useQuery({ ...tokenActivityQuery(username, tz, account), enabled: sectionMayAsk(holder, account.isPending, early) });
}

/** The day it is here, as a day number: the last day the server counts for this zone. */
const today = () => Math.floor((Date.now() - new Date().getTimezoneOffset() * 60_000) / 86_400_000);

function storedView(): HeatmapView {
  try {
    const saved = localStorage.getItem(VIEW_KEY);
    if (saved && (HEATMAP_VIEWS as readonly string[]).includes(saved)) return saved as HeatmapView;
  } catch {
    /* Storage blocked: start from the calendar. */
  }
  return 'calendar';
}

function storeView(view: HeatmapView) {
  try {
    localStorage.setItem(VIEW_KEY, view);
  } catch {
    /* Storage blocked: the choice lasts for this page only. */
  }
}

export function TokenActivity({ username, isSelf }: { username: string; isSelf: boolean }) {
  const t = useT();
  const locale = useLocale();
  const formats = useMemo(() => heatmapFormats(locale), [locale]);
  const me = useMe().data;
  const headingId = useId();
  const [view, setView] = useState(storedView);
  const query = useTokenActivity(username);
  const values = useMemo(() => (query.data?.days ?? []).map((day) => ({ date: day.date, value: day.tokens, estimated: day.estimated })), [query.data]);

  const heading = <h2 id={headingId}>{t('profile.tokens.heading')}</h2>;
  const ownNote = (
    <p className="ds-meta heatmap-note">
      {t(me?.show_token_activity === false ? 'profile.tokens.scopeHidden' : 'profile.tokens.scopeSelf')}{' '}
      <AppLink href={accountPath('account')}>{t('profile.tokens.settings')}</AppLink>
    </p>
  );

  if (query.isPending) {
    // Only the person's own page holds the place: a visitor may have nothing to see.
    if (!isSelf) return null;
    return (
      <section className="ds-stack ds-wide heatmap-section" aria-labelledby={headingId}>
        <div className="ds-hm">{heading}
        <Read pending shape={<ActivityHeatmap days={values} from={dateOf(today() - TOKEN_ACTIVITY_DAYS + 1)} to={dateOf(today())} view={view} label="" describeValue={() => ''}
          summary={<p className="heatmap-summary"><Line>{t('profile.tokens.summary', { count: 2, tokens: '34,800,000' })}</Line></p>} note={ownNote} />} /></div>
      </section>
    );
  }
  if (query.isError) {
    // A server without the endpoint answers 404: there is nothing to show yet.
    if (query.error instanceof ApiError && query.error.status === 404) return null;
    return (
      <section className="ds-stack heatmap-section" aria-labelledby={headingId}>
        {heading}
        <p className="heatmap-error">{t('profile.tokens.loadError')}</p>
        <button type="button" className="ds-btn" disabled={query.isFetching} onClick={() => void query.refetch()}>
          {t('profile.tokens.retry')}
        </button>
      </section>
    );
  }

  const data = query.data;
  // The server says whose view this is; the account may still be loading here.
  const self = data.view === 'uploader';
  if (!self && (data.hidden || data.total <= 0 || data.days.length === 0)) return null;

  const from = dayNumber(data.from);
  const to = dayNumber(data.to);
  const describeValue = (value: number) =>
    value > 0 ? t('profile.tokens.value', { count: value, tokens: formats.number(value) }) : t('profile.tokens.none');
  const summary = t(to - from + 1 === TOKEN_ACTIVITY_DAYS ? 'profile.tokens.summary' : 'profile.tokens.summaryRange', {
    count: data.total,
    tokens: formats.number(data.total),
    from: formats.mediumDate(from),
    to: formats.mediumDate(to),
  });
  const note = self ? ownNote : (
    <p className="ds-meta heatmap-note">{t('profile.tokens.scopeOther')}</p>
  );

  return (
    <section className="ds-stack ds-wide heatmap-section" aria-labelledby={headingId}>
      <ActivityHeatmap
        days={values}
        from={data.from}
        to={data.to}
        view={view}
        onViewChange={(next) => {
          setView(next);
          storeView(next);
        }}
        label={t('profile.tokens.gridLabel', { from: formats.mediumDate(from), to: formats.mediumDate(to) })}
        describeValue={describeValue}
        title={heading}
        summary={<p className="heatmap-summary">{summary}</p>}
        note={note}
      />
      {self && data.total <= 0 && (
        <p className="ds-small ds-read heatmap-hint">
          <Rich>{t('profile.tokens.emptySelf')}</Rich>
        </p>
      )}
    </section>
  );
}
