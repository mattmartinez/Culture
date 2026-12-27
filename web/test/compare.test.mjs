import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { findNewLines, levelOf } from "../static/compare.js";

const engine = await WebAssembly.compile(readFileSync(new URL("../static/vendor/bloodtrail-0.1.3.wasm", import.meta.url)));
const start = Date.parse("2026-12-24T09:00:00Z");

const log = (texts) => texts.map((text, i) => ({ at: new Date(start + i * 1000).toISOString(), text }));
const steady = (count) => Array.from({ length: count }, (_, i) => `info handled ${100 + ((i * 37) % 240)} requests p95=${11 + (i % 9)}.${i % 10}ms`);
const textsOf = (result) => result.lines.map((l) => l.text);

test("only the lines that lead to the crash are new, and problems come first", async () => {
	const suspect = log([...steady(60), "info export started rows=1840221", "warn buffer grew to 148 MiB", "warn buffer grew to 210 MiB", "fatal out of memory"]);
	const result = await findNewLines(engine, suspect, [log(steady(300))]);
	assert.deepEqual(textsOf(result), ["fatal out of memory", "warn buffer grew to 210 MiB", "info export started rows=1840221"]);
	assert.deepEqual(result.lines.map((l) => [l.number, l.count, l.isProblem]), [[64, 1, true], [63, 2, true], [61, 1, false]]);
	assert.equal(result.lines[0].at, suspect[63].at);
});

test("a line that any healthy part prints is not new", async () => {
	const suspect = log(["info listening on :8080", ...steady(30)]);
	const result = await findNewLines(engine, suspect, [log(steady(200)), log(["info listening on :8080", ...steady(200)])]);
	assert.deepEqual(result, { lines: [], hidden: 0 });
});

test("a measurement that differs on every line is not new", async () => {
	const probe = (values) => log(values.map((v) => `icmp=0%/${v}ms gateway=0% dns=OK`));
	const range = (from) => Array.from({ length: 80 }, (_, i) => (from + i * 0.013).toFixed(3));
	const result = await findNewLines(engine, probe([...range(9), "18.816"]), [probe(range(12))]);
	assert.deepEqual(textsOf(result), []);
});

test("JSON lines show their message", async () => {
	const json = (level, msg, extra) => JSON.stringify({ level, msg, ...extra });
	const suspect = log([...Array(20).fill(json("info", "synced")), json("error", "update failed", { error: "disk full" }), json("info", undefined, { event: "speaker stopped" })]);
	const result = await findNewLines(engine, suspect, [log(Array(50).fill(json("info", "synced")))]);
	assert.deepEqual(textsOf(result), ["update failed. disk full", "speaker stopped"]);
	assert.deepEqual(result.lines.map((l) => l.isProblem), [true, false]);
});

test("a long list is cut and says how much is hidden", async () => {
	const words = ["alpha", "bravo", "carbon", "delta", "ember", "falcon", "granite", "harbor", "indigo", "jasper", "kernel", "lumen", "meadow", "nectar", "onyx"];
	const result = await findNewLines(engine, log(words.map((w) => `${w} module loaded from ${w} registry`)), [log(steady(50))]);
	assert.equal(result.lines.length, 12);
	assert.ok(result.hidden > 0);
});

test("an empty log is a problem and not an all-clear", async () => {
	const result = await findNewLines(engine, log(["fatal out of memory"]), [[]]);
	assert.match(result.problem, /no log records/);
});

test("levels are found in common formats", () => {
	for (const [text, level] of [
		["E1220 00:39:18.559944       1 reflector.go:200] \"Failed to watch\"", "error"],
		["2026-12-24T09:00:00Z warn  checkout: buffer grew", "warn"],
		["[ERROR] plugin/kubernetes: Failed to watch", "error"],
		["09:00:00.123 [main] ERROR com.example.Shop - no stock", "error"],
		["time=2026-12-24T09:00:00Z level=warning msg=slow", "warning"],
		["Error: listen EADDRINUSE", "error"],
		["This error came from a callback", undefined],
		["GET /info 200", undefined],
		["{\"msg\":\"error count is 0\",\"level\":\"info\"}", undefined],
	]) {
		assert.equal(levelOf(text), level, text);
	}
});
