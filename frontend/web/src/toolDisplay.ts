// What a tool call and a tool result show of themselves in a conversation. The
// row draws these; nothing here is translated, since it is the tool's own text.
import type { CIREvent } from './types';

const str = (value: unknown): string => (typeof value === 'string' ? value : '');

/** A file path, cut to its last three parts when it is longer. */
export function shortPath(path: string): string {
  const parts = path.split('/');
  return parts.length > 4 ? '…/' + parts.slice(-3).join('/') : path;
}

/**
 * A command as one line of shell: Codex's `cmd`, or an argument list, where a shell run with -c or -lc is shown by the
 * script it runs.
 */
function commandOf(value: unknown): string {
  if (typeof value === 'string') return value;
  if (!Array.isArray(value) || value.length === 0 || !value.every(part => typeof part === 'string')) return '';
  const parts = value as string[];
  if (parts.length === 3 && (parts[1] === '-c' || parts[1] === '-lc')) return parts[2];
  return parts.join(' ');
}

/** The first file a patch in apply_patch's format names. */
function patchFile(patch: string): string {
  return patch.match(/^\*\*\* (?:Update|Add|Delete) File: (.+)$/m)?.[1]?.trim() ?? '';
}

/**
 * How a tool call is drawn. `head` is the argument shown after the name. The body is one of: an Edit's or a Write's
 * diff, a shell command (`command`), a patch (`patch`), or the input as JSON (`input`), which is left out when the head
 * already shows the only field there is.
 */
export interface ToolCallShape {
  name: string;
  head: string;
  body: 'edit' | 'write' | 'command' | 'patch' | 'input' | 'none';
  command: string;
  patch: string;
}

export function toolCallShape(event: Pick<CIREvent, 'provider_tool_name' | 'tool_name' | 'input'>): ToolCallShape {
  const name = event.provider_tool_name || event.tool_name || 'tool';
  const input = event.input ?? {};
  const keys = Object.keys(input);
  const filePath = str(input.file_path);
  const bash = name === 'Bash';
  const command = bash ? str(input.command) : commandOf(input.cmd) || commandOf(input.command);
  const patch = /(^|\.)apply_patch$/.test(name) ? str(input.input) || str(input.patch) : '';
  // The field the head shows, by its key.
  const [headKey, head] = filePath ? ['file_path', shortPath(filePath)]
    : patch ? ['', patchFile(patch)]
    : command ? ['', '']
    : str(input.command) ? ['command', str(input.command)]
    : str(input.pattern) ? ['pattern', str(input.pattern)]
    : str(input.url) ? ['url', str(input.url)] : ['', ''];
  const body = name === 'Edit' && (input.old_string || input.new_string) ? 'edit'
    : name === 'Write' && input.content ? 'write'
    : bash && input.command ? 'command'
    : command ? 'command'
    : patch ? 'patch'
    : keys.length > 0 && !(keys.length === 1 && keys[0] === headKey) ? 'input' : 'none';
  return { name, head: body === 'command' && command ? '' : head, body, command: bash ? str(input.command) : command, patch };
}

/** What a tool result says, as text: a string as it is, the text of a list of text blocks, anything else as JSON. */
export function toolResultText(output: unknown): string {
  if (typeof output === 'string') return output;
  if (output == null) return '';
  if (Array.isArray(output) && output.length > 0 && output.every(block => block && typeof block === 'object'
    && typeof (block as Record<string, unknown>).text === 'string' && ((block as Record<string, unknown>).type ?? 'text') === 'text')) {
    return output.map(block => (block as { text: string }).text).join('\n');
  }
  return JSON.stringify(output, null, 2);
}

const REASONING_LINE = 80;

/** The first line of a reasoning summary without its Markdown marks, and whether more of the summary follows it. */
export function reasoningLine(summary: string): { line: string; cut: boolean } {
  const text = summary.trim();
  const first = text.split('\n')[0].replace(/^#+\s*/, '').replace(/\*\*|__|`/g, '').trim();
  const line = first.slice(0, REASONING_LINE);
  return { line, cut: line.length < first.length || text.includes('\n') };
}
