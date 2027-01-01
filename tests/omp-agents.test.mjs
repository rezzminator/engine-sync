import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";

import { mirrorAgents, translate } from "../plugins/engine-sync/omp/agents.ts";

const put = (path, text) => {
	mkdirSync(dirname(path), { recursive: true });
	writeFileSync(path, text);
};
const agent = (name) => `---\nname: ${name}\ndescription: Does ${name}.\n---\nBody of ${name}.\n`;

/** A home with a project in it, holding the files given as path → text. */
const project = (t, files) => {
	const home = realpathSync(mkdtempSync(join(tmpdir(), "agents-")));
	t.after(() => rmSync(home, { recursive: true, force: true }));
	const cwd = join(home, "app");
	mkdirSync(cwd);
	for (const [path, text] of Object.entries(files)) put(join(cwd, path), text);
	const to = join(cwd, ".omp/agents");
	return { home, cwd, copies: () => (existsSync(to) ? readdirSync(to).filter((name) => name.endsWith(".md")).sort() : []), copy: (name) => readFileSync(join(to, name), "utf8") };
};

test("an agent gets omp's tool names and effort key, and keeps its name, description and body", () => {
	const copy = translate(
		"---\n# a note\nname: walker\ndescription: |\n  Walks: every page.\n\n  Twice.\ncolor: red\nmodel: opus\neffort: high\ntools: Read, Bash(git log:*, ls), Agent, Skill, WebSearch, mcp__handoff-compaction__look_back\nvisibility:\n    include: [x]\n---\n\n# Walk\n---\nmodel: kept\n",
	);
	assert.match(copy, /^---\n# Made by engine-sync/);
	assert.match(copy, /\nname: walker\ndescription: \|\n {2}Walks: every page\.\n\n {2}Twice\.\ntools: read, bash, task, web_search, look_back\nmodel: opus\nthinkingLevel: high\n---\n\n# Walk\n---\nmodel: kept\n$/);
	assert.doesNotMatch(copy, /color|visibility|include/);
});

test("a tool list may stand one a line; no list and an inherited model stay unsaid", () => {
	assert.match(translate("---\nname: a\ndescription: b\ntools:\n  - Read\n  - \"Edit\"\n---\n"), /\ntools: read, edit\n/);
	assert.doesNotMatch(translate("---\nname: a\ndescription: b\nmodel: inherit\n---\n"), /tools|model/);
	assert.equal(translate("# A readme\n"), undefined);
});

test("copies follow the project's agents from any folder in it, and stay out of git", (t) => {
	const { home, cwd, copies, copy } = project(t, { ".claude/agents/a.md": agent("a"), ".claude/agents/b.md": agent("b"), "src/deep/x": "" });
	mirrorAgents(join(cwd, "src/deep"), home);
	assert.deepEqual(copies(), ["a.md", "b.md"]);
	assert.match(readFileSync(join(cwd, ".omp/agents/.gitignore"), "utf8"), /\n\/\.gitignore\n\/a\.md\n\/b\.md\n$/);
	put(join(cwd, ".claude/agents/a.md"), agent("a").replace("Body", "New body"));
	rmSync(join(cwd, ".claude/agents/b.md"));
	mirrorAgents(cwd, home);
	assert.deepEqual(copies(), ["a.md"]);
	assert.match(copy("a.md"), /New body/);
	rmSync(join(cwd, ".claude"), { recursive: true });
	mirrorAgents(cwd, home);
	assert.deepEqual(copies(), []);
});

test("a file of the project's own in .omp/agents is never touched", (t) => {
	const { home, cwd, copies, copy } = project(t, { ".claude/agents/a.md": agent("a"), ".omp/agents/a.md": "own a", ".omp/agents/z.md": "own z", ".omp/agents/.gitignore": "own\n" });
	put(join(cwd, ".claude/agents/b.md"), agent("b"));
	mirrorAgents(cwd, home);
	assert.deepEqual(copies(), ["a.md", "b.md", "z.md"]);
	assert.equal(copy("a.md"), "own a");
	assert.equal(copy("z.md"), "own z");
	assert.equal(copy(".gitignore"), "own\n");
});

test("nothing of the home's own folder or linked in from outside comes along", (t) => {
	const { home, cwd, copies } = project(t, { ".claude/agents/a.md": agent("a") });
	put(join(home, ".claude/agents/global.md"), agent("global"));
	symlinkSync(join(home, ".claude/agents/global.md"), join(cwd, ".claude/agents/global.md"));
	symlinkSync(join(home, "gone.md"), join(cwd, ".claude/agents/gone.md"));
	mirrorAgents(cwd, home);
	assert.deepEqual(copies(), ["a.md"]);
	mkdirSync(join(home, "bare"));
	mirrorAgents(join(home, "bare"), home);
	mirrorAgents(home, home);
	assert.equal(existsSync(join(home, ".omp")), false);
});

test("a project that turned Claude Code's commands or skills off in omp gets no agents", (t) => {
	const { home, cwd, copies } = project(t, { ".claude/agents/a.md": agent("a") });
	mirrorAgents(cwd, home);
	assert.deepEqual(copies(), ["a.md"]);
	put(join(cwd, ".omp/config.yml"), "commands:\n  enableClaudeProject: false\n");
	mirrorAgents(cwd, home);
	assert.deepEqual(copies(), []);
});
