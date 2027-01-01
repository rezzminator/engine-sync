// A project's Claude Code command whose text holds `{{`, `{%` or `{#`, as a docker format string does: omp parses a
// command as a template of its own and refuses these or drops what the marks enclose. They are filled in here instead.

import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

import { off } from "./agents.ts";

const CALL = /^\/(\S+)(?:\s+([\s\S]*))?$/;
const HEAD = /^---\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/;
const TEMPLATE = /\{[{%#]/;
const PLACE = /\$(?:ARGUMENTS|@|(\d+))/g;

/** The text a typed `/command` stands for, or undefined where omp expands it right itself. */
export const expand = (typed: string, cwd: string): string | undefined => {
	const call = CALL.exec(typed.trim());
	const folder = join(cwd, ".claude", "commands");
	if (!call || !existsSync(folder) || off(cwd)) return undefined;
	const [, name, args = ""] = call;
	// `prod/release.md` answers to `/prod:release` and to `/release`, as in omp's own list.
	const files = (readdirSync(folder, { recursive: true }) as string[]).filter((file) => file.endsWith(".md")).sort();
	const named = (file: string) => file.slice(0, -3).replaceAll("\\", "/");
	const file = files.find((file) => named(file).replaceAll("/", ":") === name) ?? files.find((file) => named(file).split("/").at(-1) === name);
	if (!file) return undefined;
	const body = readFileSync(join(folder, file), "utf8").replace(HEAD, "").trim();
	if (!TEMPLATE.test(body)) return undefined;
	const words = args.split(/\s+/).filter(Boolean);
	const text = body.replace(PLACE, (_, at?: string) => (at === undefined ? args : (words[Number(at) - 1] ?? "")));
	return text === body && args ? `${body}\n\n${args}` : text;
};
