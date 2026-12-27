import { button, el } from "./dom.js";
import { ageAt, formatAge, formatClock, formatCPU, formatMemory, formatMoment, shortImage } from "./format.js";
import { describeRun } from "./runs.js";
import { copiesOf, podOfRun } from "./workloads.js";

const VEIN_KIND_LABELS = {
	ingress: "Ingress",
	loadbalancer: "LoadBalancer",
	tls: "TLS cert",
	storage: "Storage",
	service: "Service",
	sibling: "Group",
	run: "Run",
};

const SOURCES_BEHIND_VEINS = ["services", "ingresses", "volume claims", "certificates"];

// Each tab returns the elements to show. Buttons name the pod or job they open in data-select.
export function drawerContents(view) {
	const { item, tab } = view;
	if (!item) {
		return [el("p", "drawer-empty", "Select a pod or node to inspect its connections, spec, and telemetry.")];
	}
	const tabs = item.pods ? nodeTabs : item.node ? podTabs : jobTabs;
	if (tab !== "live") return tabs[tab](view);
	const replayNote = view.isReplaying ? el("p", "log-note", "Events and logs come from the live cluster, not the recording.") : null;
	const [history, logs] = tabs.live(view);
	return [history, replayNote, eventList(view), logs].filter(Boolean);
}

const nodeTabs = { connections: nodeWorkloads, spec: nodeSpec, live: (view) => [nodeHistory(view)] };
const podTabs = {
	connections: podConnections,
	spec: podSpec,
	// A missing pod uses nothing and prints nothing.
	live: (view) => (view.item.mode === 4 ? [] : [podHistory(view), logSection(view)]),
};
const jobTabs = { connections: jobRuns, spec: jobSpec, live: () => [] };

function podButton(pod, left, meta) {
	const btn = button("vein-item", left, el("span", "vein-meta", meta));
	btn.dataset.select = pod.id;
	return btn;
}

function section(title, ...children) {
	return el("div", "drawer-section", el("h3", "", title), ...children);
}

function nodeWorkloads({ item }) {
	const rows = item.pods.slice(0, 12).map((p) => {
		const cue = p.hasLoadBalancer ? "loadbalancer" : p.hasIngress ? "ingress" : p.hasStorage ? "storage" : "sibling";
		const left = el("span", "vein-left", el("i", `vein-dot ${cue}`), el("span", "vein-name", `${p.ns} / ${p.shortName}`));
		return podButton(p, left, p.mode === 4 ? p.status : `${formatCPU(p.cpuMilli)} · ${formatMemory(p.memBytes)}`);
	});
	return [el("div", "drawer-grid", section(`Workloads on ${item.name} (${item.pods.length})`, el("div", "vein-list", ...rows)))];
}

function podConnections({ item, edges, byId, missing, why }) {
	const rows = edges.flatMap((e) => {
		const outgoing = e.fromPodId === item.id;
		const other = byId.get(outgoing ? e.toPodId : e.fromPodId);
		if (!other) return [];
		const name = el("span", "vein-name", `${outgoing ? "to" : "from"} ${other.shortName}`);
		const btn = podButton(other, el("span", "vein-left", el("i", `vein-dot ${e.kind}`), name), `${VEIN_KIND_LABELS[e.kind] || e.kind} · ${e.label}`);
		btn.dataset.focus = "true";
		return [btn];
	});
	const unread = missing.filter((m) => SOURCES_BEHIND_VEINS.includes(m.source));
	const veins = section(
		`Capillary veins (${edges.length})`,
		unread.length > 0 ? missingNote(unread) : null,
		rows.length > 0
			? el("div", "vein-list", ...rows)
			: el("p", "drawer-empty", "No direct Ingress, LoadBalancer, certificate, or storage links detected."),
	);

	const chips = [
		...item.ingresses.map((ing) => {
			const chip = el("a", "chip", ing.host, el("small", "", ing.tls ? "HTTPS" : "HTTP"));
			chip.href = `${ing.tls ? "https" : "http"}://${ing.host}`;
			chip.target = "_blank";
			chip.rel = "noreferrer";
			return chip;
		}),
		...item.services.map((svc) => {
			const ports = (svc.ports || []).slice(0, 2).join(",");
			return el("span", "chip", `svc/${svc.name}`, el("small", "", `${svc.type} ${svc.externalIp || svc.clusterIp || ""} ${ports}`.trim()));
		}),
		...item.certificates.map((cert) => el("span", "chip", `cert/${cert.name}`, el("small", "", cert.ready ? "Ready" : "Pending"))),
		...item.volumes.map((vol) => {
			const kind = vol.kind === "configMap" ? "cm" : vol.kind;
			const meta = [vol.capacity, vol.storageClass].filter(Boolean).join(" · ");
			return el("span", "chip", `${kind}/${vol.name}`, meta ? el("small", "", meta) : null);
		}),
	];
	const resources = section(
		"Network, storage, and config",
		chips.length > 0
			? el("div", "chip-list", ...chips)
			: el("p", "drawer-empty", "No services, ingresses, or mounted volumes attached."),
	);
	const reason = item.mode === 4 && why ? section("Why it is missing", el("p", "log-note strong", why)) : null;
	return [reason, el("div", "drawer-grid", veins, resources)].filter(Boolean);
}

