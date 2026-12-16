// Unit tests for the web UI's pure helpers. Run with `node --test`, or via
// `go test ./internal/web/` which runs them when Node is installed.
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  shortPath, projectName, shortAuthor, groupByProject, ago, ageTier, countdown,
  tokens, plural, fuzzyScore, fuzzyFilter, keyName, moveTarget, dropTarget,
  gridMove, listMove, recapToMarkdown, toggleToken, isFilterQuery, leftoverLabel,
  glyphs, stateLabels, agoText,
} from "../static/lib.js";

const NOW = Date.parse("2026-12-16T12:00:00Z");

test("shortPath folds a home folder into ~ and leaves other references alone", () => {
  assert.equal(shortPath("/Users/cj/code/herd"), "~/code/herd");
  assert.equal(shortPath("/home/cj/code/herd/"), "~/code/herd/");
  assert.equal(shortPath("/Users/cj"), "~");
  assert.equal(shortPath("gantry-ops"), "gantry-ops");
  assert.equal(shortPath("  "), "");
  assert.equal(shortPath(undefined), "");
});

test("projectName takes the last segment of paths and git URLs", () => {
  assert.equal(projectName("/Users/cj/code/gantry/"), "gantry");
  assert.equal(projectName("git@github.com:org/repo.git"), "repo");
  assert.equal(projectName("gantry-ops"), "gantry-ops");
  assert.equal(projectName(""), "");
});

test("shortAuthor names tools briefly", () => {
  assert.equal(shortAuthor("tool:claude-code"), "claude");
  assert.equal(shortAuthor("tool:codex"), "codex");
  assert.equal(shortAuthor("you"), "you");
  assert.equal(shortAuthor(""), "");
});

test("groupByProject keeps first-seen order, puts pinned first and General last", () => {
  const items = [
    { t: "a", repo: "/r/one" }, { t: "b", repo: "" }, { t: "c", repo: "/r/two/" },
    { t: "d", repo: "/r/one" }, { t: "e", repo: "/r/two" },
  ];
  const groups = groupByProject(items, (i) => i.repo, (p) => p === "/r/two");
  assert.deepEqual(groups.map((g) => g.name), ["two", "one", "General"]);
  assert.deepEqual(groups[0].items.map((i) => i.t), ["c", "e"]);
  assert.deepEqual(groups[1].items.map((i) => i.t), ["a", "d"]);
  assert.equal(groups[2].path, "");
  assert.deepEqual(groupByProject([], (i) => i), []);
});

test("ago and ageTier describe time calmly", () => {
  assert.equal(ago("2026-12-16T11:59:40Z", NOW), "now");
  assert.equal(ago("2026-12-16T11:15:00Z", NOW), "45m");
  assert.equal(ago("2026-12-15T12:00:00Z", NOW), "24h");
  assert.equal(ago("2026-12-06T12:00:00Z", NOW), "10d");
  assert.equal(ago("0001-01-01T00:00:00Z", NOW), "");
  assert.equal(ago("", NOW), "");
  assert.equal(ageTier("2026-12-16T10:00:00Z", NOW), "fresh");
  assert.equal(ageTier("2026-12-15T10:00:00Z", NOW), "recent");
  assert.equal(ageTier("2026-12-12T10:00:00Z", NOW), "aging");
  assert.equal(ageTier("2026-12-01T10:00:00Z", NOW), "stale");
  assert.equal(ageTier("2026-10-01T10:00:00Z", NOW), "old");
  assert.equal(ageTier("2026-10-01T10:00:00Z", NOW, true), "");
});

test("countdown, tokens and plural format numbers", () => {
  assert.equal(countdown(0), "time's up");
  assert.equal(countdown(-5), "time's up");
  assert.equal(countdown(65), "1:05");
  assert.equal(countdown(3725), "1:02:05");
  assert.equal(tokens(950), "950");
  assert.equal(tokens(12_400), "12k");
  assert.equal(tokens(1_000_000), "1M");
  assert.equal(tokens(1_550_000), "1.6M");
  assert.equal(tokens(12_000_000), "12M");
  assert.equal(plural(1, "loose end"), "1 loose end");
  assert.equal(plural(3, "loose end"), "3 loose ends");
});

test("fuzzyScore matches subsequences and prefers tight, early, word-start matches", () => {
  assert.equal(fuzzyScore("", "anything"), 0);
  assert.equal(fuzzyScore("xyz", "price tracker"), null);
  assert.ok(fuzzyScore("ptr", "price tracker") !== null);
  assert.ok(fuzzyScore("track", "price tracker") > fuzzyScore("track", "the rack of trees"));
  assert.ok(fuzzyScore("gan", "gantry ops") > fuzzyScore("gan", "organ"));
  assert.ok(fuzzyScore("PRICE", "price tracker") !== null, "case-insensitive");
});

test("fuzzyFilter ranks and keeps only matches", () => {
  const list = ["Turntable wiki page", "Price tracker spike", "Gantry ops API skeleton"];
  assert.deepEqual(fuzzyFilter(list, "ops", (s) => s), ["Gantry ops API skeleton"]);
  assert.deepEqual(fuzzyFilter(list, "", (s) => s), list);
  assert.equal(fuzzyFilter(list, "zzz", (s) => s).length, 0);
});

