// Run: node --test tests/omp-commands.test.mjs
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test from "node:test";

import { expand } from "../plugins/engine-sync/omp/commands.ts";

const project = (t, files) => {
	const root = mkdtempSync(join(tmpdir(), "omp-commands-"));
	t.after(() => rmSync(root, { recursive: true, force: true }));
	for (const [path, text] of Object.entries(files)) {
		mkdirSync(dirname(join(root, path)), { recursive: true });
		writeFileSync(join(root, path), text);
	}
	return root;
};
const DOCKER = "---\ndescription: d\n---\nRun `docker ps --format '{{.Names}}'` on $1, all: $ARGUMENTS\n";

test("a command with a docker format string keeps it and gets its arguments", (t) => {
	const cwd = project(t, { ".claude/commands/prod/look.md": DOCKER });
	const whole = "Run `docker ps --format '{{.Names}}'` on web, all: web two";
	assert.equal(expand("/look web two", cwd), whole);
	assert.equal(expand("/prod:look web two", cwd), whole);
	assert.equal(expand("/look", cwd), "Run `docker ps --format '{{.Names}}'` on , all: ");
});

test("arguments a command has no place for follow it, dollar signs as typed", (t) => {
	const cwd = project(t, { ".claude/commands/a.md": "See {#bucket}", ".claude/commands/b.md": "{{.X}} $ARGUMENTS" });
	assert.equal(expand("/a $& now", cwd), "See {#bucket}\n\n$& now");
	assert.equal(expand("/b $& now", cwd), "{{.X}} $& now");
});

test("what omp expands right itself is left to it", (t) => {
	const files = { ".claude/commands/plain.md": "Do $ARGUMENTS", ".claude/commands/look.md": DOCKER };
	const cwd = project(t, files);
	for (const typed of ["/plain x", "/other", "look", "see /look"]) assert.equal(expand(typed, cwd), undefined);
	assert.equal(expand("/look", project(t, { ...files, ".omp/config.yml": "commands:\n  enableClaudeProject: false\n" })), undefined);
	assert.equal(expand("/look", project(t, {})), undefined);
});
