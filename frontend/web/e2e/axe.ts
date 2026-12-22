import AxeBuilder from '@axe-core/playwright';
import { expect, type Page } from '@playwright/test';

/**
 * The axe rules this app holds every screen to: every form control and button has an accessible name, and text and
 * the boundaries of controls stand out from their background (WCAG 1.3.1, 4.1.2, 1.4.3).
 */
const RULES = ['label', 'select-name', 'button-name', 'link-name', 'aria-input-field-name', 'aria-toggle-field-name', 'input-button-name', 'color-contrast'];

/** Fails with each control or text that breaks one of the rules, named by its selector. */
export async function expectAccessible(page: Page, where: string) {
  const results = await new AxeBuilder({ page }).withRules(RULES).analyze();
  const found = results.violations.flatMap((violation) => violation.nodes.map((node) => `${violation.id}: ${node.target.join(' ')} ${node.failureSummary?.split('\n')[1]?.trim() ?? ''}`));
  expect(found, `accessibility of ${where}`).toEqual([]);
}

/** Every rule of WCAG 2.2 A and AA that axe can decide, for a screen the design system draws. */
export async function expectNoAxeViolations(page: Page, where: string) {
  const results = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']).analyze();
  const found = results.violations.flatMap((violation) => violation.nodes.map((node) => `${violation.id}: ${node.target.join(' ')} ${node.failureSummary?.split('\n')[1]?.trim() ?? ''}`));
  expect(found, `accessibility of ${where}`).toEqual([]);
}
