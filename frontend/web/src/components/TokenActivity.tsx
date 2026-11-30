// The token activity section of a personal profile: output tokens per local day of
// the viewer, as an ActivityHeatmap. It stays out of the way when there is nothing
// to show: for a server that has no such endpoint yet (404), and for a visitor when
// the person has no activity or shows it to nobody else.
import { useId, useMemo, useState } from 'react';
import { queryOptions, useQuery } from '@tanstack/react-query';
import { ApiError, api } from '../api';
import { dayNumber, HEATMAP_VIEWS, type HeatmapView } from '../activityHeatmap';
import { useMe } from '../hooks';
import { Rich, useLocale, useT } from '../i18n';
import { accountPath } from '../route';
import type { User } from '../types';
import { ActivityHeatmap, heatmapFormats } from './ActivityHeatmap';
import { AppLink } from './AppLink';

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
 * The section's query. It waits until the account is known: a request sent while
 * it loads carries the viewer's cookie, and its answer would be kept under the
 * anonymous key.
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
  const [locale] = useLocale();
  const formats = useMemo(() => heatmapFormats(locale), [locale]);
  const account = useMe();
  const me = account.data;
  const tz = useMemo(browserTimeZone, []);
  const headingId = useId();
  const [view, setView] = useState(storedView);
  const query = useQuery(tokenActivityQuery(username, tz, account));
  const values = useMemo(() => (query.data?.days ?? []).map((day) => ({ date: day.date, value: day.tokens, estimated: day.estimated })), [query.data]);

  const heading = <h2 id={headingId} className="profile-section">{t('profile.tokens.heading')}</h2>;

  if (query.isPending) {
    // Only the person's own page holds the place: a visitor may have nothing to see.
    if (!isSelf) return null;
    return (
      <section className="profile-section-block heatmap-section" aria-labelledby={headingId} aria-busy="true">
        <div className="heatmap-head">{heading}</div>
        <div className="skel heatmap-skel" />
      </section>
    );
  }
  if (query.isError) {
    // A server without the endpoint answers 404: there is nothing to show yet.
    if (query.error instanceof ApiError && query.error.status === 404) return null;
    return (
      <section className="profile-section-block heatmap-section" aria-labelledby={headingId}>
        <div className="heatmap-head">{heading}</div>
        <p className="heatmap-error">{t('profile.tokens.loadError')}</p>
        <button type="button" className="ghost heatmap-retry" disabled={query.isFetching} onClick={() => void query.refetch()}>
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
  const note = self ? (
    <p className="heatmap-note">
      {t(me?.show_token_activity === false ? 'profile.tokens.scopeHidden' : 'profile.tokens.scopeSelf')}{' '}
      <AppLink href={accountPath('account')}>{t('profile.tokens.settings')}</AppLink>
    </p>
  ) : (
    <p className="heatmap-note">{t('profile.tokens.scopeOther')}</p>
  );

  return (
    <section className="profile-section-block heatmap-section" aria-labelledby={headingId}>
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
        <p className="heatmap-hint">
          <Rich>{t('profile.tokens.emptySelf')}</Rich>
        </p>
      )}
    </section>
  );
}
