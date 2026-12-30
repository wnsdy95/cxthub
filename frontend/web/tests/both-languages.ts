import { addLegalTexts, addMessages } from '../src/i18n/messages';
import { en } from '../src/i18n/locales/en';
import { enLegal } from '../src/i18n/locales/en.legal';
import { enPrivacy } from '../src/i18n/locales/en.privacy-2027-01-01';
import { ko } from '../src/i18n/locales/ko';
import { koLegal } from '../src/i18n/locales/ko.legal';
import { koPrivacy } from '../src/i18n/locales/ko.privacy-2027-01-01';

addMessages('ko', ko);
addMessages('en', en);
addLegalTexts('ko', koLegal);
addLegalTexts('en', enLegal);
addLegalTexts('ko', koPrivacy, '2027-01-01');
addLegalTexts('en', enPrivacy, '2027-01-01');
