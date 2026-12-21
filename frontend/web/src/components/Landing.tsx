// Home (Landing) — product narrative, installation, and product screenshots.
import { useEffect, useRef, useState } from 'react';
import { useMe } from '../hooks';
import { useT, Rich } from '../i18n';
import { navigate, repositoryCreationPath } from '../route';
import { copyOrSelect, type CopyOutcome } from '../copyText';
import codexLogo from '../assets/codex.webp';
import claudeLogo from '../assets/claude.webp';
import { AppLink } from './AppLink';
import { MarketingFooter, MarketingHeader, type OpenSignIn } from './MarketingChrome';
import { track } from '../telemetry/events';

const INSTALL =
  'curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh';
/** The same on Windows, in PowerShell (distrib/install.ps1). */
const INSTALL_WINDOWS = 'irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex';

/** Captures of the product as it is now, 1200×700, made from the e2e fixture data. */
export const SHOTS = {
  setup: '/landing/setup.jpg',
  commit: '/landing/commit.jpg',
  held: '/landing/held.jpg',
  conversation: '/landing/conversation.jpg',
  secrets: '/landing/secrets.jpg',
  settings: '/landing/settings.jpg',
} as const;

/** The server this page is served from: the host the setup command names. */
function currentOrigin(): string {
  return typeof window === 'undefined' ? 'https://cxthub.io' : window.location.origin;
}

function ProductShot({ src, label }: { src: string; label: string }) {
  return (
    <figure className="product-shot">
      <a href={src} target="_blank" rel="noreferrer" className="product-shot-link">
        <img src={src} alt={label} width={1200} height={700} loading="lazy" decoding="async" />
        <span className="product-shot-open" aria-hidden="true">↗</span>
      </a>
      <figcaption>{label}</figcaption>
    </figure>
  );
}

/** An install command with its own Copy button, which says what happened, and the systems it is for. */
function InstallBox({ label, command, platforms, kind }: { label?: string; command: string; platforms: string; kind: 'install_unix' | 'install_windows' }) {
  const t = useT();
  const code = useRef<HTMLElement>(null);
  const [outcome, setOutcome] = useState<CopyOutcome | null>(null);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);

  async function copy() {
    const result = await copyOrSelect(command, code.current);
    track('command_copied', { command: kind, result });
    setOutcome(result);
    window.clearTimeout(timer.current);
    if (result === 'copied') timer.current = window.setTimeout(() => setOutcome(null), 1500);
  }

  return (
    <div className="install-box">
      <span className="install-label">
        {label && <>{label} </>}<span className="install-platforms">{platforms}</span>
      </span>
      <code ref={code}>{command}</code>
      <button className="btn-primary" onClick={() => void copy()}>
        <span aria-live="polite">{outcome === 'copied' ? t('common.copied') : t('common.copy')}</span>
      </button>
      {outcome === 'selected' && <span className="install-manual" role="status">{t('common.copyManual')}</span>}
    </div>
  );
}

