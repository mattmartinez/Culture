import { ageAt, formatAge } from "./format.js";

const isStarting = (item) => item.mode === 1;

// Lists what somebody should look at, the most urgent first. Pods that only start come last. A scheduled
// job whose failed pod is on the field needs no second entry.
export function attentionList(nodes, pods, jobs) {
	const failing = pods.filter((p) => p.mode === 2);
	const missing = pods.filter((p) => p.mode === 4);
	const isShown = (job) => failing.some((p) => p.ownerKind === "CronJob" && p.ns === job.ns && p.ownerName === job.name);
	const jobsAlone = jobs.filter((job) => job.failing && !isShown(job));
	return [...nodes.filter((n) => n.trouble), ...failing, ...missing, ...jobsAlone, ...pods.filter(isStarting)];
}

export function attentionLabel(items) {
	const count = items.length;
	if (count > 0 && items.every(isStarting)) return `${count} starting`;
	if (items.some((item) => !item.node)) return `${count} ${count === 1 ? "needs" : "need"} attention`;
	return `${count} not ready`;
}

const siblingsOf = (pod, pods) => pods.filter((p) => pod.ownerName && p.ns === pod.ns && p.ownerKind === pod.ownerKind && p.ownerName === pod.ownerName);

// Counts the copies of the workload a pod belongs to. A Job and a pod without an owner have no fixed number.
export function copiesOf(pod, pods) {
	if (!pod.wanted) return null;
	const copies = siblingsOf(pod, pods).filter((p) => p.mode < 3);
	return {
		wanted: pod.wanted,
		ready: copies.filter((p) => p.mode === 0).length,
		upToDate: copies.filter((p) => !p.outdated).length,
		isRollout: copies.some((p) => p.outdated),
	};
}

// Finds what took over from a pod that is gone, so a reader stays with the workload: the new cell of a
// rollout, the newest copy, or the scheduled job whose run is over.
export function heirOf(pod, pods, jobs) {
	const copies = siblingsOf(pod, pods);
	const newest = copies.reduce((a, b) => ((b.createdAt || "") > (a?.createdAt || "") ? b : a), copies[0]);
	const job = pod.ownerKind === "CronJob" && jobs.find((j) => j.ns === pod.ns && j.name === pod.ownerName);
	return copies.find((p) => p.id === pod.daughter?.id) || newest || job || null;
}

// A Job can fail and lose its pod. What stands in its place is no copy that Kubernetes still wants.
export const isFailedJob = (item) => item.mode === 4 && item.ownerKind === "Job" && item.status !== "Missing";

export function successNote(job, moment) {
	if (job.lastSuccessAt) return `ok ${formatAge(ageAt(moment, job.lastSuccessAt))} ago`;
	return job.lastRunAt ? "never ok" : "no run yet";
}

const stuckRun = (job) => job.runs?.find((run) => run.failed && !run.endedAt);

// The object whose events explain an item. The creator of a missing pod tells why it could not create it.
export function eventSource(item) {
	if (item.pods) return { kind: "Node", namespace: "", name: item.name };
	const stuck = stuckRun(item);
	const [kind, name] = item.absence
		? [item.absence.creatorKind, item.absence.creatorName]
		: stuck
			? ["Job", stuck.name]
			: [item.node ? "Pod" : "CronJob", item.name];
	return { kind, namespace: item.ns, name };
}

// Only some workloads state why a pod is missing. The others tell it in their events.
export const needsEventsForWhy = (item) => (item.absence ? !item.absence.reason : !!stuckRun(item));

export function whyMissing(item, events) {
	if (item.absence?.reason) return item.absence.reason;
	if (!needsEventsForWhy(item)) return "";
	const warning = events?.list.find((ev) => ev.type === "Warning");
	return warning ? warning.message.split(" is forbidden: ").at(-1) : "";
}

// Kubernetes names the pod of a run after the run.
export const podOfRun = (job, run, pods) => pods.find((p) => p.ns === job.ns && p.name.startsWith(`${run.name}-`));
