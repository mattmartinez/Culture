import assert from "node:assert/strict";
import { test } from "node:test";
import { Motion } from "../static/motion.js";

const node = (id, pods) => {
	const n = { id, pods };
	for (const p of pods) p.node = n;
	return n;
};
const pod = (id, x, y, extra = {}) => ({ id, mode: 0, x, y, r: 0.2, ...extra });
const rest = { isJump: false };

function wait(motion, nodes, seconds) {
	for (let passed = 0; passed < seconds; passed += 0.04) motion.step(nodes, 0.04);
}

const isClose = (a, b) => assert.ok(Math.abs(a - b) < 0.01, `${a} is not ${b}`);

test("cells glide to a new place, and a jump puts them there at once", () => {
	const motion = new Motion();
	motion.follow([node("n1", [pod("a", 0, 0)])], { isJump: true });
	const moved = pod("a", 0.5, 0.1);
	const nodes = [node("n1", [moved])];
	motion.follow(nodes, rest);
	assert.equal(moved.now.x, 0);
	wait(motion, nodes, 0.2);
	assert.ok(moved.now.x > 0.1 && moved.now.x < 0.4);
	wait(motion, nodes, 3);
	isClose(moved.now.x, 0.5);
	isClose(moved.now.y, 0.1);

	const jumped = pod("a", -0.5, 0);
	motion.follow([node("n1", [jumped])], { isJump: true });
	assert.deepEqual(jumped.now, { x: -0.5, y: 0, r: 0.2, alpha: 1 });
});

test("a new version buds from the old cell, and other new pods grow in their own place", () => {
	const motion = new Motion();
	motion.follow([node("n1", [pod("old", 0.3, 0.3)])], { isJump: true });
	const old = pod("old", 0.3, 0.3);
	const young = pod("young", 0.6, 0.3, { mode: 1, mother: old });
	const other = pod("other", -0.4, 0);
	const nodes = [node("n1", [old, young, other])];
	motion.follow(nodes, rest);
	assert.deepEqual([young.now.x, young.now.y], [0.3, 0.3]);
	assert.deepEqual([other.now.x, other.now.y], [-0.4, 0]);
	assert.ok(young.now.r < 0.05 && other.now.r < 0.05);
	wait(motion, nodes, 4);
	isClose(young.now.x, 0.6);
	isClose(young.now.r, 0.2);
});

test("a pod that shuts down fades but stays visible, and one that left fades away", () => {
	const motion = new Motion();
	motion.follow([node("n1", [pod("a", 0, 0), pod("b", 0.5, 0)])], { isJump: true });
	const leaving = pod("a", 0, 0, { mode: 3 });
	let nodes = [node("n1", [leaving, pod("b", 0.5, 0)])];
	motion.follow(nodes, rest);
	wait(motion, nodes, 5);
	isClose(leaving.now.alpha, 0.3);

	nodes = [node("n1", [pod("b", 0.5, 0)])];
	motion.follow(nodes, rest);
	assert.deepEqual(nodes[0].ghosts.map((p) => p.id), ["a"]);
	assert.equal(nodes[0].ghosts[0].node, nodes[0]);

	// The next snapshot comes while the cell still fades.
	nodes = [node("n1", [pod("b", 0.5, 0)])];
	motion.follow(nodes, rest);
	assert.equal(nodes[0].ghosts.length, 1);
	wait(motion, nodes, 5);
	assert.deepEqual(nodes[0].ghosts, []);
});

test("nothing fades after a jump, or with a node that is gone", () => {
	const motion = new Motion();
	const both = () => [node("n1", [pod("a", 0, 0)]), node("n2", [pod("b", 0, 0)])];
	motion.follow(both(), { isJump: true });
	let nodes = [node("n1", [])];
	motion.follow(nodes, { isJump: true });
	assert.deepEqual(nodes[0].ghosts, []);

	motion.follow(both(), { isJump: true });
	nodes = [node("n1", [pod("a", 0, 0)])];
	motion.follow(nodes, rest);
	assert.deepEqual(nodes[0].ghosts, []);
});

test("a pod that comes back while it fades is one cell again", () => {
	const motion = new Motion();
	motion.follow([node("n1", [pod("a", 0, 0)])], { isJump: true });
	motion.follow([node("n1", [])], rest);
	const nodes = [node("n1", [pod("a", 0, 0)])];
	motion.follow(nodes, rest);
	assert.deepEqual(nodes[0].ghosts, []);
});
