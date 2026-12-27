import assert from "node:assert/strict";
import { test } from "node:test";
import { attentionLabel, attentionList, copiesOf, eventSource, heirOf, isFailedJob, needsEventsForWhy, podOfRun, successNote, whyMissing } from "../static/workloads.js";

const NOW = "2026-12-24T09:00:00Z";
const ago = (minutes) => new Date(Date.parse(NOW) - minutes * 60_000).toISOString();

const pod = (name, mode = 0, extra = {}) => ({ id: name, name, ns: "shop", mode, node: {}, ownerKind: "Deployment", ownerName: "api", wanted: 3, createdAt: ago(60), ...extra });
const missing = (reason, extra = {}) => pod("api", 4, { status: "Missing", createdAt: undefined, absence: { reason, creatorKind: "ReplicaSet", creatorName: "api-1" }, ...extra });
const job = (name, extra = {}) => ({ id: name, name, ns: "shop", ...extra });
const warning = (message) => ({ type: "Warning", message });

test("the list of problems starts with the most urgent and names each one once", () => {
	const nodes = [{ name: "n1", trouble: "" }, { name: "n2", trouble: "DiskPressure" }];
	const pods = [pod("starts", 1), pod("ready"), missing(""), pod("leaves", 3), pod("crashes", 2), pod("run-1", 2, { ownerKind: "CronJob", ownerName: "report" })];
	const jobs = [job("report", { failing: true }), job("backup", { failing: true }), job("sync")];
	assert.deepEqual(attentionList(nodes, pods, jobs).map((item) => item.name), ["n2", "crashes", "run-1", "api", "backup", "starts"]);
});

test("a normal start is no alarm", () => {
	const node = { trouble: "NotReady" };
	assert.equal(attentionLabel([]), "0 not ready");
	assert.equal(attentionLabel([pod("a", 1)]), "1 starting");
	assert.equal(attentionLabel([pod("a", 1), pod("b", 1)]), "2 starting");
	assert.equal(attentionLabel([pod("a", 2), missing(""), pod("b", 1)]), "3 not ready");
	assert.equal(attentionLabel([node]), "1 needs attention");
	assert.equal(attentionLabel([pod("a", 2), job("backup", { failing: true })]), "2 need attention");
});

test("copies count what a workload has and what it wants", () => {
	const old = pod("a1", 0, { outdated: true });
	const pods = [old, pod("a2", 3, { outdated: true }), pod("b1"), pod("b2", 1), missing(""), pod("other", 0, { ownerName: "web" }), pod("twin", 0, { ns: "test" })];
	assert.deepEqual(copiesOf(old, pods), { wanted: 3, ready: 2, upToDate: 2, isRollout: true });
	assert.deepEqual(copiesOf(pods[2], [pods[2]]), { wanted: 3, ready: 1, upToDate: 1, isRollout: false });
	assert.equal(copiesOf(pod("run", 0, { ownerKind: "Job", wanted: undefined }), pods), null);
});

test("a reader stays with the workload when its pod is gone", () => {
	const young = pod("b1", 0, { createdAt: ago(1) });
	const newest = pod("b2", 0, { createdAt: ago(0.5) });
	const pods = [pod("a2"), young, newest, pod("other", 0, { ownerName: "web", createdAt: ago(0) })];
	assert.equal(heirOf(pod("a1", 3, { daughter: young }), pods, []), young);
	assert.equal(heirOf(pod("a1"), pods, []), newest);
	assert.equal(heirOf(missing(""), pods, []), newest);
	assert.equal(heirOf(pod("a1"), [], []), null);
	assert.equal(heirOf(pod("alone", 0, { ownerKind: "", ownerName: "" }), [pod("also-alone", 0, { ownerKind: "", ownerName: "" })], []), null);
	const report = job("report");
	const run = pod("report-1-x", 0, { ownerKind: "CronJob", ownerName: "report" });
	assert.equal(heirOf(run, pods, [job("backup"), report]), report);
	assert.equal(heirOf(run, [pod("report-2-x", 0, { ownerKind: "CronJob", ownerName: "report" })], [report]).name, "report-2-x");
});

test("a failed job is no copy that Kubernetes still wants", () => {
	assert.equal(isFailedJob(missing("", { ownerKind: "Job", status: "BackoffLimitExceeded" })), true);
	assert.equal(isFailedJob(missing("", { ownerKind: "Job" })), false);
	assert.equal(isFailedJob(missing("")), false);
	assert.equal(isFailedJob(pod("a", 2, { ownerKind: "Job", status: "Exit 1" })), false);
});

test("a platelet tells when its job last worked", () => {
	assert.equal(successNote({ lastSuccessAt: ago(12), lastRunAt: ago(2) }, NOW), "ok 12m ago");
	assert.equal(successNote({ lastRunAt: ago(2) }, NOW), "never ok");
	assert.equal(successNote({}, NOW), "no run yet");
	assert.equal(successNote({ lastSuccessAt: ago(-1) }, NOW), "ok 0s ago", "the clock of the cluster runs ahead");
});

test("events come from the object that explains the item", () => {
	assert.deepEqual(eventSource({ name: "n1", pods: [] }), { kind: "Node", namespace: "", name: "n1" });
	assert.deepEqual(eventSource(pod("a1")), { kind: "Pod", namespace: "shop", name: "a1" });
	assert.deepEqual(eventSource(missing("")), { kind: "ReplicaSet", namespace: "shop", name: "api-1" });
	assert.deepEqual(eventSource(job("report", { runs: [{ name: "report-1", failed: true, endedAt: NOW }] })), { kind: "CronJob", namespace: "shop", name: "report" });
	assert.deepEqual(eventSource(job("report", { runs: [{ name: "report-2", failed: true }] })), { kind: "Job", namespace: "shop", name: "report-2" });
});

test("the reason comes from the workload first and then from its events", () => {
	const quota = "exceeded quota: compute, requested: pods=1, used: pods=2, limited: pods=2";
	const events = { list: [{ type: "Normal", message: "Created pod" }, warning(`(combined from similar events): Error creating: pods "api-1-x" is forbidden: ${quota}`), warning("older")] };
	assert.equal(needsEventsForWhy(missing(quota)), false);
	assert.equal(whyMissing(missing(quota), null), quota);
	assert.equal(needsEventsForWhy(missing("")), true);
	assert.equal(whyMissing(missing(""), null), "");
	assert.equal(whyMissing(missing(""), { list: [] }), "");
	assert.equal(whyMissing(missing(""), events), quota);

	const stuck = job("report", { runs: [{ name: "report-2", failed: true }] });
	assert.equal(needsEventsForWhy(stuck), true);
	assert.equal(whyMissing(stuck, events), quota);
	assert.equal(needsEventsForWhy(pod("a1", 2)), false);
	assert.equal(whyMissing(pod("a1", 2), events), "");
	assert.equal(needsEventsForWhy({ name: "n1", pods: [] }), false);
});

test("a run finds its pod by name", () => {
	const pods = [pod("report-10-abc", 0, { ns: "test" }), pod("report-10-abc"), pod("report-1-xyz")];
	assert.equal(podOfRun(job("report"), { name: "report-1" }, pods), pods[2]);
	assert.equal(podOfRun(job("report"), { name: "report-10" }, pods), pods[1]);
	assert.equal(podOfRun(job("report"), { name: "report-2" }, pods), undefined);
});
