import assert from "node:assert/strict";
import { test } from "node:test";
import { Link, describeLink } from "../static/link.js";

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

test("a cluster that stays down never looks live between two attempts", (t) => {
	let source;
	globalThis.EventSource = class extends EventTarget {
		constructor() {
			super();
			source = this;
		}
		say(type, data) {
			this.dispatchEvent(new MessageEvent(type, { data: JSON.stringify(data) }));
		}
	};
	t.after(() => delete globalThis.EventSource);

	const snapshots = [];
	const states = [];
	const link = new Link({ onSnapshot: (snap) => snapshots.push(snap.updatedAt), onChange: () => states.push(link.describe().state) });
	link.open("/api/stream");
	source.say("snapshot", { updatedAt: "2026-12-24T09:00:00Z" });
	for (const ageSec of [5, 15, 25]) {
		source.say("snapshot", { updatedAt: "2026-12-24T09:00:00Z" });
		source.say("problem", { error: "connection refused", ageSec });
	}
	source.say("snapshot", { updatedAt: "2026-12-24T09:00:35Z" });
	assert.deepEqual(states, ["live", "stale", "stale", "stale", "live"]);
	assert.deepEqual(snapshots, ["2026-12-24T09:00:00Z", "2026-12-24T09:00:35Z"]);
});
