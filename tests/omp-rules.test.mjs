import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";

import engineSync, { found, withRules } from "../plugins/engine-sync/omp/index.ts";

const MAIN = { kind: "main", name: "main" };
const TASK = { kind: "sub", name: "task" };

const put = (path, text) => {
	mkdirSync(dirname(path), { recursive: true });
	writeFileSync(path, text);
};

/** A home with a project in it, holding the rules given as path → text. */
const project = (t, rules = {}) => {
	const home = mkdtempSync(join(tmpdir(), "rules-"));
	t.after(() => rmSync(home, { recursive: true, force: true }));
	const cwd = join(home, "app");
	mkdirSync(cwd);
	for (const [path, text] of Object.entries(rules)) put(join(cwd, path), text);
	return { home, cwd };
};
const sent = ({ home, cwd }, agent = MAIN, prompt = ["base"]) => withRules(prompt, found(cwd, home), agent, cwd).join("\n");

test("a rule for every file stands whole, one for some files is a line naming them", (t) => {
	const text = sent(
		project(t, {
			".claude/rules/door.md": "# One door\n\n- Go through it.\n",
			".claude/rules/web/ui.md": "---\npaths:\n  - 'app/**'\n  - \"src/*.{ts,tsx}\"\n---\n\n# Use tokens\n\n- No raw colour.\n",
			".claude/rules/flow.md": "---\npaths: [\"a/**\", \"b/{c,d}/**\"]\n---\n- Bare first line.\n",
		}),
	);
	assert.match(text, /^base\n<rules>\n[\s\S]*# One door\n\n- Go through it\./);
	assert.match(text, /matching `app\/\*\*`, `src\/\*\.\{ts,tsx\}`, read `\.claude\/rules\/web\/ui\.md`: Use tokens/);
	assert.match(text, /matching `a\/\*\*`, `b\/\{c,d\}\/\*\*`, read `\.claude\/rules\/flow\.md`: Bare first line\./);
	assert.doesNotMatch(text, /No raw colour/);
});

test("visible-to decides who gets a rule", (t) => {
	const at = project(t, {
		".claude/rules/chat.md": "---\nvisible-to:\n  include: [\"main\"]\n---\nCHAT\n",
		".claude/rules/others.md": "---\nvisible-to:\n  exclude: [\"ma*\"]\n---\nOTHERS\n",
		".claude/rules/flights.md": "---\nvisible-to:\n  include: [\"flights:foreman\", \"flights:lander\"]\n---\nFLIGHTS\n",
	});
	assert.match(sent(at), /CHAT/);
	assert.doesNotMatch(sent(at), /OTHERS|FLIGHTS/);
	assert.match(sent(at, TASK), /OTHERS/);
	assert.doesNotMatch(sent(at, TASK), /CHAT|FLIGHTS/);
});

test("a rule AGENTS.md already holds comes once, one the agent must not see is cut from it", (t) => {
	const at = project(t, {
		".claude/rules/a.md": "KEPT\n",
		".claude/rules/f.md": "---\nvisible-to:\n  include: [\"flights:foreman\"]\n---\nFLIGHTS\n",
		".claude/rules/p.md": "---\npaths: [\"x/**\"]\n---\n# Scoped\n",
	});
	const file = (blocks) => `<file path="AGENTS.md">\nHead\n\n${blocks.join("\n\n")}\n</file>\nTail`;
	const [a, f, p] = [
		"<!-- rule: .claude/rules/a.md -->\nKEPT",
		"<!-- rule: .claude/rules/f.md -->\nFLIGHTS",
		"<!-- rule: .claude/rules/p.md (path-scoped) -->\nBefore x/**, read it.",
	];
	assert.equal(sent(at, MAIN, [file([a, f, p])]), file([a, p]));
	assert.equal(sent(at, MAIN, [file([a, p, f])]), file([a, p]));
});

test("the nearer project rule wins over its checkout and an opted-in user rule of the same name", (t) => {
	const { home, cwd } = project(t, {
		".claude/rules/r.md": "CHECKOUT\n",
		".worktrees/w/.claude/rules/r.md": "WORKTREE\n",
	});
	put(join(home, ".claude/rules/r.md"), "---\nomp: true\n---\nUSER COPY\n");
	assert.equal(sent({ home, cwd: join(cwd, ".worktrees", "w") }),
		"base\n<rules>\nThe owner's rules for this project; they bind like its context files.\n\nWORKTREE\n</rules>");
	assert.match(sent({ home, cwd: home }), /\nUSER COPY\n/);
});

test("only direct user Markdown rules with omp: true join the project prompt, in order", (t) => {
	const at = project(t, { ".claude/rules/project.md": "PROJECT\n" });
	const folder = join(at.home, ".claude/rules");
	const target = join(at.home, "shared", "linked.md");
	put(target, "---\nomp: true # shared rule\n---\nLINKED\n");
	put(join(folder, "z-present.md"), "---\r\nvisible-to:\r\n  include: [main]\r\nomp: true\r\n---\r\nCRLF\r\n");
	symlinkSync(target, join(folder, "a-linked.md"));
	put(join(folder, "rm-rf-absolute-path.md"), "---\nvisible-to:\n  include: [main]\n---\nNO KEY\n");
	put(join(folder, "web-requests.md"), "---\nomp: false\n---\nOPTED OUT\n");
	put(join(folder, "body-only.md"), "omp: true\nNOT FRONTMATTER\n");
	put(join(folder, "nested-key.md"), "---\nmetadata:\n  omp: true\n---\nNESTED KEY\n");
	put(join(folder, "nested/file.md"), "---\nomp: true\n---\nNOT DIRECT\n");
	put(join(folder, "not-markdown.txt"), "---\nomp: true\n---\nNOT MARKDOWN\n");
	assert.equal(sent(at),
		"base\n<rules>\nThe owner's rules for this project; they bind like its context files.\n\nPROJECT\n\nLINKED\n\nCRLF\n</rules>");
	assert.equal(sent(at, TASK),
		"base\n<rules>\nThe owner's rules for this project; they bind like its context files.\n\nPROJECT\n\nLINKED\n</rules>");
});

test("a folder without rules leaves the prompt as it was", (t) => {
	assert.equal(sent(project(t)), "base");
});

test("the session keeps the rules it first read for a folder", async (t) => {
	const { home, cwd } = project(t, { ".claude/rules/r.md": "STARTING RULE\n" });
	const savedHome = process.env.HOME;
	process.env.HOME = home;
	const from = process.cwd();
	process.chdir(cwd);
	t.after(() => {
		process.chdir(from);
		if (savedHome === undefined) delete process.env.HOME;
		else process.env.HOME = savedHome;
	});
	let start;
	engineSync({ logger: { error: () => {} }, pi: {}, registerMessageRenderer: () => {}, on: (event, handler) => { if (event === "before_agent_start") start = handler; } });
	const sessionManager = { getSessionId: () => "s" };
	const prompt = async (folder) => (await start({ systemPrompt: ["base"] }, { cwd: folder, agent: MAIN, sessionManager })).systemPrompt.join("\n");
	assert.match(await prompt(cwd), /\nSTARTING RULE\n/);
	put(join(cwd, ".claude/rules/r.md"), "EDITED RULE\n");
	assert.match(await prompt(cwd), /\nSTARTING RULE\n/);
	assert.doesNotMatch(await prompt(cwd), /EDITED RULE/);
	const child = join(cwd, "child");
	mkdirSync(child);
	assert.match(await prompt(child), /\nEDITED RULE\n/);
});
