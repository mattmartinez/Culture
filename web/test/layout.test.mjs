import assert from "node:assert/strict";
import { test } from "node:test";
import { hashUnit, PLATELET_NAME, Places } from "../static/layout.js";

const { abs, hypot, max, min } = Math;

function pod(ns, name, mem, mode = 0) {
	const id = `${ns}/${name}`;
	return { id, ns, name, mode, memBytes: mem * 1048576, vr: hashUnit(id, 97) };
}

function node(name, pods, extra = {}) {
	return { id: name, name, pods, ...extra };
}

const smallCluster = () => [
	pod("shop", "shop", 250),
	pod("cert-manager", "cainjector", 60),
	pod("cert-manager", "cert-manager", 45),
	pod("cert-manager", "webhook", 22),
	pod("default", "search", 181),
	pod("default", "probe", 24),
	pod("kube-system", "coredns", 30),
	pod("kube-system", "metrics-server", 40),
	pod("kube-system", "traefik", 139),
	pod("metallb-system", "controller", 40),
	pod("metallb-system", "speaker", 45),
	pod("wiki", "wiki", 120),
	pod("database", "database", 290),
];

// A copy of the workload "api", which gets a new version in these tests.
const copy = (name, extra = {}) => ({ ...pod("shop", name, 90), ownerKind: "Deployment", ownerName: "api", ...extra });

const starting = { mode: 1, memBytes: null };

// Settles the small cluster with some copies of "api" and returns its pods by name.
function settleCopies(places, ...copies) {
	const n = node("n1", [...smallCluster(), ...copies]);
	places.settle([n], true);
	assertNoOverlap(n.pods);
	return new Map(n.pods.map((p) => [p.name, p]));
}

const isNear = (a, b) => hypot(a.x - b.x, a.y - b.y) < 0.4 * min(a.r, b.r);
const touches = (a, b) => hypot(a.x - b.x, a.y - b.y) < a.r + b.r;

const manyPods = (count, name) => Array.from({ length: count }, (_, i) => pod(`team-${i % 4}`, `${name}-${i}`, 20 + i));

function moves(before, after) {
	const was = new Map(before.map((p) => [p.id, p]));
	return after.filter((p) => was.has(p.id)).map((p) => hypot(p.x - was.get(p.id).x, p.y - was.get(p.id).y) / p.r);
}

function assertNoOverlap(items) {
	for (const a of items) {
		for (const b of items) {
			if (a.id >= b.id || a.mother === b || b.mother === a) continue;
			assert.ok(hypot(a.x - b.x, a.y - b.y) > a.r + b.r - 0.005, `${a.id} covers ${b.id}`);
		}
	}
}

test("a pod that starts to fail barely moves its neighbors", () => {
	const places = new Places();
	const before = [node("n1", smallCluster())];
	places.settle(before, true);
	const after = [node("n1", smallCluster().map((p) => (p.name === "database" ? { ...p, mode: 2 } : p)))];
	places.settle(after, true);
	assert.ok(Math.max(...moves(before[0].pods, after[0].pods)) < 0.4);
	assertNoOverlap(after[0].pods);
});

test("a day of short jobs leaves every other pod in place", () => {
	const places = new Places();
	const first = [node("n1", smallCluster())];
	places.settle(first, true);
	let last = first;
	for (let run = 0; run < 288; run++) {
		places.settle([node("n1", [...smallCluster(), pod("default", `healthcheck-${run}`, 5, 1)])], true);
		last = [node("n1", smallCluster())];
		places.settle(last, true);
	}
	assert.ok(Math.max(...moves(first[0].pods, last[0].pods)) < 0.4);
	assertNoOverlap(last[0].pods);
});

test("a new pod starts beside its own namespace and covers nothing", () => {
	const places = new Places();
	places.settle([node("n1", smallCluster())], true);
	const next = node("n1", [...smallCluster(), pod("metallb-system", "speaker-2", 45)]);
	places.settle([next], true);
	const added = next.pods.at(-1);
	const nearest = next.pods.slice(0, -1).toSorted((a, b) => hypot(a.x - added.x, a.y - added.y) - hypot(b.x - added.x, b.y - added.y));
	assert.ok(nearest.slice(0, 5).some((p) => p.ns === "metallb-system"));
	assertNoOverlap(next.pods);
});

