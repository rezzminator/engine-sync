// Brings a project's Claude Code agents to omp, which looks for agents in `.omp/agents` and nowhere else.
// Each `.claude/agents/{name}.md` gets a translated copy there. A file without the mark is the project's own and
// stays, as does an agent linked in from outside the project.

import { existsSync, mkdirSync, readdirSync, readFileSync, realpathSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join, sep } from "node:path";

const MARK = "# Made by engine-sync from .claude/agents: edit it there.";
const FILE = /^---\r?\n([\s\S]*?)\r?\n---(?=\r?\n|$)/;
/** omp's own switch for Claude Code's commands or skills, off: the project wants none of its agents either. */
const OFF = /^[ \t]*(?:(?:commands|skills)\.)?enableClaudeProject:[ \t]*false\b/m;
const TOOLS: Record<string, string> = {
	agent: "task",
	askuserquestion: "ask",
	ls: "read",
	multiedit: "edit",
	notebookedit: "edit",
	skill: "read",
	todowrite: "todo",
	webfetch: "read",
	websearch: "web_search",
};

/** omp's name of a tool; `Bash(git:*)` is its whole tool, `mcp__server__tool` one omp may hold under its bare name. */
const tool = (name: string): string => {
	const bare = name.replace(/\(.*$/, "").trim().replace(/^mcp__.+?__/, "").toLowerCase();
	return TOOLS[bare] ?? bare;
};

/** The agent as omp reads it, or undefined for a file that is none. */
export const translate = (text: string): string | undefined => {
	const file = FILE.exec(text);
	if (!file) return undefined;
	// A key with the indented or dashed lines under it.
	const keys = new Map(Array.from(file[1].matchAll(/^([\w-]+):(.*(?:\r?\n(?![\w-]+:|#).*)*)/gm), ([all, key, value]) => [key, { all, value: value.trim() }]));
	const [name, description, tools, model, effort] = ["name", "description", "tools", "model", "effort"].map((key) => keys.get(key));
	if (!name || !description) return undefined;
	const head = [MARK, name.all, description.all];
	if (tools?.value) {
		const names = tools.value.replace(/^\[|\]$/g, "").split(/,(?![^(]*\))|^[ \t]*-[ \t]/m);
		const known = names.map((entry) => tool(entry.trim().replace(/^(["'])(.*)\1$/, "$2"))).filter(Boolean);
		head.push(`tools: ${[...new Set(known)].join(", ")}`);
	}
	if (model?.value && model.value !== "inherit") head.push(model.all);
	if (effort?.value) head.push(`thinkingLevel: ${effort.value}`);
	return `---\n${head.join("\n")}\n---${text.slice(file[0].length)}`;
};

const agents = (folder: string): string[] => (existsSync(folder) ? readdirSync(folder).filter((name) => name.endsWith(".md")) : []);
const read = (path: string): string | undefined => (existsSync(path) ? readFileSync(path, "utf8") : undefined);

/** Whether the project wants none of its Claude Code files in omp. */
export const off = (root: string): boolean => OFF.test(read(join(root, ".omp", "config.yml")) ?? "");

/** Written beside and moved over, so an omp starting meanwhile never reads half a file. */
const write = (path: string, text: string): void => {
	if (read(path) === text) return;
	const part = `${path}.${process.pid}`;
	writeFileSync(part, text);
	renameSync(part, path);
};

/** Brings the copies of the project around `cwd` level with its agents. */
export const mirrorAgents = (cwd: string, home = homedir()): void => {
	let root = cwd;
	while (!existsSync(join(root, ".claude", "agents")) && !existsSync(join(root, ".omp", "agents"))) {
		if (root === home || root === dirname(root)) return;
		root = dirname(root);
	}
	if (root === home) return;
	const [from, to] = [join(root, ".claude", "agents"), join(root, ".omp", "agents")];
	const inside = realpathSync(root) + sep;
	const copies = new Map<string, string>();
	if (!off(root)) {
		for (const name of agents(from)) {
			const path = join(from, name);
			if (!existsSync(path) || !realpathSync(path).startsWith(inside)) continue;
			const copy = translate(readFileSync(path, "utf8"));
			if (copy) copies.set(name, copy);
		}
	}
	const made = (name: string): boolean => read(join(to, name))?.startsWith(`---\n${MARK}\n`) ?? false;
	for (const name of agents(to)) {
		if (!made(name)) copies.delete(name);
		else if (!copies.has(name)) rmSync(join(to, name), { force: true });
	}
	// The copies stay out of the project's git, without a change to a file the project tracks.
	const ignore = join(to, ".gitignore");
	const held = read(ignore);
	if (copies.size === 0) {
		if (held?.startsWith(MARK)) rmSync(ignore, { force: true });
		return;
	}
	mkdirSync(to, { recursive: true });
	if (held === undefined || held.startsWith(MARK)) write(ignore, `${[MARK, "/.gitignore", ...[...copies.keys()].sort().map((name) => `/${name}`)].join("\n")}\n`);
	for (const [name, text] of copies) write(join(to, name), text);
};
