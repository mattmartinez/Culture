import assert from "node:assert/strict";
import { test } from "node:test";
import { describeRun, firstContainer, healthyRunFor, podsThatStoppedToo, runsOf } from "../static/runs.js";

const moment = "2026-12-24T09:00:00Z";
const ago = (seconds) => new Date(Date.parse(moment) - seconds * 1000).toISOString();
const ended = (reason, exitCode, seconds, ran = 40) => ({ reason, exitCode, startedAt: ago(seconds + ran), endedAt: ago(seconds) });

const running = (extra = {}) => ({ name: "app", startedAt: ago(3600), restarts: 0, ...extra });
const crashed = (extra = {}) => ({ name: "app", restarts: 6, lastRun: ended("OOMKilled", 137, 180), ...extra });

let serial = 0;
function pod(container, extra = {}) {
	const name = `shop-${++serial}`;
	return { id: name, name, ns: "store", nodeName: "n1", mode: 0, ownerKind: "Deployment", ownerName: "shop", containers: [container], ...extra };
}

test("a container that waits to restart has one log, and a restarted one has two", () => {
	assert.deepEqual(runsOf(running()).map((r) => r.label), ["This run"]);
	assert.deepEqual(runsOf(crashed()).map((r) => r.label), ["Last run"]);
	assert.deepEqual(runsOf(running({ earlierRun: ended("Error", 1, 3600) })).map((r) => r.label), ["This run", "Before restart"]);
	assert.deepEqual(runsOf({ name: "app" }), []);
});

test("a run that ended says how, when, and after how long", () => {
	const words = (run) => describeRun({ startedAt: run.startedAt, end: run }, moment);
	assert.equal(words(ended("OOMKilled", 137, 180)), "OOMKilled (exit 137, SIGKILL) 3m ago, after a 40s run.");
	assert.equal(words(ended("Error", 1, 7200, 90)), "Ended with exit 1, 2h ago, after a 1m run.");
	assert.equal(describeRun({ startedAt: ago(7200), end: null }, moment), "Started 2h ago.");
});

test("a crash loop is compared with the steadiest ready copy", () => {
	const suspect = pod(crashed(), { mode: 2 });
	const steady = pod(running({ startedAt: ago(9000) }), { nodeName: "n2" });
	const others = [
		pod(running({ restarts: 3, startedAt: ago(99000) })),
		pod(running()),
		steady,
		pod(running({ startedAt: ago(99000) }), { ownerName: "search" }),
		pod(running({ startedAt: ago(99000) }), { mode: 1 }),
	];
	const [run] = runsOf(suspect.containers[0]);
	const healthy = healthyRunFor(suspect, suspect.containers[0], run, [suspect, ...others]);
	assert.equal(healthy.pod, steady);
	assert.equal(healthy.isEarlier, false);
	assert.match(healthyRunFor(suspect, suspect.containers[0], run, [suspect]).missing, /no healthy run/);
});

test("a run before a restart is compared with the run since then", () => {
	const recovered = pod(running({ restarts: 1, earlierRun: ended("OOMKilled", 137, 3600) }));
	const [now, before] = runsOf(recovered.containers[0]);
	const healthy = healthyRunFor(recovered, recovered.containers[0], before, [recovered, pod(running())]);
	assert.equal(healthy.pod, recovered);
	assert.equal(healthy.isEarlier, false);
	assert.equal(healthyRunFor(recovered, recovered.containers[0], now, [recovered]), null);
});

test("a run that is not ready uses the run before the restart when it has no copy", () => {
	const alone = pod(running({ earlierRun: ended("Error", 1, 3600) }), { mode: 2 });
	const [now] = runsOf(alone.containers[0]);
	assert.equal(healthyRunFor(alone, alone.containers[0], now, [alone]).isEarlier, true);
});

test("pods that stopped at the same moment point to the node", () => {
	const reboot = (extra) => pod(running({ earlierRun: ended("Unknown", 255, 600) }), extra);
	const pods = [reboot(), reboot(), reboot(), reboot({ nodeName: "n2" }), pod(running({ earlierRun: ended("Error", 1, 90) }))];
	const run = runsOf(pods[0].containers[0])[1];
	assert.equal(podsThatStoppedToo(pods[0], run, pods), 2);
	assert.equal(podsThatStoppedToo(pods[0], runsOf(pods[0].containers[0])[0], pods), 0);
});

test("the container in trouble comes first", () => {
	const two = pod(running({ name: "main" }), {});
	two.containers.push(crashed({ name: "sidecar" }));
	assert.equal(firstContainer(two).name, "sidecar");
	two.containers.pop();
	assert.equal(firstContainer(two).name, "main");
});