test("nodes keep their places when their pod counts change order", () => {
	const places = new Places();
	const at = (counts) => {
		const nodes = Object.entries(counts)
			.sort((a, b) => b[1] - a[1])
			.map(([name, count]) => node(name, manyPods(count, name)));
		places.settle(nodes, true);
		places.layout(nodes, [], 1200, 600, false);
		return Object.fromEntries(nodes.map((n) => [n.id, [n.x, n.y, n.r]]));
	};
	assert.deepEqual(at({ a: 12, b: 10, c: 8 }), at({ a: 9, b: 10, c: 14 }));
	assert.deepEqual(at({ a: 12, b: 10, c: 8 }), at({ a: 12, b: 10, c: 8 }));
});

test("pods that wait for a node push no real node aside", () => {
	for (const count of [1, 3, 7, 12]) {
		const places = new Places();
		const draw = (waiting) => {
			const nodes = Array.from({ length: count }, (_, i) => node(`node-${i}`, manyPods(10, `n${i}`)));
			if (waiting) nodes.push(node("unscheduled", manyPods(2, "waiting"), { virtualGroup: true }));
			places.settle(nodes, true);
			places.layout(nodes, [], 1200, 600, false);
			return nodes;
		};
		const alone = draw(false);
		const together = draw(true);
		assert.deepEqual(together.slice(0, count).map((n) => [n.x, n.y, n.r]), alone.map((n) => [n.x, n.y, n.r]));
		assertNoOverlap(together);
	}
});

test("a large field barely moves when one node joins or leaves", () => {
	const places = new Places();
	const draw = (names) => {
		const nodes = names.map((name) => node(name, manyPods(20, name)));
		places.settle(nodes, true);
		places.layout(nodes, [], 1200, 600, false);
		return new Map(nodes.map((n) => [n.id, n]));
	};
	const names = Array.from({ length: 20 }, (_, i) => `node-${i}`);
	const before = draw(names);
	for (const after of [draw([...names, "node-new"]), draw(names.filter((n) => n !== "node-7"))]) {
		const shifts = [...before.values()].filter((n) => after.has(n.id)).map((n) => hypot(n.x - after.get(n.id).x, n.y - after.get(n.id).y) / n.r);
		assert.ok(shifts.toSorted((a, b) => a - b)[shifts.length >> 1] < 0.7, `median shift ${shifts.toSorted((a, b) => a - b)[shifts.length >> 1]}`);
		assertNoOverlap([...after.values()]);
	}
});

test("a rollout divides each old cell, and the new one takes over its place", () => {
	const places = new Places();
	const draw = (...copies) => settleCopies(places, ...copies);
	const old = { outdated: true };

	const before = draw(copy("a1"), copy("a2"));
	let now = draw(copy("a1", old), copy("a2", old), copy("b1", starting));
	assert.equal(now.get("b1").mother.name, "a1");
	assert.ok(touches(now.get("b1"), now.get("a1")));
	assert.ok(isNear(now.get("a1"), before.get("a1")), "the old cell moved");

	// Kubernetes may stop another old pod than the one that divided.
	now = draw(copy("a1", old), copy("a2", { ...old, mode: 3 }), copy("b1"), copy("b2", starting));
	assert.equal(now.get("b1").mother.name, "a1");
	assert.equal(now.get("b2").mother.name, "a2");

	now = draw(copy("a1", { ...old, mode: 3 }), copy("b1", { memBytes: 1048576 }), copy("b2"));
	assert.ok(touches(now.get("b1"), now.get("a1")), "the pair came apart when the new cell got its real size");
	assert.equal(now.get("b2").mother, null);
	assert.ok(isNear(now.get("b2"), before.get("a2")), "the new cell did not take over the place");

	now = draw(copy("b1"), copy("b2"));
	assert.ok(isNear(now.get("b1"), before.get("a1")), "the new cell did not take over the place");
	assert.ok(isNear(now.get("b2"), before.get("a2")), "the new cell left the place again");
});

