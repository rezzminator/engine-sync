// Brings Claude Code rules to omp, which reads none of them itself, a project's agents (agents.ts),
// its commands omp cannot expand (commands.ts) and what belongs to the files a call names (nearby.ts).
// A rule without `paths:` stands whole in the system prompt. One with `paths:` comes with the first file it covers;
// where that cannot work it is a line saying when to read it.
// `visible-to:` picks the agents a rule reaches. A generated AGENTS.md may already hold some rules, each under
// `<!-- rule: {path} -->`: those are not added twice, and one this agent must not see is cut.
// The section is made once per folder: a rule edited while a chat runs would otherwise throw its whole cache away.

import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { homedir } from "node:os";
import { basename, dirname, join, relative, sep } from "node:path";

import { mirrorAgents } from "./agents.ts";
import { expand } from "./commands.ts";
import { type Agent, type Context, type Host, Nearby, type ToolResult } from "./nearby.ts";

const FRONTMATTER = /^---\r?\n([\s\S]*?)\r?\n---(?:\r?\n|$)/;
const OMP = /^omp:[ \t]+true(?:[ \t]+#[^\r\n]*)?[ \t]*$/m;

export type Rule = { path: string; paths: string[]; include: string[]; exclude: string[]; body: string };

/** The strings of a frontmatter list, inline or one a line. */
const list = (head: string, key: string): string[] => {
	const value = new RegExp(`^[ \\t]*${key}:(.*(?:\\n[ \\t]*-.*)*)`, "m").exec(head)?.[1].trim() ?? "";
	const items = value.startsWith("[") ? value.replace(/^\[|\]$/g, "").split(/,(?![^{]*\})/) : value.split(/^[ \t]*-/m);
	return items.map((item) => item.trim().replace(/^(["'])(.*)\1$/, "$2")).filter(Boolean);
};

const parseRule = (path: string, text: string, head: RegExpExecArray | null): Rule => {
	const [paths, include, exclude] = ["paths", "include", "exclude"].map((key) => list(head?.[1] ?? "", key));
	return { path, paths, include, exclude, body: text.slice(head?.[0].length ?? 0).trim() };
};

export const parse = (path: string, text: string): Rule => parseRule(path, text, FRONTMATTER.exec(text));

const reaches = (rule: Rule, agent: Agent): boolean => {
	const name = agent.kind === "main" ? "main" : agent.name;
	const named = (patterns: string[]) =>
		patterns.some((pattern) => new RegExp(`^${pattern.split("*").map((part) => part.replace(/[^\w:-]/g, "\\$&")).join(".*")}$`, "i").test(name));
	return (rule.include.length === 0 || named(rule.include)) && !named(rule.exclude);
};

/** User-level rules opt in with `omp: true` and come after the project's. */
const addUserRules = (folder: string, rules: Map<string, Rule>): void => {
	let names: string[];
	try {
		names = readdirSync(folder);
	} catch (error) {
		if ((error as NodeJS.ErrnoException).code === "ENOENT") return;
		throw error;
	}
	for (const name of names.filter((name) => name.endsWith(".md")).sort()) {
		if (rules.has(name)) continue;
		const path = join(folder, name);
		if (!statSync(path, { throwIfNoEntry: false })?.isFile()) continue;
		const text = readFileSync(path, "utf8");
		const head = FRONTMATTER.exec(text);
		if (head && OMP.test(head[1])) rules.set(name, parseRule(path, text, head));
	}
};

/** The project's rules from `cwd` up to the home folder; of two with one name the nearer counts, as in a worktree inside its checkout. */
export const found = (cwd: string, home = homedir()): Rule[] => {
	const rules = new Map<string, Rule>();
	for (let at = cwd; at !== home && at !== dirname(at); at = dirname(at)) {
		const folder = join(at, ".claude", "rules");
		if (!existsSync(folder)) continue;
		const names = (readdirSync(folder, { recursive: true }) as string[]).filter((name) => name.endsWith(".md")).sort();
		for (const name of names) {
			if (rules.has(name)) continue;
			const path = join(folder, name);
			rules.set(name, parse(path, readFileSync(path, "utf8")));
		}
	}
	addUserRules(join(home, ".claude", "rules"), rules);
	return [...rules.values()];
};

/** The rules with `paths:` a tool call brings: those of the checkout around `cwd`, and the user's. One from further up stays a line. */
export const broughtByCalls = (rules: Rule[], cwd: string, home = homedir()): Rule[] => {
	let top = cwd;
	for (let at = cwd; at !== home && at !== dirname(at); at = dirname(at)) {
		if (!existsSync(join(at, ".git"))) continue;
		top = at;
		break;
	}
	const folders = [top, join(home, ".claude", "rules")].map((folder) => folder + sep);
	return rules.filter((rule) => rule.paths.length > 0 && folders.some((folder) => rule.path.startsWith(folder)));
};

const MARK = "<!-- rule: ";
const marked = (block: string, rule: Rule): boolean => basename(block.slice(0, block.search(/ \(path-scoped\)| -->/))) === basename(rule.path);

/** The system prompt with the rules this agent gets; `brought` come with a tool call instead. */
export const withRules = (prompt: string[], rules: Rule[], agent: Agent, cwd: string, brought: Rule[] = []): string[] => {
	const hidden = rules.filter((rule) => !reaches(rule, agent) || brought.includes(rule));
	const there = new Set<Rule>();
	const kept = prompt.map((part) => {
		const [before, ...blocks] = part.split(MARK);
		return blocks.reduce((text, block) => {
			for (const rule of rules) if (marked(block, rule)) there.add(rule);
			if (!hidden.some((rule) => marked(block, rule))) return text + MARK + block;
			const end = block.indexOf("\n</file>"); // the last block of a file is followed by the rest of the prompt
			return end === -1 ? text : text.trimEnd() + block.slice(end);
		}, before);
	});
	const added = rules
		.filter((rule) => !hidden.includes(rule) && !there.has(rule))
		.map((rule) => {
			if (rule.paths.length === 0) return rule.body;
			const file = relative(cwd, rule.path);
			const title = rule.body.split("\n", 1)[0].replace(/^(#+|-) /, "");
			return `- Before working on a file matching ${rule.paths.map((path) => `\`${path}\``).join(", ")}, read \`${file.startsWith("..") ? rule.path : file}\`: ${title}`;
		});
	return added.length === 0 ? kept : [...kept, `<rules>\nThe owner's rules for this project; they bind like its context files.\n\n${added.join("\n\n")}\n</rules>`];
};

type Api = Host & {
	registerMessageRenderer(type: string, renderer: () => undefined): void;
	on(
		event: "before_agent_start",
		handler: (event: { systemPrompt: string[] }, ctx: Context) => Promise<{ systemPrompt: string[] }>,
	): void;
	on(event: "input", handler: (event: { text: string }, ctx: { cwd: string }) => { text: string } | undefined): void;
	on(event: "tool_result", handler: (event: ToolResult, ctx: Context) => Promise<{ additionalContext: string } | undefined>): void;
	on(event: "session_compact" | "session_clear" | "session_tree" | "session_branch", handler: (event: unknown, ctx: Context) => Promise<void>): void;
};

export default function (pi: Api): void {
	const mirror = (cwd: string): void => {
		try {
			mirrorAgents(cwd);
		} catch (error) {
			pi.logger.error("engine-sync: the project's Claude agents did not reach omp", { cwd, error: String(error) });
		}
	};
	// omp loads an extension that registers a renderer before it looks for agents, any other one after.
	pi.registerMessageRenderer("engine-sync", () => undefined);
	mirror(process.cwd());
	pi.on("input", ({ text }, { cwd }) => {
		const whole = expand(text, cwd);
		return whole === undefined ? undefined : { text: whole };
	});
	const nearby = new Nearby(pi);
	pi.on("tool_result", async (event, ctx) => {
		const additionalContext = await nearby.brings(event, ctx);
		return additionalContext === undefined ? undefined : { additionalContext };
	});
	for (const event of ["session_compact", "session_clear", "session_tree", "session_branch"] as const) pi.on(event, (_, ctx) => nearby.forget(ctx));
	const read = new Map<string, Rule[]>();
	pi.on("before_agent_start", async ({ systemPrompt }, ctx) => {
		const { cwd, agent } = ctx;
		mirror(cwd);
		const rules = read.get(cwd) ?? found(cwd);
		read.set(cwd, rules);
		const [brings, files] = await Promise.all([nearby.answers(ctx), nearby.startsWith(systemPrompt, ctx)]);
		const prompt = withRules(files ? [...systemPrompt, files] : systemPrompt, rules, agent, cwd, brings ? broughtByCalls(rules, cwd) : []);
		nearby.runsUnder(prompt, ctx);
		return { systemPrompt: prompt };
	});
}
