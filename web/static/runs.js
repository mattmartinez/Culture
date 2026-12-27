import { ageAt, formatAge } from "./format.js";

const SIGNALS = { 2: "SIGINT", 6: "SIGABRT", 9: "SIGKILL", 11: "SIGSEGV", 15: "SIGTERM" };
const SAME_MOMENT_MS = 2000;

// The container to show first. A container that failed is more interesting than the main one.
export function firstContainer(pod) {
	const { containers } = pod;
	return containers.find((c) => c.lastRun && c.lastRun.exitCode !== 0) || containers.find((c) => c.startedAt) || containers[0];
}

// The runs of a container that Kubernetes still has a log for, newest first. A run keeps its start time
// when a newer one replaces it, so the start time tells the runs apart.
export function runsOf(container) {
	const { startedAt, lastRun, earlierRun } = container;
	const runs = [];
	if (lastRun) runs.push({ label: "Last run", startedAt: lastRun.startedAt, end: lastRun, isEarlier: false });
	else if (startedAt) runs.push({ label: "This run", startedAt, end: null, isEarlier: false });
	if (earlierRun) runs.push({ label: "Before restart", startedAt: earlierRun.startedAt, end: earlierRun, isEarlier: true });
	return runs;
}

// The run that ended last in any container of the pod.
export function lastEndedRun(pod) {
	const ended = pod.containers.flatMap((container) => runsOf(container).filter((run) => run.end).map((run) => ({ container, run })));
	return ended.sort((a, b) => Date.parse(b.run.end.endedAt) - Date.parse(a.run.end.endedAt))[0];
}

export function describeRun({ startedAt, end }, moment) {
	if (!end) return `Started ${formatAge(ageAt(moment, startedAt))} ago.`;
	const signal = SIGNALS[end.exitCode - 128];
	const code = `exit ${end.exitCode}${signal ? `, ${signal}` : ""}`;
	const exit = !end.reason || end.reason === "Error" ? `Ended with ${code},` : `${end.reason} (${code})`;
	return `${exit} ${formatAge(ageAt(moment, end.endedAt))} ago, after a ${formatAge(ageAt(end.endedAt, startedAt))} run.`;
}

// Counts the other pods on the node that lost a container at the same moment. Many of them point to the node.
export function podsThatStoppedToo(pod, { end }, pods) {
	if (!end) return 0;
	const stoppedThen = (c) => [c.lastRun, c.earlierRun].some((run) => run && Math.abs(Date.parse(run.endedAt) - Date.parse(end.endedAt)) <= SAME_MOMENT_MS);
	return pods.filter((p) => p.id !== pod.id && p.nodeName === pod.nodeName && p.containers.some(stoppedThen)).length;
}

// Picks a healthy run to compare a suspect one with. Returns null when nothing is wrong with this run.
export function healthyRunFor(pod, container, run, pods) {
	const isSuspect = pod.mode !== 0 || (run.end && !container.setup);
	if (!isSuspect) return null;

	const since = run.isEarlier && container.startedAt ? { pod, isEarlier: false, words: "the run since then" } : null;
	if (since && pod.mode === 0) return since;
	const copy = readyCopy(pod, container, pods);
	if (copy) return { pod: copy, isEarlier: false, words: `${copy.name}, a ready copy on ${copy.nodeName}` };
	if (since) return since;
	if (!run.end && container.earlierRun) return { pod, isEarlier: true, words: "the run before the restart" };
	return { missing: "There is no healthy run to compare with. This workload has no ready copy." };
}

function readyCopy(pod, container, pods) {
	const runningIn = (p) => p.containers.find((c) => c.name === container.name && c.startedAt);
	const copies = pods.filter(
		(p) => p.id !== pod.id && p.mode === 0 && p.ownerName && p.ns === pod.ns && p.ownerKind === pod.ownerKind && p.ownerName === pod.ownerName && runningIn(p),
	);
	const steadiest = (a, b) => runningIn(a).restarts - runningIn(b).restarts || Date.parse(runningIn(a).startedAt) - Date.parse(runningIn(b).startedAt);
	return copies.sort(steadiest)[0];
}