test("playback divides the cell where the reader knows it", () => {
	const places = new Places();
	const draw = (...copies) => settleCopies(places, ...copies);
	const old = { createdAt: "2026-12-01T09:00:00Z" };
	const young = { createdAt: "2026-12-24T09:00:00Z" };
	const live = draw(copy("b1", young)).get("b1");
	const rollout = () => {
		const now = draw(copy("a1", { ...old, outdated: true }), copy("b1", { ...young, ...starting }));
		assert.equal(now.get("b1").mother?.name, "a1");
		assert.ok(touches(now.get("b1"), now.get("a1")));
		assert.ok(isNear(now.get("a1"), live), "the old cell is somewhere else");
		assert.ok(isNear(draw(copy("b1", young)).get("b1"), live), "the new cell did not come back");
	};
	rollout();
	assert.ok(isNear(draw(copy("a1", old)).get("a1"), live));
	rollout();
});

test("playback into the middle of a rollout pairs only the cells that change", () => {
	const places = new Places();
	const old = { createdAt: "2026-12-01T09:00:00Z", outdated: true };
	const young = (minute) => ({ createdAt: `2026-12-24T09:0${minute}:00Z` });
	settleCopies(places, ...[1, 2, 3, 4].map((i) => copy(`b${i}`, young(i))));
	const mothers = (...copies) => [...settleCopies(places, ...copies).values()].filter((p) => p.mother).map((p) => `${p.name} from ${p.mother.name}`);
	const ready = [copy("b1", young(1)), copy("b2", young(2))];
	assert.deepEqual(mothers(...ready, copy("b3", { ...young(3), ...starting }), copy("a3", old), copy("a4", old)), ["b3 from a3"]);
	assert.deepEqual(mothers(...ready, copy("b3", young(3)), copy("a4", { ...old, mode: 3 }), copy("b4", { ...young(4), ...starting })), ["b4 from a4"]);
});

test("a page that opens while an old cell fades pairs it with the newest one", () => {
	const old = { createdAt: "2026-12-01T09:00:00Z", outdated: true, mode: 3 };
	const young = (minute) => ({ createdAt: `2026-12-24T09:0${minute}:00Z` });
	const now = settleCopies(new Places(), copy("b1", young(1)), copy("b3", young(3)), copy("b2", young(2)), copy("a3", old));
	assert.equal(now.get("a3").daughter?.name, "b3");
});

test("an old version that comes back during a rollout moves no new cell", () => {
	const places = new Places();
	const young = { createdAt: "2026-12-24T09:00:00Z", ...starting };
	settleCopies(places, copy("b1", young));
	const now = settleCopies(places, copy("b1", young), copy("a2", { createdAt: "2026-12-24T09:01:00Z", outdated: true }));
	assert.equal(now.get("b1").mother, null);
});

test("going back in time pairs cells that were on the field together", () => {
	const places = new Places();
	const old = copy("a1", { createdAt: "2026-12-01T09:00:00Z", outdated: true });
	const young = (extra) => copy("b1", { createdAt: "2026-12-24T09:00:00Z", ...extra });
	const draw = (isRewind, extra) => {
		const n = node("n1", [...smallCluster(), { ...old }, young(extra)]);
		places.settle([n], true, isRewind);
		return n.pods.slice(-2);
	};
	const [before] = draw(false);
	assert.equal(draw(false, starting)[1].mother, null);
	const [mother, daughter] = draw(true, starting);
	assert.equal(daughter.mother, mother);
	assert.ok(touches(mother, daughter));
	assert.ok(isNear(mother, before), "the old cell moved");
});

