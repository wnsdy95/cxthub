import { addLegalTexts, addMessages } from '../src/i18n/messages';
import { en } from '../src/i18n/locales/en';
import { enLegal } from '../src/i18n/locales/en.legal';
import { ko } from '../src/i18n/locales/ko';
import { koLegal } from '../src/i18n/locales/ko.legal';

addMessages('ko', ko);
addMessages('en', en);
addLegalTexts('ko', koLegal);
addLegalTexts('en', enLegal);
