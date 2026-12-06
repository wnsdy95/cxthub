// Masks what a line of text must not carry out of the page: tokens, addresses, e-mail, and the paths of
// owners and repositories. It is a second line of defence behind what events are given to start with.
import { routeTemplate, UNMATCHED_ROUTE } from './routeTemplate';

/** The longest a message may be once redacted. */
const MAX_TEXT = 1024;

const PRIVATE_KEY = /-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)/g;
const ANY_URL = /\b[a-z][a-z0-9+.-]*:\/\/[^\s"'<>)\]}]+/gi;
const JWT = /\beyJ[\w-]{5,}\.[\w-]{5,}\.[\w-]*/g;
const AUTH_SCHEME = /\b(?:bearer|basic)\s+[\w.~+/=-]{8,}/gi;
const NAMED_TOKEN = /\b(?:sess_[\w-]{6,}|(?:gh[pousr]_|github_pat_|glpat-|sk-|xox[abprs]-|sntrys_|sntryu_)[\w-]{10,}|AIza[\w-]{20,}|(?:AKIA|ASIA)[0-9A-Z]{16}|(?:ci|req)_[0-9a-f]{16,}|sha256:[0-9a-f]{8,})/g;
const SECRET_FIELD = /\b([\w.-]*(?:password|passwd|secret|token|api[_-]?key|authorization|credential|dsn|private[_-]?key)[\w.-]*)(\s*[=:]\s*)("[^"]*"|'[^']*'|\S+)/gi;
const EMAIL = /[\w.%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+/g;
const LONG_HEX = /\b[0-9a-f]{32,}\b/gi;
const LONG_OPAQUE = /[A-Za-z0-9_+/-]{40,}={0,2}/g;
// A path written inside text. The first character before it is kept.
const PATH_TOKEN = /(^|[\s"'(=:])(\/[^\s"'<>)\]}]+)/g;
// owner/repository written bare. Names have no dot, so a first segment with one is a host or a file.
const BARE_ADDRESS = /(^|[^\w./:@-])([A-Za-z][\w-]*(?:\/[A-Za-z0-9][\w.-]*){1,4})/g;
// First path segments of text that has the shape of an address and is not one: media types, code paths.
const NOT_ADDRESSES = new Set([
  'application', 'audio', 'font', 'image', 'message', 'model', 'multipart', 'text', 'video',
  'assets', 'src', 'node_modules', 'tcp', 'udp', 'http', 'https',
]);

function appOrigin(): string {
  return typeof location === 'undefined' ? '' : location.origin;
}

/** A URL in text: one of this app's own addresses by its route template, anything else by a fixed word. */
function urlToken(url: string, origin: string): string {
  try {
    const parsed = new URL(url);
    if (origin === '' || parsed.origin !== origin) return '[url]';
    const template = routeTemplate(url);
    return template === UNMATCHED_ROUTE ? '[url]' : template;
  } catch {
    return '[url]';
  }
}

function pathToken(prefix: string, path: string): string {
  // The files the app is built from carry no names.
  if (path.startsWith('/assets/')) return `${prefix}${path.split(/[?#]/, 1)[0]}`;
  const template = routeTemplate(path);
  return `${prefix}${template === UNMATCHED_ROUTE ? '[path]' : template}`;
}

function bareAddress(match: string, prefix: string, address: string): string {
  const first = address.split('/', 1)[0].toLowerCase();
  return NOT_ADDRESSES.has(first) ? match : `${prefix}[repository]`;
}

/**
 * The text with its secrets, URLs, e-mail addresses and repository addresses masked, and at most
 * 1024 characters long. Quoted text is kept: a browser's own messages quote the names of properties.
 */
export function redactText(text: string, origin: string = appOrigin()): string {
  if (!text) return '';
  let out = text
    .replace(PRIVATE_KEY, '[private key]')
    .replace(ANY_URL, (url) => urlToken(url, origin))
    .replace(JWT, '[token]')
    .replace(AUTH_SCHEME, '[token]')
    .replace(NAMED_TOKEN, '[token]')
    .replace(SECRET_FIELD, '$1$2[redacted]')
    .replace(EMAIL, '[email]')
    .replace(LONG_HEX, '[hex]')
    .replace(LONG_OPAQUE, (run) => (/[0-9]/.test(run) && /[A-Za-z]/.test(run) ? '[token]' : run))
    .replace(PATH_TOKEN, (_, prefix: string, path: string) => pathToken(prefix, path))
    .replace(BARE_ADDRESS, bareAddress);
  if (out.length > MAX_TEXT) out = `${out.slice(0, MAX_TEXT)}…`;
  return out;
}
