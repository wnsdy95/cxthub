// What a segment of a conversation used, over all of its events: the server counts the calls of MCP servers and skills,
// and the names tell the plugins. The names go to whoever reads the conversation and nowhere else.

/** A name and how many calls it had. */
export interface ToolUse { name: string; calls: number }
/** One answer of the server. `next` is the event to go on at, or -1. */
export interface ToolsCounted { mcp: ToolUse[]; skills: ToolUse[]; next: number }
export interface ToolsUsed { mcp: ToolUse[]; skills: ToolUse[]; plugins: ToolUse[] }

/**
 * Reads the count of each stretch of events that can be read (`spans`), answer after answer. Part of it would not be
 * true, so one bad answer fails it all.
 */
export async function readToolsUsed(read: (offset: number, end: number) => Promise<ToolsCounted>, spans: [number, number][]): Promise<ToolsUsed> {
  const answers: ToolsCounted[] = [];
  for (const [start, end] of spans) for (let at = start; at !== -1;) {
    const answer = await read(at, end);
    if (!Array.isArray(answer?.mcp) || !Array.isArray(answer.skills) || !Number.isSafeInteger(answer.next) || (answer.next !== -1 && answer.next <= at)) {
      throw new Error('Invalid count of tools');
    }
    answers.push(answer);
    at = answer.next;
  }
  return toolsUsed(answers);
}

/** Claude Code's name of a server that a plugin brings. Names of plugins are written with hyphens, so the first underscore ends one. */
const PLUGIN_SERVER = /^plugin_([^_]+)_(.+)$/;

export function toolsUsed(answers: Pick<ToolsCounted, 'mcp' | 'skills'>[]): ToolsUsed {
  const servers = new Map<string, number>(), skills = new Map<string, number>(), plugins = new Map<string, number>();
  const add = (counts: Map<string, number>, { name, calls }: ToolUse) => counts.set(name, (counts.get(name) ?? 0) + calls);
  for (const answer of answers) {
    answer.mcp.forEach(use => add(servers, use));
    answer.skills.forEach(use => add(skills, use));
  }
  const mcp = byCalls(servers).map(({ name, calls }) => {
    const [, plugin, server] = PLUGIN_SERVER.exec(name) ?? [];
    if (!plugin) return { name, calls };
    add(plugins, { name: plugin, calls });
    // Another server of that name is another server: then the plugin is said too.
    const shared = [...servers.keys()].some(other => other !== name && (other === server || PLUGIN_SERVER.exec(other)?.[2] === server));
    return { name: shared ? `${plugin}:${server}` : server, calls };
  });
  for (const [name, calls] of skills) {
    // "apps/web:deploy" is a skill of a folder of the repository, not of a plugin.
    const [plugin, skill] = name.split(/:(.*)/s);
    if (plugin && skill !== undefined && !plugin.includes('/')) add(plugins, { name: plugin, calls });
  }
  return { mcp, skills: byCalls(skills), plugins: byCalls(plugins) };
}

/** The most called first. */
const byCalls = (counts: Map<string, number>): ToolUse[] =>
  [...counts].map(([name, calls]) => ({ name, calls })).sort((a, b) => b.calls - a.calls || (a.name < b.name ? -1 : 1));
