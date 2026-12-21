/**
 * The server tells another reader a person's computer by its name only while that person shows their computers'
 * names (Settings → "Show my computer's name on my sessions"); otherwise by a hidden computer: "computer-", the
 * computer's number and a dash, and 12 hexadecimal digits keyed with a key of that person's. The number is given in
 * the order the server first saw the person's computers and never changes, so readers can tell the computers apart
 * without their names. It is shown with the name the person's profile shows: "alex's computer", "alex's computer 2".
 * The identifier itself is never shown.
 */
const HIDDEN_COMPUTER = /^computer-(?:([1-9][0-9]{0,5})-)?[0-9a-f]{12}$/;

/**
 * The number of a hidden computer (1 for the first, and for one the server has not numbered), or null when `machine`
 * is a computer's name (or nothing).
 */
export function hiddenComputerNumber(machine: string | undefined): number | null {
  const match = machine ? HIDDEN_COMPUTER.exec(machine) : null;
  if (!match) return null;
  return match[1] ? Number(match[1]) : 1;
}

type Translate = (key: 'anchored.hiddenComputer' | 'anchored.hiddenComputerNumbered', vars: { name: string; number?: string }) => string;

/** A hidden computer in words: "alex's computer", or from the second one on "alex's computer 2". */
export function hiddenComputerText(name: string, number: number, t: Translate): string {
  return number > 1 ? t('anchored.hiddenComputerNumbered', { name, number: String(number) }) : t('anchored.hiddenComputer', { name });
}

/**
 * A computer in words: its name, or for a hidden computer the person's name and the computer's number. `owner` is
 * the name the person's profile shows, `fallback` what to say when that is not known.
 */
export function computerText(machine: string | undefined, owner: string | undefined, fallback: string, t: Translate): string {
  const number = hiddenComputerNumber(machine);
  if (number === null) return machine ?? '';
  return hiddenComputerText(owner || fallback, number, t);
}