function jobRuns({ item, pods, moment, why }) {
	const rows = item.runs.map((run) => {
		const took = run.endedAt ? `took ${formatAge(ageAt(run.endedAt, run.startedAt))}` : `for ${formatAge(ageAt(moment, run.startedAt))}`;
		const left = el("span", "vein-left", el("i", `vein-dot ${run.failed ? "failed" : "run"}`), el("span", "vein-name", run.status));
		const meta = `${formatMoment(Date.parse(run.startedAt), Date.parse(moment))} · ${took}`;
		const pod = podOfRun(item, run, pods);
		if (!pod) return el("div", "vein-item", left, el("span", "vein-meta", meta));
		const btn = podButton(pod, left, meta);
		btn.dataset.focus = "true";
		return btn;
	});
	const reason = why ? section("Why it can't start a pod", el("p", "log-note strong", why)) : null;
	const list = rows.length > 0 ? el("div", "vein-list", ...rows) : el("p", "drawer-empty", "Kubernetes keeps no run of this job.");
	return [reason, section("Runs", list)].filter(Boolean);
}

function jobSpec({ item, moment }) {
	const time = (timestamp) => (timestamp ? `${formatMoment(Date.parse(timestamp), Date.parse(moment))} · ${formatAge(ageAt(moment, timestamp))} ago` : "Never");
	return [
		facts(
			["Schedule", item.schedule],
			["Time zone", item.timeZone || "Same as the cluster"],
			["Suspended", item.suspended ? "Yes" : "No"],
			["Last success", time(item.lastSuccessAt)],
			["Last run", time(item.lastRunAt)],
			["Age", formatAge(ageAt(moment, item.createdAt))],
		),
	];
}

function missingNote(missing) {
	const note = el("p", "drawer-missing", `Some veins may be missing. Culture can't read ${listOf(missing.map((m) => m.source))} here.`);
	note.title = missing.map((m) => `${m.source}: ${m.reason}`).join("\n");
	return note;
}

export function listOf(names) {
	if (names.length < 3) return names.join(" or ");
	return `${names.slice(0, -1).join(", ")}, or ${names.at(-1)}`;
}

function facts(...pairs) {
	return el("div", "spec-facts", ...pairs.filter(Boolean).map(([label, value]) => el("div", "spec-fact", el("small", "", label), el("b", "", value))));
}

function nodeSpec({ item, moment }) {
	const byMemory = item.pods.filter((p) => p.mode !== 4).sort((a, b) => (b.memBytes || 0) - (a.memBytes || 0)).slice(0, 6);
	const rows = byMemory.map((p) =>
		podButton(p, el("span", "vein-name", `${p.ns} / ${p.shortName}`), `${formatMemory(p.memBytes)} · ${formatCPU(p.cpuMilli)} · ${p.restarts} restarts`),
	);
	return [
		facts(
			["Kubelet", item.kubeletVersion || "—"],
			["Roles", item.roles.length ? item.roles.join(", ") : "worker"],
			["Pressure", item.warnings.length ? item.warnings.join(", ") : "None"],
			["Age", formatAge(ageAt(moment, item.createdAt))],
			["Allocatable CPU", formatCPU(item.allocCpuMilli)],
			["Allocatable memory", formatMemory(item.allocMemBytes)],
			["Requested CPU", formatCPU(item.reqCpuMilli)],
			["Requested memory", formatMemory(item.reqMemBytes)],
		),
		section("Top pods by memory", el("div", "vein-list", ...rows)),
	];
}

