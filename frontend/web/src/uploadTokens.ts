/** Upload tokens: what cxt sends from a computer that cannot sign in (a cloud agent's container, a CI job). */

/** The header cxt sends an upload token in; never Authorization. */
export const UPLOAD_TOKEN_HEADER = 'Cxt-Upload-Token';
/** The environment variable cxt reads an upload token from in CI and other clouds. */
export const UPLOAD_TOKEN_ENV = 'CXT_UPLOAD_TOKEN';
const CXT_INSTALL = 'curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh';

/**
 * The host cxt sends uploads to, for a repository address on this site: the address's own
 * host (cxt calls <origin>/api/v1). A cloud environment's network secret is saved for it.
 */
export function uploadTokenHost(origin: string): string {
  try {
    return new URL(origin).host;
  } catch {
    return origin;
  }
}

/** A repository's address on this site, as cxt setup takes it. */
export function repositoryAddress(origin: string, owner: string, slug: string): string {
  return `${origin.replace(/\/+$/, '')}/${owner}/${slug}`;
}

/**
 * One line for a cloud environment's setup script: install cxt, then set up the checkout
 * (a folder named after the repository, beside the others) for this site's repository.
 */
export function cloudSetupScript(origin: string, owner: string, slug: string, folder = slug): string {
  return `${CXT_INSTALL} && cd ${shellWord(folder)} && cxt setup ${repositoryAddress(origin, owner, slug)}`;
}

function shellWord(word: string): string {
  return /^[A-Za-z0-9._\/-]+$/.test(word) ? word : `'${word.replace(/'/g, `'\\''`)}'`;
}
