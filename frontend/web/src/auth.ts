// Authentication (IDP) — Firebase or dev. Each function returns an IDP token (string),
// and the upper function (useLogin) exchanges that token with POST /auth/session to receive a server session token.
//
// Use Firebase setting (VITE_FIREBASE_API_KEY) for Email/Password + Google, or dev token otherwise.
import { initializeApp } from 'firebase/app';
import {
  getAuth,
  signInWithEmailAndPassword,
  createUserWithEmailAndPassword,
  sendEmailVerification,
  sendPasswordResetEmail,
  applyActionCode,
  checkActionCode,
  confirmPasswordReset,
  GoogleAuthProvider,
  GithubAuthProvider,
  linkWithCredential,
  linkWithPopup,
  reload,
  verifyBeforeUpdateEmail,
  signInWithPopup,
  signOut as fbSignOut,
  type Auth,
  type User as FirebaseUser,
  type AuthCredential,
} from 'firebase/auth';
import type { FirebaseError } from 'firebase/app';
import type { MsgKey, Vars } from './i18n';
import { readerLocale } from './i18n/messages';
import { AuthFlow, AuthStepError } from './auth-flow';
import type { ErrorCategory } from './telemetry/events';

export { AuthStepError } from './auth-flow';

const cfg = {
  apiKey: import.meta.env.VITE_FIREBASE_API_KEY as string | undefined,
  authDomain: import.meta.env.VITE_FIREBASE_AUTH_DOMAIN as string | undefined,
  projectId: import.meta.env.VITE_FIREBASE_PROJECT_ID as string | undefined,
};

export const firebaseEnabled = Boolean(cfg.apiKey);
export const githubLoginEnabled = firebaseEnabled && import.meta.env.VITE_GITHUB_LOGIN === 'true';

let auth: Auth | null = null;
if (firebaseEnabled) {
  auth = getAuth(initializeApp({ apiKey: cfg.apiKey, authDomain: cfg.authDomain, projectId: cfg.projectId }));
}

/** Firebase writes the next e-mail in the language the app is in. */
function writeInReadersLanguage(): void { if (auth) auth.languageCode = readerLocale(); }

const flow = new AuthFlow<FirebaseUser, AuthCredential>({
  link: async (user, credential) => (await linkWithCredential(user, credential)).user,
  refresh: async (user) => { await reload(user); return user; },
  verify: (user) => { writeInReadersLanguage(); return sendEmailVerification(user); },
  verifyEmail: (user, email) => { writeInReadersLanguage(); return verifyBeforeUpdateEmail(user, email); },
  token: (user) => user.getIdToken(true),
});

function translateAuthError(error: unknown, t: (k: MsgKey, v?: Vars) => string): Error {
  if (error instanceof AuthStepError) {
    const keys = { 'link-required': 'auth.linkRequired', 'link-expired': 'auth.linkExpired',
      'account-mismatch': 'auth.accountMismatch', 'missing-email': 'auth.missingEmail',
      'verify-email': error.sent ? 'auth.verifySent' : 'auth.verifyRequired' } as const;
    error.message = t(keys[error.step], { email: error.email });
    return error;
  }
  return fbError(error, t);
}

// dev IDP token ("dev:<email>:<name>"). Compatible with local cxtd(auth=dev).
export function devIdpToken(email: string, name: string): string {
  return `dev:${email}:${name || email}`;
}

/**
 * A sign-in error from Firebase, with its user message and, for product analytics, the category of its code
 * (telemetry/events.ts): never the code or the message itself.
 */
export class AuthFailure extends Error {
  constructor(message: string, readonly category: ErrorCategory, /** Whether `message` was written for people; false when it is the provider's own. */ readonly known = true) { super(message); }
}