function podSpec({ item, pods, moment }) {
	const copies = copiesOf(item, pods);
	const single = item.containers.length === 1;
	const containers = item.containers.map((c) => {
		const state = el("span", c.ready ? "container-ready" : "container-waiting", `· ${c.state}`);
		const ports = c.ports?.length ? ` · ports ${c.ports.join(", ")}` : "";
		return el(
			"div",
			"container-row",
			el("div", "container-head", el("span", "", `${c.name} `, state), el("span", "container-image", `${shortImage(c.image)}${ports}`)),
			el(
				"div",
				"meters",
				meter("CPU", single ? item.cpuMilli : null, c.cpuRequestMilli, c.cpuLimitMilli, formatCPU),
				meter("Memory", single ? item.memBytes : null, c.memRequestBytes, c.memLimitBytes, formatMemory),
			),
		);
	});
	return [
		facts(
			["Owner", item.ownerKind ? `${item.ownerKind} / ${item.ownerName}` : "Standalone pod"],
			copies && ["Copies ready", `${copies.ready} / ${copies.wanted}`],
			copies?.isRollout && ["Up to date", `${copies.upToDate} / ${copies.wanted}`],
			item.outdated && ["Version", "Old"],
			["Pod IP", item.podIp || "—"],
			["Containers", `${item.readyContainers} / ${item.containerCount}`],
			["QoS", item.qosClass || "—"],
			["Age", formatAge(ageAt(moment, item.createdAt))],
		),
		...containers,
	];
}

function meter(label, used, req, lim, fmt) {
	const bounds = [req != null ? `req ${fmt(req)}` : "", lim != null ? `lim ${fmt(lim)}` : ""].filter(Boolean).join(" · ") || "unbounded";
	let pct = 0;
	if (used != null && lim > 0) pct = Math.min(100, Math.round((used / lim) * 100));
	else if (used != null && req > 0) pct = Math.min(100, Math.round((used / req) * 50));
	const fill = el("div", used != null && lim > 0 && pct >= 80 ? "meter-fill warn" : "meter-fill");
	fill.style.width = `${pct}%`;
	return el(
		"div",
		"",
		el("div", "meter-label", el("span", "", `${label} `), el("strong", "", used != null ? `${fmt(used)} (${bounds})` : bounds)),
		el("div", "meter-track", fill),
	);
}

function podHistory({ item }) {
	const limit = (value, fmt) => (value ? `limit ${fmt(value)}` : "no limit");
	return el(
		"div",
		"spark-grid",
		sparkCard("CPU history", item.cpuHistory, `${formatCPU(item.cpuMilli)} · ${limit(item.cpuLimitMilli, formatCPU)}`, item.cpuLimitMilli),
		sparkCard("Memory history", item.memHistory, `${formatMemory(item.memBytes)} · ${limit(item.memLimitBytes, formatMemory)}`, item.memLimitBytes),
	);
}

function nodeHistory({ item }) {
	return el(
		"div",
		"spark-grid",
		sparkCard("Node CPU", item.cpuHistory, `${formatCPU(item.usedCpuMilli)} of ${formatCPU(item.allocCpuMilli)}`, item.allocCpuMilli),
		sparkCard("Node memory", item.memHistory, `${formatMemory(item.usedMemBytes)} of ${formatMemory(item.allocMemBytes)}`, item.allocMemBytes),
	);
}

function sparkCard(title, samples, summary, ceiling) {
	const head = el("div", "spark-head", el("small", "", title), el("span", "", summary));
	if (samples.length === 0) return el("div", "spark-card", head, el("p", "drawer-empty", "Collecting samples…"));

	const top = Math.max(...samples, ceiling || 0, 1);
	const points = samples.map((v, i) => {
		const x = samples.length === 1 ? 200 : (i / (samples.length - 1)) * 200;
		return `${x.toFixed(1)},${(33 - (v / top) * 29).toFixed(1)}`;
	});
	const chart = svg("svg", { class: "spark-svg", viewBox: "0 0 200 36", preserveAspectRatio: "none" });
	chart.append(
		svg("polygon", { points: `0,36 ${points.join(" ")} 200,36`, fill: "rgba(250,34,65,0.16)" }),
		svg("polyline", { points: points.join(" "), fill: "none", stroke: "#fa2241", "stroke-width": "1.6" }),
	);
	return el("div", "spark-card", head, chart);
}

function svg(tag, attributes) {
	const node = document.createElementNS("http://www.w3.org/2000/svg", tag);
	for (const [name, value] of Object.entries(attributes)) node.setAttribute(name, value);
	return node;
}