test("playback on a copy leaves the live arrangement as it was", () => {
	const names = (count) => Array.from({ length: count }, (_, i) => `node-${i}`);
	const draw = (places, nodeNames, version, jobCount = 3) => {
		const nodes = nodeNames.map((name) => node(name, [...manyPods(10, name), copy(`${name}-${version}`)]));
		const platelets = jobs(jobCount);
		places.settle(nodes, true);
		places.layout(nodes, platelets, 1200, 600, false);
		return [...nodes, ...nodes.flatMap((n) => n.pods), ...platelets].map(({ x, y }) => [x, y]);
	};
	// A rollout can happen while somebody watches the past, so live can come back as version "c".
	for (const [count, version] of [[2, "b"], [9, "b"], [2, "c"]]) {
		const [live, untouched] = [new Places(), new Places()];
		for (const places of [live, untouched]) draw(places, names(count), "b");
		assert.deepEqual(draw(live.copy(), names(count), "b"), draw(untouched.copy(), names(count), "b"));

		const playback = live.copy();
		draw(playback, ["old", ...names(count).slice(1)], "a", 7);
		draw(playback, ["old", ...names(12)], "a", 1);
		assert.deepEqual(draw(live, names(count), version), draw(untouched, names(count), version));
	}
});

test("playback never puts two cells in one place", () => {
	const places = new Places();
	settleCopies(places, copy("a1"));
	settleCopies(places, copy("a2"));
	const both = settleCopies(places, copy("a1", { mode: 3 }), copy("a2"));
	assert.equal(both.get("a2").mother, null);
});

test("a page that opens during a rollout shows the pair at once", () => {
	const n = node("n1", [...smallCluster(), copy("b1", starting), copy("a1", { outdated: true })]);
	new Places().settle([n], true);
	const [young, old] = n.pods.slice(-2);
	assert.equal(young.mother, old);
	assert.equal(old.daughter, young);
	assert.ok(young.r < old.r);
	assertNoOverlap(n.pods);
});

test("a pair that appears between two looks gets a place", () => {
	const places = new Places();
	places.settle([node("n1", smallCluster())], true);
	const n = node("n1", [copy("b1", starting), ...smallCluster(), copy("a1", { outdated: true })]);
	places.settle([n], true);
	assert.equal(n.pods[0].mother, n.pods.at(-1));
	assert.ok(n.pods.every((p) => Number.isFinite(p.x) && Number.isFinite(p.y)));
	assertNoOverlap(n.pods);
});

test("a new pod never lands on the cell that took the place it would inherit", () => {
	const places = new Places();
	const draw = (...pods) => {
		const n = node("n1", pods);
		places.settle([n], true);
		return n.pods;
	};
	const web = { ...pod("shop", "web", 60), ownerKind: "Deployment", ownerName: "web" };
	draw(copy("a1"));
	draw(web); // The only pod always gets the same place.
	const [first, second] = draw(web, copy("a2", starting));
	assert.ok(hypot(first.x - second.x, first.y - second.y) > first.r + second.r);
});

test("a node with few pods has room for the ones that need attention", () => {
	const pods = [pod("a", "a", 300, 2), pod("b", "b", 280, 2), pod("c", "c", 260)];
	new Places().settle([node("n1", pods)], true);
	assertNoOverlap(pods);
});

test("only copies of one workload pair up", () => {
	const other = { ...pod("shop", "web", 90, 1), ownerKind: "Deployment", ownerName: "web" };
	const n = node("n1", [...smallCluster(), copy("a1", { mode: 3 }), other, copy("missing", { mode: 4 }), copy("a2")]);
	new Places().settle([n], true);
	assert.deepEqual(n.pods.filter((p) => p.mother || p.daughter), []);
});

test("a pod fills the place of the missing or deleted copy before it", () => {
	const places = new Places();
	const draw = (...copies) => {
		const n = node("n1", [...smallCluster(), ...copies]);
		places.settle([n], true);
		return n.pods.at(-1);
	};
	const shift = (a, b) => hypot(a.x - b.x, a.y - b.y) / a.r;
	const missing = draw(copy("api", { mode: 4, memBytes: null }));
	const created = draw(copy("a1", starting));
	assert.ok(shift(created, missing) < 0.4, `moved by ${shift(created, missing)}`);
	draw();
	const again = draw(copy("a2", starting));
	assert.ok(shift(again, created) < 0.4, `moved by ${shift(again, created)}`);
});