/** The category of a Firebase error code: the visitor stopped it, the provider refused it, the request was wrong. */
export function firebaseErrorCategory(e: unknown): ErrorCategory {
  const code = e && typeof e === 'object' && 'code' in e ? String((e as { code: unknown }).code) : '';
  switch (code) {
    case 'auth/popup-closed-by-user':
    case 'auth/cancelled-popup-request':
    case 'auth/user-cancelled':
      return 'cancelled';
    case 'auth/invalid-credential':
    case 'auth/wrong-password':
    case 'auth/user-not-found':
    case 'auth/user-disabled':
    case 'auth/popup-blocked':
    case 'auth/credential-already-in-use':
    case 'auth/account-exists-with-different-credential':
    case 'auth/operation-not-allowed':
      return 'refused';
    case 'auth/network-request-failed':
      return 'network';
    case 'auth/internal-error':
      return 'server';
    default:
      return code.startsWith('auth/') ? 'client' : 'unknown';
  }
}

function fbError(e: unknown, t: (k: MsgKey, v?: Vars) => string): AuthFailure {
  const message = fbErrMessage(e, t);
  return new AuthFailure(message ?? (e instanceof Error ? e.message : String(e)), firebaseErrorCategory(e), message !== null);
}

// The sentence for a Firebase error code (auth/…), or null for a code that has none.
function fbErrMessage(e: unknown, t: (k: MsgKey, v?: Vars) => string): string | null {
  const code = e && typeof e === 'object' && 'code' in e ? String((e as { code: unknown }).code) : '';
  switch (code) {
    case 'auth/email-already-in-use':
      return t('auth.errEmailInUse');
    case 'auth/invalid-email':
      return t('auth.errInvalidEmail');
    case 'auth/weak-password':
      return t('auth.errWeakPassword');
    case 'auth/invalid-credential':
    case 'auth/wrong-password':
    case 'auth/user-not-found':
      return t('auth.errBadCredentials');
    case 'auth/too-many-requests':
      return t('auth.errTooMany');
    case 'auth/popup-closed-by-user':
    case 'auth/cancelled-popup-request':
      return t('auth.signInCancelled');
    case 'auth/popup-blocked':
      return t('auth.popupBlocked');
    case 'auth/credential-already-in-use':
    case 'auth/account-exists-with-different-credential':
      return t('auth.linkRequired');
    case 'auth/operation-not-allowed':
      return t('auth.providerUnavailable');
    default:
      return null;
  }
}

// Registration — Account creation → Authentication email sent → Logout (session not exchanged). Log in required after clicking the authentication link to issue a session.
export async function firebaseEmailSignUp(email: string, password: string, t: (k: MsgKey, v?: Vars) => string): Promise<void> {
  if (!auth) throw new Error(t('auth.firebaseNotConfigured'));
  try {
    const cred = await createUserWithEmailAndPassword(auth, email, password);
    writeInReadersLanguage();
    await sendEmailVerification(cred.user);
    await fbSignOut(auth); // Do not keep login state before authentication
  } catch (e) {
    throw fbError(e, t);
  }
}

// Login — Email/Password → ID token. Resend authentication email and block if email is unverified (session not issued).
export async function firebaseEmailIdToken(email: string, password: string, t: (k: MsgKey, v?: Vars) => string): Promise<string> {
  if (!auth) throw new Error(t('auth.firebaseNotConfigured'));
  try {
    const cred = await signInWithEmailAndPassword(auth, email, password);
    return await flow.finish(cred.user);
  } catch (e) {
    throw translateAuthError(e, t);
  }
}

/**
 * Asks Firebase to e-mail a link for choosing a new password, in the reader's language. Whether the address has an
 * account is never told, also where Firebase itself says so.
 */
export async function firebasePasswordReset(email: string, t: (k: MsgKey, v?: Vars) => string): Promise<void> {
  if (!auth) throw new Error(t('auth.firebaseNotConfigured'));
  writeInReadersLanguage();
  try {
    // Where Firebase's own page leads back to, on a site whose e-mails open that one. Never the address the reader is at:
    // it may hold a code.
    await sendPasswordResetEmail(auth, email, { url: `${window.location.origin}/` });
  } catch (e) {
    if ((e as Partial<FirebaseError>)?.code === 'auth/user-not-found') return;
    throw fbError(e, t);
  }
}

/** What the link of an account e-mail is for: choosing a password, confirming an address, or taking a change of address back. */
export interface AccountLink { does: 'password' | 'address' | 'restore'; email: string }

