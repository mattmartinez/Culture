import assert from "node:assert/strict";
import { test } from "node:test";
import { describeLink } from "../static/link.js";

const now = Date.parse("2026-12-24T09:00:00Z");
const fresh = { now, receivedAt: now - 3000, dataAt: now - 3000, refreshMs: 5000, droppedAt: 0, problem: "" };

test("one late update is still live", () => {
	assert.equal(describeLink({ ...fresh, receivedAt: now - 9000 }).state, "live");
});

test("two missed updates make the picture stale and show its age", () => {
	const link = describeLink({ ...fresh, receivedAt: now - 14000 });
	assert.equal(link.state, "stale");
	assert.equal(link.label, "14s old");
	assert.match(link.note, /^No update for 14s\. This is the cluster at /);
});

test("a dropped stream is stale before the next update is due", () => {
	assert.equal(describeLink({ ...fresh, droppedAt: now - 1000 }).state, "live");
	const link = describeLink({ ...fresh, droppedAt: now - 3000 });
	assert.equal(link.state, "stale");
	assert.match(link.note, /^Lost contact with Culture\./);
});

test("an unreachable cluster is stale at once and says why", () => {
	const link = describeLink({ ...fresh, problem: "read nodes: connection refused" });
	assert.equal(link.state, "stale");
	assert.match(link.note, /read nodes: connection refused/);
});

test("a problem with an older snapshot age shows the real age", () => {
	const link = describeLink({ ...fresh, receivedAt: now - 300_000, dataAt: now - 300_000, problem: "connection refused" });
	assert.equal(link.state, "stale");
	assert.equal(link.label, "5m old");
});

test("a cluster that never answered is not called live", () => {
	const never = { ...fresh, receivedAt: 0, dataAt: 0 };
	assert.deepEqual(describeLink(never), { state: "connecting", label: "Connecting", note: "" });
	assert.equal(describeLink({ ...never, problem: "no route to host" }).note, "Can't read the cluster. no route to host.");
});