function eventList({ events }) {
	const title = "Recent Kubernetes events";
	if (!events) return section(title, el("p", "drawer-empty", "Loading events…"));
	if (events.error) return section(title, el("p", "drawer-empty", events.error));
	if (events.list.length === 0) return section(title, el("p", "drawer-empty", "No recent events recorded for this object."));
	const rows = events.list.slice(0, 8).map((ev) =>
		el(
			"div",
			ev.type === "Warning" ? "event-row warn" : "event-row",
			el("span", "event-age", ev.count > 1 ? `${formatAge(ev.ageSec)} ×${ev.count}` : formatAge(ev.ageSec)),
			el("span", "event-reason", ev.reason),
			el("span", "event-msg", ev.message),
		),
	);
	return section(title, el("div", "event-list", ...rows));
}

function logSection({ item, logs, moment }) {
	const title = el("h3", "", "Container logs");
	if (!logs) return el("div", "drawer-section", title, el("p", "drawer-empty", "This pod has no containers."));
	const { container, run, healthy, stoppedToo } = logs;

	const notes = [el("p", "log-note", run ? describeRun(run, moment) : `This container has not started. ${container.state}.`)];
	if (stoppedToo > 1) {
		notes.push(el("p", "log-note strong", `${stoppedToo} other pods on this node stopped at the same moment, so look at the node first.`));
	}
	if (healthy?.missing) notes.push(el("p", "log-note", healthy.missing));

	const section = el("div", "drawer-section", el("div", "logs-bar", title, logControls(item, logs)), ...notes, logBody(logs));
	section.id = "log-section";
	return section;
}

function logControls(item, { container, runs, run, healthy, isComparing, entry }) {
	const controls = el("div", "logs-controls");
	if (item.containers.length > 1) {
		const picker = el("select", "", ...item.containers.map((c) => el("option", "", c.name)));
		picker.id = "log-container";
		picker.setAttribute("aria-label", "Container");
		controls.append(picker);
	}
	if (runs.length > 1) {
		for (const r of runs) {
			const btn = button("", r.label);
			btn.dataset.run = r.startedAt;
			btn.setAttribute("aria-pressed", String(r === run));
			controls.append(btn);
		}
	}
	if (healthy && !healthy.missing) {
		const btn = button("", "What is new");
		btn.id = "log-new";
		btn.title = `Show the lines that do not appear in ${healthy.words}`;
		btn.setAttribute("aria-pressed", String(isComparing));
		controls.append(btn);
	}
	if (run) {
		const load = button("", entry && !entry.isLoading ? "Refresh" : "Load logs");
		load.id = "log-load";
		controls.append(load);
	}
	return controls;
}

function logBody({ key, isComparing, run, entry }) {
	if (!entry) return null;
	if (entry.isLoading) return el("p", "drawer-empty", isComparing ? "Comparing logs…" : "Reading the log…");
	if (entry.error) return el("p", "drawer-empty", entry.error);
	if (isComparing) return newLines(entry, run);
	const text = el("pre", "log-pre", entry.lines.map((line) => line.text).join("\n") || "(no log output)");
	text.dataset.key = key;
	return text;
}

function newLines({ lines, hidden, problem, words, readLines, healthyLines }, { end }) {
	const compared = `bloodtrail compared ${readLines} lines with ${healthyLines} healthy ones.`;
	if (problem) return el("p", "drawer-empty", `${compared} It gives no answer, because ${problem}.`);
	if (lines.length === 0) return el("p", "drawer-empty", `Nothing new. The same kinds of lines appear in ${words}. ${compared}`);

	const clock = (line) => (line.at ? formatClock(Date.parse(line.at)) : "—");
	const beforeEnd = (line) => `${formatAge(ageAt(end.endedAt, line.at))} before end`;
	const rows = lines.map((line) => {
		const row = button(
			line.isProblem ? "event-row new-line warn" : "event-row new-line",
			el("span", "event-age", end && line.at ? beforeEnd(line) : clock(line)),
			el("span", "event-reason", line.count > 1 ? `×${line.count}` : ""),
			el("span", "event-msg", line.text),
		);
		row.dataset.line = line.number;
		row.title = `Printed at ${clock(line)}. Show it in the log.`;
		return row;
	});
	const more = hidden > 0 ? ` ${hidden} more ${hidden === 1 ? "kind of line is" : "kinds of lines are"} new.` : "";
	return el(
		"div",
		"",
		el("p", "log-note", `These lines do not appear in ${words}.`),
		el("div", "event-list", ...rows),
		el("p", "log-note", `${compared}${more}`),
	);
}
