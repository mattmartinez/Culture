import assert from "node:assert/strict";
import { test } from "node:test";
import { hashUnit, Places } from "../static/layout.js";

const { hypot } = Math;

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

const manyPods = (count, name) => Array.from({ length: count }, (_, i) => pod(`team-${i % 4}`, `${name}-${i}`, 20 + i));

function moves(before, after) {
	const was = new Map(before.map((p) => [p.id, p]));
	return after.filter((p) => was.has(p.id)).map((p) => hypot(p.x - was.get(p.id).x, p.y - was.get(p.id).y) / p.r);
}

function assertNoOverlap(items) {
	for (const a of items) {
		for (const b of items) {
			if (a.id >= b.id) continue;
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
		places.layoutNodes(nodes, 1200, 600, false);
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
			places.layoutNodes(nodes, 1200, 600, false);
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
		places.layoutNodes(nodes, 1200, 600, false);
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
