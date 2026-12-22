import { errorText, refusedByEnterprise } from '../accountText';
import { useT } from '../i18n';

/**
 * A read or a write that failed: what that means for the reader, in a sentence, and the server's own words folded
 * away under it for whoever needs them. Without a message, the sentence is the one for this kind of error.
 * The word before it is "Error", or who failed when that is known.
 */
export function Failure({ word, message, error, retry }: { word?: string; message?: string; error: unknown; retry?: () => void }) {
  const t = useT();
  const said = error instanceof Error ? error.message : '';
  const known = errorText(t, error);
  // A refusal by the enterprise's network or sign-in rules will not pass on a retry: say why instead.
  const text = message && !refusedByEnterprise(error) ? message : known;
  return (
    <div role="alert" className="ds-note ds-note-bad failure">
      <b>{word ?? t('common.errorWord')}</b>
      <div>
        <p>{text}</p>
        {retry && <button type="button" className="ds-btn ds-btn-s" onClick={retry}>{t('context.retryRead')}</button>}
        {said && said !== text && (
          <details>
            <summary>{t('anchored.failureDetails')}</summary>
            <code>{said}</code>
          </details>
        )}
      </div>
    </div>
  );
}