/** A link that was used, is too old, or is for something this app does not do. */
export class AccountLinkGone extends Error {}

const LINK_DOES: Partial<Record<string, AccountLink['does']>> = {
  PASSWORD_RESET: 'password', VERIFY_EMAIL: 'address', VERIFY_AND_CHANGE_EMAIL: 'address', RECOVER_EMAIL: 'restore',
};

function accountLinkError(e: unknown, t: (k: MsgKey, v?: Vars) => string): Error {
  if (e instanceof AccountLinkGone) return e;
  const code = (e as Partial<FirebaseError>)?.code;
  return code === 'auth/invalid-action-code' || code === 'auth/expired-action-code' ? new AccountLinkGone(code) : fbError(e, t);
}

/** Carries out what the code of a link is for. For a password it only looks: setNewPassword() uses the code. */
export async function openAccountLink(code: string, t: (k: MsgKey, v?: Vars) => string): Promise<AccountLink> {
  if (!auth) throw new Error(t('auth.firebaseNotConfigured'));
  try {
    const { operation, data } = await checkActionCode(auth, code);
    const does = LINK_DOES[operation];
    if (!does) throw new AccountLinkGone(operation);
    if (does !== 'password') await applyActionCode(auth, code);
    return { does, email: data.email ?? '' };
  } catch (e) {
    throw accountLinkError(e, t);
  }
}

export async function setNewPassword(code: string, password: string, t: (k: MsgKey, v?: Vars) => string): Promise<void> {
  if (!auth) throw new Error(t('auth.firebaseNotConfigured'));
  try {
    await confirmPasswordReset(auth, code, password);
  } catch (e) {
    throw accountLinkError(e, t);
  }
}

export async function firebaseSocialIdToken(provider: 'google' | 'github', t: (k: MsgKey, v?: Vars) => string): Promise<string> {
  if (!auth) throw new Error(t('auth.firebaseNotConfigured'));
  if (provider === 'github' && !githubLoginEnabled) throw new Error(t('auth.providerUnavailable'));
  const oauth = provider === 'github' ? new GithubAuthProvider() : new GoogleAuthProvider();
  if (provider === 'github') oauth.addScope('user:email');
  try {
    let cred;
    try { cred = await signInWithPopup(auth, oauth); }
    catch (e) {
      const error = e as FirebaseError;
      if (error.code === 'auth/account-exists-with-different-credential') {
        const credential = provider === 'github' ? GithubAuthProvider.credentialFromError(error) : GoogleAuthProvider.credentialFromError(error);
        if (credential) flow.requireLink(credential, String(error.customData?.email ?? ''));
      }
      throw e;
    }
    return await flow.finish(cred.user);
  } catch (e) { throw translateAuthError(e, t); }
}

export async function firebaseVerification(action: 'check' | 'resend' | 'email', email: string, t: (k: MsgKey, v?: Vars) => string): Promise<string> {
  try { return await (action === 'check' ? flow.check() : action === 'resend' ? flow.resend() : flow.setEmail(email)); }
  catch (e) { throw translateAuthError(e, t); }
}

export async function firebaseSignOut(): Promise<void> {
  flow.clear();
  if (auth) await fbSignOut(auth);
}

// A server cookie alone is not proof for linking an external identity. Require
// Firebase's matching current user; SDK linking preserves that user's UID.
export async function firebaseLinkGitHub(uid: string, t: (k: MsgKey, v?: Vars) => string): Promise<void> {
  if (!auth || !githubLoginEnabled) throw new Error(t('auth.providerUnavailable'));
  try {
    await auth.authStateReady();
    const user = auth.currentUser;
    if (!user || user.uid !== uid) throw new AuthStepError('link-expired');
    if (user.providerData.some(p => p.providerId === 'github.com')) return;
    const provider = new GithubAuthProvider();
    provider.addScope('user:email');
    const linked = await linkWithPopup(user, provider);
    if (linked.user.uid !== uid) throw new AuthStepError('account-mismatch');
  } catch (e) { throw translateAuthError(e, t); }
}