test("keyName normalises keyboard events", () => {
  assert.equal(keyName({ key: "k", metaKey: true }), "mod+k");
  assert.equal(keyName({ key: "K", ctrlKey: true, shiftKey: true }), "mod+K");
  assert.equal(keyName({ key: "j" }), "j");
  assert.equal(keyName({ key: "?" , shiftKey: true }), "?");
  assert.equal(keyName({ key: ">", shiftKey: true }), ">");
  assert.equal(keyName({ key: "ArrowRight", shiftKey: true }), "shift+ArrowRight");
  assert.equal(keyName({ key: "Enter", altKey: true }), "alt+Enter");
  assert.equal(keyName({ key: "Escape" }), "Escape");
});

test("moveTarget follows the board's columns like the TUI", () => {
  assert.equal(moveTarget("todo", 1), "moving");
  assert.equal(moveTarget("doing", 1), "done");
  assert.equal(moveTarget("done", 1), "");
  assert.equal(moveTarget("doing", -1), "going_cold");
  assert.equal(moveTarget("done", -1), "captured");
  assert.equal(moveTarget("todo", -1), "");
});

test("dropTarget allows only the moves a column change means", () => {
  assert.equal(dropTarget("todo", "doing"), "moving");
  assert.equal(dropTarget("doing", "done"), "done");
  assert.equal(dropTarget("doing", "todo"), "going_cold");
  assert.equal(dropTarget("done", "todo"), "captured");
  assert.equal(dropTarget("todo", "done"), "");
  assert.equal(dropTarget("done", "doing"), "");
  assert.equal(dropTarget("doing", "doing"), "");
});

test("gridMove walks the board and skips empty columns", () => {
  const cols = [["a", "b", "c"], [], ["d"]];
  assert.deepEqual(gridMove(cols, { col: 0, row: 0 }, "down"), { col: 0, row: 1 });
  assert.deepEqual(gridMove(cols, { col: 0, row: 2 }, "down"), { col: 0, row: 2 });
  assert.deepEqual(gridMove(cols, { col: 0, row: 0 }, "up"), { col: 0, row: 0 });
  assert.deepEqual(gridMove(cols, { col: 0, row: 2 }, "right"), { col: 2, row: 0 });
  assert.deepEqual(gridMove(cols, { col: 2, row: 0 }, "left"), { col: 0, row: 0 });
  assert.deepEqual(gridMove(cols, { col: 2, row: 0 }, "right"), { col: 2, row: 0 });
  assert.deepEqual(gridMove(cols, { col: 0, row: 1 }, "end"), { col: 0, row: 2 });
  assert.deepEqual(gridMove(cols, { col: 0, row: 2 }, "home"), { col: 0, row: 0 });
  assert.deepEqual(gridMove([[], [], []], { col: 1, row: 0 }, "down"), { col: 1, row: 0 });
});

test("listMove clamps", () => {
  assert.equal(listMove(5, 0, "down"), 1);
  assert.equal(listMove(5, 4, "down"), 4);
  assert.equal(listMove(5, 0, "up"), 0);
  assert.equal(listMove(5, 2, "home"), 0);
  assert.equal(listMove(5, 2, "end"), 4);
  assert.equal(listMove(0, 0, "down"), 0);
});

test("recapToMarkdown leads with wins and writes the table", () => {
  const md = recapToMarkdown({
    from: "2026-12-14T00:00:00Z", by: "project",
    wins: ["Shipped it"], let_go: null, went_cold: ["Bench"],
    rows: [{ name: "herd", moved: 3, done: 1, added: 10, removed: 2, tokens: 0 }],
    total: { name: "Total", moved: 3, done: 1, added: 10, removed: 2, tokens: 1500 },
  });
  assert.match(md, /^# Week of 14 Dec 2026/);
  assert.match(md, /## Wins\n- Shipped it/);
  assert.doesNotMatch(md, /Let go/);
  assert.match(md, /\| herd \| 3 \| 1 \| \+10 −2 \| — \|/);
  assert.match(md, /\| \*\*Total\*\* \| 3 \| 1 \| \+10 −2 \| 1k \|/);
});

test("toggleToken adds and removes search filters", () => {
  assert.equal(toggleToken("", "is:plan"), "is:plan");
  assert.equal(toggleToken("api is:plan", "is:plan"), "api");
  assert.equal(toggleToken("api", "repo:"), "api repo:");
  assert.equal(toggleToken("api repo:herd", "repo:"), "api repo:herd repo:");
});

test("isFilterQuery spots the search syntax the server understands", () => {
  assert.equal(isFilterQuery("price"), false);
  assert.equal(isFilterQuery("is:plan"), true);
  assert.equal(isFilterQuery("api repo:herd"), true);
  assert.equal(isFilterQuery("#bug"), true);
});

test("every state has a glyph and a label, and loose ends have readable names", () => {
  for (const s of ["captured", "planned", "moving", "needs_you", "going_cold", "parked", "done", "dropped"]) {
    assert.ok(glyphs[s], s);
    assert.ok(stateLabels[s], s);
  }
  assert.equal(leftoverLabel({ kind: "merged_worktree" }), "merged worktree");
  assert.equal(leftoverLabel({ kind: "old_stash" }), "old stash");
  assert.equal(leftoverLabel({ kind: "", count: 1 }), "1 event");
  assert.equal(leftoverLabel({ kind: "", count: 3 }), "3 events");
});

test("agoText reads as a phrase", () => {
  const now = Date.parse("2026-11-25T10:00:00Z");
  assert.equal(agoText("2026-11-25T09:59:40Z", now), "just now");
  assert.equal(agoText("2026-11-25T09:15:00Z", now), "45m ago");
  assert.equal(agoText("", now), "");
});
