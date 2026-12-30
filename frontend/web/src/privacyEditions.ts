// The earlier versions of the privacy policy, which stay readable (section 12 of the policy), by the day each took effect. The
// text of each is two files of its own (i18n/locales/ko.privacy-<day>.ts and en.privacy-<day>.ts), which only its page reads.
// This file is in the first load of the app.

export const PRIVACY_EDITIONS = ['2027-01-01'] as const;

export type PrivacyEdition = (typeof PRIVACY_EDITIONS)[number];
export const privacyEditionOf = (day: string) => PRIVACY_EDITIONS.find((edition) => edition === day);
export const privacyEditionPath = (edition: PrivacyEdition): string => `/legal/privacy/${edition}`;
