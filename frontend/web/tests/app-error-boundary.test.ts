import assert from 'node:assert/strict';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { AppErrorBoundary } from '../src/components/AppErrorBoundary';
import { I18nProvider, translate } from '../src/i18n';

// A failed render shows a plain page in the visitor's language, built on the app's own styles.
const failed = new AppErrorBoundary({ children: createElement('p', null, 'app') });
failed.state = AppErrorBoundary.getDerivedStateFromError() as { failed: boolean };
assert.deepEqual(failed.state, { failed: true });
const markup = renderToStaticMarkup(createElement(I18nProvider, null, failed.render()));
assert.match(markup, /class="app-bar"/);
assert.match(markup, /<h1>/);
assert.match(markup, /class="not-found"/);
assert.match(markup, /role="alert"/);
assert.match(markup, /<button type="button" class="ds-btn ds-btn-1 ds-btn-l">/);

// Without a failure it is its children and nothing else.
const healthy = new AppErrorBoundary({ children: createElement('p', null, 'app') });
assert.equal(renderToStaticMarkup(healthy.render()), '<p>app</p>');

// English is the source text; both languages have all three strings.
for (const locale of ['en', 'ko'] as const) {
  for (const key of ['common.errorTitle', 'common.errorBody', 'common.reloadPage'] as const) {
    assert.notEqual(translate(locale, key), key, `${locale} ${key}`);
  }
}
assert.equal(translate('en', 'common.errorTitle'), 'Something went wrong.');
assert.ok(markup.includes(translate('en', 'common.errorTitle')) || markup.includes(translate('ko', 'common.errorTitle')));
console.log('app error boundary: ok');