test("a missing copy has the size of one that runs", () => {
	const n = node("n1", [...smallCluster(), copy("a1"), copy("api", { mode: 4, memBytes: null })]);
	new Places().settle([n], true);
	const [running, missing] = n.pods.slice(-2);
	assert.ok(abs(missing.r / running.r - 1.24) < 0.001);
	const group = node("unscheduled", [copy("x", { mode: 4, memBytes: null }), copy("y", { mode: 4, memBytes: null })]);
	new Places().settle([group], true);
	assertNoOverlap(group.pods);
});

const jobs = (count) => Array.from({ length: count }, (_, i) => ({ id: `job-${i}`, name: `scheduled-job-${i}` }));

// The room that a platelet and its label take, at least.
function boxOf(job, font) {
	const w = job.hasLabel ? max(job.r * 2, min(job.name.length, PLATELET_NAME) * 0.6 * font) : job.r * 2;
	const bottom = job.y + job.r + (job.hasLabel ? 2.2 * font : 0);
	return { left: job.x - w / 2, right: job.x + w / 2, top: job.y - job.r, bottom };
}

test("scheduled jobs float clear of the cells, the labels, and each other", () => {
	for (const [width, height, small] of [[1360, 600, false], [700, 640, false], [360, 560, true]]) {
		for (const count of [1, 3, 7, 12]) {
			const nodes = Array.from({ length: count }, (_, i) => node(`node-${i}`, manyPods(10, `n${i}`)));
			const platelets = jobs(6);
			const places = new Places();
			places.settle(nodes, true);
			places.layout(nodes, platelets, width, height, small);
			const boxes = platelets.map((job) => boxOf(job, max(9, min(14, width * 0.0085))));
			for (const [i, box] of boxes.entries()) {
				const where = `job ${i} with ${count} nodes on ${width}x${height}`;
				assert.ok(box.left >= 0 && box.right <= width && box.top >= 0 && box.bottom <= height, `${where} leaves the field`);
				for (const n of nodes) {
					const distance = hypot(max(box.left - n.x, 0, n.x - box.right), max(box.top - n.y, 0, n.y - box.bottom));
					assert.ok(distance > n.r, `${where} covers ${n.name}`);
				}
				for (const other of boxes.slice(i + 1)) {
					const isApart = box.right < other.left || other.right < box.left || box.bottom < other.top || other.bottom < box.top;
					assert.ok(isApart, `${where} covers another job`);
				}
			}
		}
	}
});

test("scheduled jobs stay where they are when others come and go", () => {
	const places = new Places();
	const draw = (platelets) => {
		const nodes = [node("n1", manyPods(10, "n1")), node("n2", manyPods(10, "n2"))];
		places.settle(nodes, true);
		places.layout(nodes, platelets, 1200, 600, false);
		return new Map(platelets.map((job) => [job.id, [job.x, job.y]]));
	};
	const [first, second, third, fourth] = jobs(4);
	const before = draw([first, second, third]);
	const after = draw([fourth, third, first]);
	assert.deepEqual(after.get(first.id), before.get(first.id));
	assert.deepEqual(after.get(third.id), before.get(third.id));
});

test("the arrangement of the scheduled jobs follows the size of the field and comes back with it", () => {
	const places = new Places();
	const nodes = Array.from({ length: 7 }, (_, i) => node(`node-${i}`, manyPods(10, `n${i}`)));
	const platelets = jobs(20);
	places.settle(nodes, true);
	const draw = (height) => {
		places.layout(nodes, platelets, 1360, height, false);
		return platelets.map((job) => [job.x, job.y, job.hasLabel]);
	};
	const names = (spots) => spots.filter(([, , hasLabel]) => hasLabel).length;
	const first = draw(600);
	assert.deepEqual(draw(600), first);
	const short = draw(380);
	assert.deepEqual(draw(600), first);
	assert.deepEqual(draw(380), short);
	assert.equal(names(draw(1000)), 20);
});