export function Landing({ onSignIn }: { onSignIn?: OpenSignIn }) {
  const t = useT();
  const me = useMe().data;

  useEffect(() => {
    // A link from another page names a section: open the page there.
    const target = location.hash ? document.getElementById(location.hash.slice(1)) : null;
    if (target) target.scrollIntoView();
    else window.scrollTo({ top: 0, left: 0 });
  }, []);

  const signedInActions = me && (
    <div className="landing-actions">
      <button className="btn-primary lg" onClick={() => navigate(`/${encodeURIComponent(me.username)}`)}>
        {t('landing.goRepositories')}
      </button>
      <button className="landing-secondary lg" onClick={() => navigate(repositoryCreationPath())}>
        {t('landing.createRepository')}
      </button>
    </div>
  );

  return (
    <div className="landing">
      <MarketingHeader onSignIn={onSignIn} page="landing" />

      <section className="landing-hero">
        <span className="hero-eyebrow">{t('landing.eyebrow')}</span>
        <h1>
          {t('landing.heroTitle1')} <br />
          {t('landing.heroTitle2')}
        </h1>
        <p className="hero-sub">{t('landing.heroSub')}</p>

        <div className="hero-integrations" role="list" aria-label={t('landing.integrationsLabel')}>
          <span className="integration-pill" role="listitem">
            <img src={claudeLogo} alt="" aria-hidden="true" /> {t('landing.pillClaude')}
          </span>
          <span className="integration-pill" role="listitem">
            <img src={codexLogo} alt="" aria-hidden="true" /> {t('landing.pillCodex')}
          </span>
        </div>
        <p className="hero-integrations-note">{t('landing.pillNote')}</p>

        <InstallBox label={t('landing.installLabel')} command={INSTALL} kind="install_unix" platforms={t('landing.installPlatforms')} />
        <InstallBox label={t('landing.installLabel')} command={INSTALL_WINDOWS} kind="install_windows" platforms={t('landing.installPlatformsWindows')} />
        <ol className="get-started" aria-label={t('landing.stepsLabel')}>
          <li>{t('landing.step1')}</li>
          <li>{t('landing.step2')}</li>
          <li>{t('landing.step3')}</li>
          <li>
            <Rich>{t('landing.installNext1', { host: currentOrigin() })}</Rich>{' '}
            <span className="get-started-more">{t('landing.installNext2')}</span>
          </li>
          <li>{t('landing.step5')}</li>
        </ol>
        {me ? signedInActions : (
          <div className="landing-actions">
            <button className="btn-primary lg" onClick={() => onSignIn?.('signup', 'hero')}>{t('landing.ctaSignUp')}</button>
          </div>
        )}
        <a className="landing-source" href="https://github.com/wnsdy95/cxthub" target="_blank" rel="noreferrer">
          {t('landing.sourceLink')} <span aria-hidden="true">↗</span>
        </a>

        <div className="hero-proof">
          <span><b>01</b>{t('landing.proofCapture')}</span>
          <span><b>02</b>{t('landing.proofHistory')}</span>
          <span><b>03</b>{t('landing.proofSecurity')}</span>
        </div>
      </section>

      <section className="landing-story-head">
        <span className="feat-kicker">{t('landing.storyKicker')}</span>
        <h2>{t('landing.storyTitle')}</h2>
        <p>{t('landing.storySub')}</p>
      </section>

      <div className="landing-stories">
        <section className="landing-feat" id="workflow">
          <div className="feat-text">
            <div className="feat-label"><span className="feat-kicker">{t('landing.f1Kicker')}</span><span>01</span></div>
            <h2>{t('landing.f1Title')}</h2>
            <p>
              <Rich>{t('landing.f1Body')}</Rich>
            </p>
            <p className="feat-why">
              <Rich>{t('landing.f1Why')}</Rich>
            </p>
          </div>
          <ProductShot src={SHOTS.setup} label={t('landing.f1Shot')} />
        </section>

        <section className="landing-feat reverse" id="timeline">
          <div className="feat-text">
            <div className="feat-label"><span className="feat-kicker">{t('landing.f2Kicker')}</span><span>02</span></div>
            <h2>{t('landing.f2Title')}</h2>
            <p>
              <Rich>{t('landing.f2Body')}</Rich>
            </p>
            <p className="feat-why">
              <Rich>{t('landing.f2Why')}</Rich>
            </p>
          </div>
          <ProductShot src={SHOTS.commit} label={t('landing.f2Shot')} />
        </section>

        <section className="landing-feat">
          <div className="feat-text">
            <div className="feat-label"><span className="feat-kicker">{t('landing.f3Kicker')}</span><span>03</span></div>
            <h2>{t('landing.f3Title')}</h2>
            <p>
              <Rich>{t('landing.f3Body')}</Rich>
            </p>
            <p className="feat-why">
              <Rich>{t('landing.f3Why')}</Rich>
            </p>
          </div>
          <ProductShot src={SHOTS.held} label={t('landing.f3Shot')} />
        </section>

        <section className="landing-feat reverse">
          <div className="feat-text">
            <div className="feat-label"><span className="feat-kicker">{t('landing.f4Kicker')}</span><span>04</span></div>
            <h2>{t('landing.f4Title')}</h2>
            <p>
              <Rich>{t('landing.f4Body')}</Rich>
            </p>
            <p className="feat-why">
              <Rich>{t('landing.f4Why')}</Rich>
            </p>
          </div>
          <ProductShot src={SHOTS.conversation} label={t('landing.f4Shot')} />
        </section>

        <section className="landing-feat" id="security">
          <div className="feat-text">
            <div className="feat-label"><span className="feat-kicker">{t('landing.f5Kicker')}</span><span>05</span></div>
            <h2>{t('landing.f5Title')}</h2>
            <p>
              <Rich>{t('landing.f5Body')}</Rich>
            </p>
            <p className="feat-why">
              <Rich>{t('landing.f5Why')}</Rich>
            </p>
          </div>
          <ProductShot src={SHOTS.secrets} label={t('landing.f5Shot')} />
        </section>

        <section className="landing-feat reverse">
          <div className="feat-text">
            <div className="feat-label"><span className="feat-kicker">{t('landing.f6Kicker')}</span><span>06</span></div>
            <h2>{t('landing.f6Title')}</h2>
            <p>
              <Rich>{t('landing.f6Body')}</Rich>
            </p>
            <p className="feat-why">
              <Rich>{t('landing.f6Why')}</Rich>
            </p>
          </div>
          <ProductShot src={SHOTS.settings} label={t('landing.f6Shot')} />
        </section>
      </div>

      <section className="landing-cta">
        <span className="hero-eyebrow">{t('landing.ctaKicker')}</span>
        <h2>{t('landing.ctaTitle')}</h2>
        <p>{t('landing.ctaBody')}</p>
        <InstallBox command={INSTALL} kind="install_unix" platforms={t('landing.installPlatforms')} />
        <InstallBox command={INSTALL_WINDOWS} kind="install_windows" platforms={t('landing.installPlatformsWindows')} />
        {me ? signedInActions : (
          <button className="btn-primary lg" onClick={() => onSignIn?.('signup', 'cta_bottom')}>
            {t('landing.ctaSignUp')}
          </button>
        )}
        <div><AppLink className="landing-source" href="/pricing">{t('landing.ctaPricing')}</AppLink></div>
      </section>

      <MarketingFooter />
    </div>
  );
}
