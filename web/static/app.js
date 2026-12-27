import { $, el, button, patchChildren } from "./dom.js";
import { drawerContents, listOf } from "./drawer.js";
import { ageAt, formatAge, formatCPU, formatMemory, formatMoment, formatPercent, formatShortClock } from "./format.js";
import { hashUnit, Places } from "./layout.js";
import { Link } from "./link.js";
import { LogReader } from "./logs.js";
import { Motion } from "./motion.js";
import { MicroscopeRenderer } from "./renderer.js";
import { lastEndedRun } from "./runs.js";
import {
	SPEEDS,
	availableWindows,
	clusterMarks,
	fractionAtTime,
	isInGap,
	nextPlaybackTime,
	parseTimeline,
	stepMark,
	summarizePeriod,
	timeAtFraction,
	timelineWindow,
} from "./timeline.js";
import { attentionLabel, attentionList, copiesOf, eventSource, heirOf, isFailedJob, needsEventsForWhy, successNote, whyMissing } from "./workloads.js";

const TAU = 2 * Math.PI;
const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));

const canvas = $("scope");
const tooltip = $("tooltip");
const banner = $("banner");
const drawer = $("drawer");
const drawerBody = $("drawer-body");
const timelineEl = $("timeline");
const tlTrack = $("tl-track");
const tlTip = $("tl-tip");
const renderer = new MicroscopeRenderer(canvas, $("portrait"));

const HELP = $("help").textContent;
const MIN_ZOOM = 0.75;
const MAX_ZOOM = 6.0;
const EVENTS_REFRESH_MS = 8000;
const TIMELINE_REFRESH_MS = 60_000;
const PLAYBACK_TICK_MS = 250;
const AWAY_MIN_MS = 30 * 60_000;
const SEEN_STEP_MS = 30_000;
const LONGEST_MOVE_MS = 2 * 60_000; // Between two pictures further apart, cells would only fly around.

const POD_DEFAULTS = {
	lastExit: "",
	podIp: "",
	ownerKind: "",
	ownerName: "",
	qosClass: "",
	containers: [],
	volumes: [],
	services: [],
	ingresses: [],
	certificates: [],
	cpuHistory: [],
	memHistory: [],
};
const JOB_DEFAULTS = { timeZone: "", failing: false, running: false, suspended: false, runs: [] };
const NODE_DEFAULTS = { kubeletVersion: "", roles: [], warnings: [], reqCpuMilli: 0, reqMemBytes: 0, cpuHistory: [], memHistory: [] };

const state = {
	mode: "simulation",
	liveContexts: [],
	simContexts: [],
	activeContext: { live: "", simulation: "eks" },
	liveError: "",
	records: false,
	snapshot: null,
	liveSnapshot: null,
	timelineRaw: null,
	timeline: null,
	timelineWindow: null,
	timelineClusters: [],
	timelineRangeMs: null,
	timelineMarkCount: -1,
	timelineLoadedAt: 0,
	awaySinceMs: 0,
	notedAt: 0,
	summaryMark: null,
	replay: null,
	tlDragging: false,
	nodes: [],
	pods: [],
	platelets: [], // the scheduled jobs
	byId: new Map(), // pods and scheduled jobs
	edges: [],
	problems: [],
	picked: null,
	hover: null,
	playing: !window.matchMedia("(prefers-reduced-motion: reduce)").matches,
	stale: false,
	clock: 0,
	lastFrame: 0,
	traits: new Map(),
	places: new Map(),
	motion: new Motion(),
	drawerOpen: false,
	drawerTab: "connections",
	drawerShows: "",
	eventsCache: new Map(),
	cam: { zoom: 1, targetZoom: 1, tx: 0, ty: 0, targetTx: 0, targetTy: 0 },
	pointers: new Map(),
	pointerAt: { x: 0, y: 0 },
	drag: { moved: false, startX: 0, startY: 0, origTx: 0, origTy: 0 },
};

const link = new Link({ onSnapshot: receiveLiveSnapshot, onChange: showLink });
const logReader = new LogReader({ read: readLog, onChange: redrawLiveTab });
const seenLogs = new WeakSet();

// Every cell keeps its own look, whatever the cluster does.
function traitsOf(id) {
	let t = state.traits.get(id);
	if (!t) {
		t = {
			phase: hashUnit(id, 11) * TAU,
			rot: hashUnit(id, 29) * TAU,
			tilt: hashUnit(id, 47),
			tone: hashUnit(id, 71),
			vr: hashUnit(id, 97),
		};
		state.traits.set(id, t);
	}
	return t;
}

function renderOptions() {
	return {
		showMicroLabels: state.mode === "live",
		dimUnrelated: state.mode === "live" || state.drawerOpen || !!state.hover,
	};
}

function clampCameraTarget() {
	const cam = state.cam;
	cam.targetZoom = clamp(cam.targetZoom, MIN_ZOOM, MAX_ZOOM);
	if (cam.targetZoom <= 1.001) {
		const w = renderer.width || 0;
		const h = renderer.height || 0;
		if (Math.abs(cam.targetZoom - 1) < 0.015) {
			cam.targetZoom = 1;
			cam.targetTx = 0;
			cam.targetTy = 0;
			return;
		}
		const maxPanX = w * 0.25;
		const maxPanY = h * 0.25;
		const cx = w * 0.5 * (1 - cam.targetZoom);
		const cy = h * 0.5 * (1 - cam.targetZoom);
		cam.targetTx = clamp(cam.targetTx, cx - maxPanX, cx + maxPanX);
		cam.targetTy = clamp(cam.targetTy, cy - maxPanY, cy + maxPanY);
		return;
	}
	const w = renderer.width || 0;
	const h = renderer.height || 0;
	const padX = w * 0.45;
	const padY = h * 0.45;
	cam.targetTx = clamp(cam.targetTx, w * (1 - cam.targetZoom) - padX, padX);
	cam.targetTy = clamp(cam.targetTy, h * (1 - cam.targetZoom) - padY, padY);
}

function resetCamera(instant = false) {
	const cam = state.cam;
	cam.targetZoom = 1;
	cam.targetTx = 0;
	cam.targetTy = 0;
	if (instant) {
		cam.zoom = 1;
		cam.tx = 0;
		cam.ty = 0;
	}
	updateZoomPill();
	redrawFrame();
}

function zoomAt(screenX, screenY, factor) {
	const cam = state.cam;
	const oldZoom = cam.targetZoom;
	const nextZoom = clamp(oldZoom * factor, MIN_ZOOM, MAX_ZOOM);
	if (Math.abs(nextZoom - oldZoom) < 0.0005) return;

	// Anchor the exact world point under the cursor so the universe expands cleanly around it.
	const wx = (screenX - cam.targetTx) / oldZoom;
	const wy = (screenY - cam.targetTy) / oldZoom;
	cam.targetZoom = nextZoom;
	cam.targetTx = screenX - wx * nextZoom;
	cam.targetTy = screenY - wy * nextZoom;
	clampCameraTarget();
	updateZoomPill();
}

function zoomCenter(factor) {
	zoomAt(renderer.width * 0.5, renderer.height * 0.5, factor);
}

function focusCameraOn(item) {
	if (!item || state.cam.targetZoom <= 1.05) return;
	const wx = item.cx ?? item.x;
	const wy = item.cy ?? item.y;
	if (!wx && !wy) return;
	const sx = wx * state.cam.targetZoom + state.cam.targetTx;
	const sy = wy * state.cam.targetZoom + state.cam.targetTy;
	const marginX = renderer.width * 0.16;
	const marginY = renderer.height * 0.16;
	if (sx < marginX || sx > renderer.width - marginX || sy < marginY || sy > renderer.height - marginY) {
		state.cam.targetTx = renderer.width * 0.5 - wx * state.cam.targetZoom;
		state.cam.targetTy = renderer.height * 0.5 - wy * state.cam.targetZoom;
		clampCameraTarget();
	}
}

function updateZoomPill() {
	const pill = $("zoom-pill");
	const z = state.cam.targetZoom;
	const shifted = Math.abs(state.cam.targetTx) > 4 || Math.abs(state.cam.targetTy) > 4;
	const isZoomed = !(Math.abs(z - 1) < 0.02 && !shifted);
	$("view").classList.toggle("zoomed", isZoomed);
	if (!isZoomed) {
		pill.hidden = true;
	} else {
		pill.hidden = false;
		pill.textContent = `${z.toFixed(1)}× · Reset`;
	}
}

function stepCamera() {
	const cam = state.cam;
	const dz = cam.targetZoom - cam.zoom;
	const dx = cam.targetTx - cam.tx;
	const dy = cam.targetTy - cam.ty;
	if (Math.abs(dz) < 0.0008 && Math.abs(dx) < 0.15 && Math.abs(dy) < 0.15) {
		const changed = cam.zoom !== cam.targetZoom || cam.tx !== cam.targetTx || cam.ty !== cam.targetTy;
		cam.zoom = cam.targetZoom;
		cam.tx = cam.targetTx;
		cam.ty = cam.targetTy;
		return changed;
	}
	const ease = 0.24;
	cam.zoom += dz * ease;
	cam.tx += dx * ease;
	cam.ty += dy * ease;
	return true;
}

function redrawFrame() {
	renderer.draw(state, renderOptions());
}

function updatePlayButton() {
	const btn = $("play");
	btn.innerHTML =
		'<svg viewBox="0 0 20 20" fill="currentColor"><path d="' +
		(state.playing ? "M4 3h4v14H4zm8 0h4v14h-4Z" : "M4 2 17 10 4 18Z") +
		'"/></svg>';
	btn.title = state.playing ? "Pause motion" : "Resume motion";
	btn.setAttribute("aria-label", btn.title);
}

// Shows how fresh the picture is. Stale cells stop moving and fade, so they never pass for live ones.
function showLink() {
	const btn = $("state");
	const live = state.mode === "live";
	if (live && state.replay) {
		setText(btn, "Replay");
		btn.className = "state replay";
		btn.disabled = false;
		btn.title = "Return to live cluster";
		state.stale = false;
		$("view").classList.remove("stale");
		showBanner(state.replay.error || "");
		return;
	}
	const status = live ? link.describe() : { state: "simulation", label: "Simulation", note: "" };
	setText(btn, status.label);
	btn.className = `state ${status.state}`;
	btn.disabled = !live && state.liveContexts.length === 0;
	btn.title = live ? "Switch to simulation clusters" : btn.disabled ? state.liveError || "No kubeconfig contexts detected" : "Switch to live Kubernetes cluster";

	const wasStale = state.stale;
	state.stale = status.state === "stale";
	$("view").classList.toggle("stale", state.stale);
	showBanner(status.note);
	if (state.stale && !wasStale) announce(status.note);
	if (wasStale && status.state === "live") announce("Live again.");
}

function showBanner(note) {
	setText(banner, note);
	banner.hidden = !note;
}

function setText(node, text) {
	if (node.textContent !== text) node.textContent = text;
}

// Speaks through the hidden status line, so screen readers hear changes and not every refresh.
function announce(text) {
	setText($("announce"), text);
}

function renderTabs() {
	const nav = $("tabs");
	const list = state.mode === "live" ? state.liveContexts : state.simContexts;
	const active = state.activeContext[state.mode];
	nav.setAttribute("aria-label", state.mode === "live" ? "Live clusters" : "Simulated clusters");

	const tabs = list.map((item) => {
		const btn = button("", item.label);
		btn.title = item.id;
		btn.setAttribute("aria-pressed", String(item.id === active));
		btn.addEventListener("click", () => openContext(item.id));
		return btn;
	});
	nav.replaceChildren(...tabs);
	if (state.mode !== "live" || nav.scrollWidth <= nav.clientWidth + 1) return;

	const menu = el("select", "cluster-menu", ...list.map((item) => el("option", "", item.label)));
	list.forEach((item, i) => {
		menu.options[i].value = item.id;
	});
	menu.value = active;
	menu.setAttribute("aria-label", "Cluster");
	menu.addEventListener("change", () => openContext(menu.value));
	nav.replaceChildren(menu);
}

function openContext(id) {
	if (state.activeContext[state.mode] === id && state.snapshot?.contextId === id) return;
	selectContext(state.mode, id);
}

function placesFor(snap) {
	const key = `${state.mode}|${snap.contextId}`;
	if (!state.places.has(key)) state.places.set(key, new Places());
	const live = state.places.get(key);
	return state.replay ? (state.replay.places ??= live.copy()) : live;
}

function nodeTrouble(node) {
	if (node.virtualGroup) return "";
	return node.ready ? node.warnings.join(", ") : "NotReady";
}

function receiveLiveSnapshot(snap) {
	state.liveSnapshot = snap;
	if (state.mode === "live" && state.records) {
		const markCount = snap.markCount || 0;
		const age = Date.now() - state.timelineLoadedAt;
		const needsFirst = !state.timeline?.spans.length && age > 4000;
		if (!state.timelineRaw || markCount !== state.timelineMarkCount || age > TIMELINE_REFRESH_MS || needsFirst) {
			state.timelineMarkCount = markCount;
			loadTimeline(snap.contextId);
		} else {
			refreshTimelineView();
		}
	}
	if (!state.replay) {
		applySnapshot(snap);
	}
}

function applySnapshot(snap, { selectId = "" } = {}) {
	const nodes = snap.nodes.map((raw) => {
		const node = { ...NODE_DEFAULTS, ...raw, hit: null };
		node.trouble = nodeTrouble(node);
		node.pods = raw.pods.map((p) => ({ ...POD_DEFAULTS, ...p, ...traitsOf(p.id), node }));
		return node;
	});
	const pods = nodes.flatMap((n) => n.pods);
	const platelets = (snap.cronJobs || []).map((raw) => ({ ...JOB_DEFAULTS, ...raw, ...traitsOf(raw.id), shortName: raw.name, note: successNote(raw, snap.updatedAt) }));
	const byId = new Map([...pods, ...platelets].map((item) => [item.id, item]));
	const findById = (id) => (id ? byId.get(id) || nodes.find((n) => n.id === id) || null : null);
	const findAgain = (item) => item && findById(item.id);

	const before = { problems: attentionLabel(state.problems), status: state.picked?.status, pickedId: state.picked?.id };
	const isUpdate = state.snapshot !== null;
	const passedMs = isUpdate ? Date.parse(snap.updatedAt) - Date.parse(state.snapshot.updatedAt) : 0;
	const isJump = !isUpdate || !isMoving() || Math.abs(passedMs) > LONGEST_MOVE_MS;
	Object.assign(state, { snapshot: snap, nodes, pods, platelets, byId, edges: snap.edges || [], problems: attentionList(nodes, pods, platelets) });

	placesFor(snap).settle(nodes, snap.source !== "simulation", passedMs < 0);
	state.motion.follow(nodes, { isJump });
	placeCells();
	showCounts(snap);

	const heir = state.picked?.node && heirOf(state.picked, pods, platelets);
	state.picked = findById(selectId) || findAgain(state.picked) || heir || firstPick(snap);
	if (state.picked?.id !== before.pickedId) logReader.reset();
	state.hover = findAgain(state.hover);
	showTooltip();
	renderInspector();

	if (!isUpdate || state.replay) return;
	if (state.picked && before.status !== undefined && before.status !== state.picked.status) {
		announce(`${state.picked.name} is now ${state.picked.status}.`);
	} else if (before.problems !== attentionLabel(state.problems)) {
		announce(attentionLabel(state.problems));
	}
}

function firstPick(snap) {
	// In live healthy clusters, default to an edge gateway pod (like traefik) so veins appear immediately.
	const gateway = snap.source === "simulation" ? null : state.pods.find((p) => p.hasLoadBalancer);
	return state.problems.find((p) => p.mode === 2 || p.mode === 4) || state.problems[0] || gateway || state.pods[0] || state.nodes[0] || null;
}

function placeCells() {
	if (!renderer.fit() || !state.snapshot) return;
	placesFor(state.snapshot).layout(state.nodes, state.platelets, renderer.width, renderer.height, renderer.small);
}

function showCounts(snap) {
	$("stats").hidden = false;
	setText($("cluster"), snap.distro && snap.source !== "simulation" ? `${snap.clusterName} · ${snap.distro}` : snap.clusterName);
	setText($("nodes"), String(snap.nodeCount));
	setText($("nodes-label"), snap.nodeCount === 1 ? "node" : "nodes");
	setText($("count"), `${snap.podsReady} / ${snap.podsTotal}`);
	const clear = state.problems.length === 0;
	const label = attentionLabel(state.problems);
	setText($("acount"), clear ? label : `${label} ›`);
	$("alerts").disabled = clear;
	$("alerts").classList.toggle("clear", clear);
	$("alerts").classList.toggle("calm", !clear && state.problems.every((p) => p.mode === 1));
	$("key-missing").hidden = !state.pods.some((p) => p.mode === 4);
	$("key-job").hidden = state.platelets.length === 0;

	const missing = snap.missing || [];
	setText($("help"), missing.length > 0 ? `Can't read ${listOf(missing.map((m) => m.source))}` : HELP);
	$("help").title = missing.map((m) => `${m.source}: ${m.reason}`).join("\n");
}

function edgesOf(item) {
	return item ? state.edges.filter((e) => e.fromPodId === item.id || e.toPodId === item.id) : [];
}

function select(item) {
	if (state.picked?.id !== item?.id) logReader.reset();
	state.picked = item;
	renderInspector();
	if (item) announce(`${item.name}, ${item.trouble || item.status}`);
}

// The events are from now, so during playback they can't explain a pod that was missing back then.
function whyOf(item) {
	return item ? whyMissing(item, state.replay ? null : state.eventsCache.get(cacheKey(item))) : "";
}

function inspectorStats(item) {
	const moment = state.snapshot.updatedAt;
	const since = (timestamp, otherwise) => (timestamp ? `${formatAge(ageAt(moment, timestamp))} ago` : otherwise);
	if (item.pods) {
		return [
			["Pods ready", `${item.podsReady} / ${item.podsTotal}`],
			["CPU", formatPercent(item.cpuPercent)],
			["Memory", formatPercent(item.memPercent)],
			["Age", formatAge(ageAt(moment, item.createdAt))],
		];
	}
	const why = ["Why", whyOf(item) || "—"];
	if (!item.node) {
		const lastRun = ["Last run", since(item.lastRunAt, "Never")];
		return [["Last success", since(item.lastSuccessAt, "Never")], ["Schedule", item.schedule], needsEventsForWhy(item) ? why : lastRun];
	}
	if (item.mode === 4) {
		const copies = copiesOf(item, state.pods);
		const { since: missingSince } = item.absence;
		const time = isFailedJob(item) ? ["Failed", since(missingSince, "—")] : ["Missing for", formatAge(ageAt(moment, missingSince))];
		return copies ? [["Copies ready", `${copies.ready} / ${copies.wanted}`], time, why] : [time, why];
	}
	const lastRestart = item.lastRestartAt ? ` · ${since(item.lastRestartAt)}` : "";
	const restarts = ["Restarts", String(item.restarts), lastRestart, lastEndedRun(item) ? "why-restarted" : ""];
	if (item.mode === 2) {
		return [["Node", item.nodeName || "—"], ["Last exit", item.lastExit || "—"], restarts];
	}
	return [
		["Node", item.nodeName || "—"],
		["CPU", formatCPU(item.cpuMilli), item.cpuMilli != null && item.cpuLimitMilli ? ` / ${formatCPU(item.cpuLimitMilli)}` : ""],
		["Memory", formatMemory(item.memBytes), item.memBytes != null && item.memLimitBytes ? ` / ${formatMemory(item.memLimitBytes)}` : ""],
		restarts,
	];
}

function renderInspector() {
	const item = state.picked;
	setText($("path"), item ? item.name : "No workloads");
	setText($("kind"), describeKind(item));
	setText($("status"), item ? item.trouble || item.status : "Empty");
	const isBad = item && (item.pods ? item.trouble || !item.ready : item.mode === 2 || item.mode === 4 || item.failing);
	$("status").className = isBad ? "warn" : "";

	const stats = item ? inspectorStats(item) : [];
	const longest = Math.max(...stats.map(([, value]) => value.length));
	patchChildren(
		$("metrics"),
		stats.map(([label, value, detail, action]) => {
			const text = el("b", "", value, detail ? el("span", "dim", detail) : null);
			const isLongest = value.length === longest;
			if (isLongest) text.title = value;
			if (!action) return el("div", isLongest ? "longest" : "", el("small", "", label), text);
			const btn = button("stat-link", text);
			btn.id = action;
			btn.title = "Show why it restarted";
			return el("div", "", el("small", "", label), btn);
		}),
	);

	const linkCount = edgesOf(item).length;
	setText($("details-label"), linkCount > 0 ? `Details · ${linkCount}` : "Details");
	const canPage = item && peersOf(item).length > 1;
	$("prev").disabled = !canPage;
	$("next").disabled = !canPage;

	renderer.drawPortrait(item);
	redrawFrame();
	if (state.drawerOpen) renderDrawer();
	const showsEvents = state.drawerOpen && state.drawerTab === "live";
	if (item && (showsEvents || (needsEventsForWhy(item) && !state.replay))) loadEvents(item);
}

function describeKind(item) {
	if (!item) return "Cluster";
	if (item.pods) return item.virtualGroup ? "Pending" : "Node";
	return item.node ? item.ns : `${item.ns} · CronJob`;
}

// The items that previous and next step through.
function peersOf(item) {
	if (item.pods) return state.nodes;
	return item.node ? state.pods : state.platelets;
}

function setDrawerOpen(open) {
	state.drawerOpen = open;
	drawer.hidden = !open;
	$("details-btn").setAttribute("aria-expanded", String(open));
	renderInspector();
}

function toggleDrawer() {
	setDrawerOpen(!state.drawerOpen);
}

function setDrawerTab(tab) {
	state.drawerTab = tab;
	for (const btn of drawer.querySelectorAll(".drawer-tabs button")) {
		btn.setAttribute("aria-selected", String(btn.dataset.tab === tab));
	}
	renderInspector();
}

function cacheKey(item) {
	return [state.mode, state.activeContext[state.mode], item.id].join("|");
}

function renderDrawer() {
	const item = state.picked;
	const logs = item?.node && item.mode !== 4 && state.drawerTab === "live" ? logReader.view(item, state.pods) : null;
	const contents = drawerContents({
		tab: state.drawerTab,
		item,
		edges: edgesOf(item),
		byId: state.byId,
		pods: state.pods,
		missing: state.snapshot?.missing || [],
		why: whyOf(item),
		moment: state.snapshot?.updatedAt,
		events: item && state.eventsCache.get(cacheKey(item)),
		logs,
		isReplaying: !!state.replay,
	});
	const shows = `${item?.id}|${state.drawerTab}`;
	if (shows === state.drawerShows) {
		patchChildren(drawerBody, contents);
	} else {
		drawerBody.replaceChildren(...contents);
		drawerBody.scrollTop = 0;
		state.drawerShows = shows;
	}
	const picker = $("log-container");
	if (picker && picker.value !== logs.container.name) picker.value = logs.container.name;

	const text = drawerBody.querySelector(".log-pre");
	if (!text || seenLogs.has(text)) return;
	seenLogs.add(text);
	text.scrollTop = text.scrollHeight;
}

async function getJSON(path, params) {
	const res = await fetch(`${path}?${new URLSearchParams(params)}`);
	const data = await res.json();
	if (!res.ok) throw new Error(data.error || `${path} answered ${res.status}`);
	return data;
}

function redrawLiveTab() {
	if (state.drawerOpen && state.drawerTab === "live") renderDrawer();
}

async function loadEvents(item) {
	const key = cacheKey(item);
	const known = state.eventsCache.get(key);
	if (known && Date.now() - known.askedAt < EVENTS_REFRESH_MS) return;
	if (known) known.askedAt = Date.now();

	const entry = { askedAt: Date.now(), list: [], error: "" };
	try {
		const data = await getJSON("/api/events", { source: state.mode, context: state.activeContext[state.mode], ...eventSource(item) });
		entry.list = data.events || [];
	} catch (err) {
		entry.error = err.message;
	}
	state.eventsCache.set(key, entry);
	if (state.picked && cacheKey(state.picked) === key) renderInspector();
}

function readLog(pod, container, { isEarlier, fromStart = false }) {
	return getJSON("/api/logs", {
		source: state.mode,
		context: state.activeContext[state.mode],
		namespace: pod.ns,
		pod: pod.name,
		container: container.name,
		run: isEarlier ? "earlier" : "newest",
		part: fromStart ? "start" : "end",
	});
}

// Shows the picked log or comparison, reads it first when needed, and moves it into view.
async function openLogs({ reload = false, line = 0 } = {}) {
	const pod = state.picked;
	const view = logReader.view(pod, state.pods);
	if (reload || !view.entry) await logReader.load(view);
	else renderDrawer();
	if (state.picked?.id !== pod.id || !$("log-section")) return;
	drawerBody.scrollTop = $("log-section").offsetTop - drawerBody.offsetTop;
	if (line) showLogLine(line);
}

// Selects one line of the log, so it stands out, and scrolls to it.
function showLogLine(number) {
	const text = drawerBody.querySelector(".log-pre")?.firstChild;
	if (!text) return;
	const start = text.data.split("\n", number - 1).reduce((sum, line) => sum + line.length + 1, 0);
	const end = text.data.indexOf("\n", start);
	const range = document.createRange();
	range.setStart(text, start);
	range.setEnd(text, end < 0 ? text.length : end);
	getSelection().removeAllRanges();
	getSelection().addRange(range);
	const box = text.parentElement;
	box.scrollTop += range.getBoundingClientRect().top - box.getBoundingClientRect().top - box.clientHeight / 2;
}

function explainRestart() {
	const { container, run } = lastEndedRun(state.picked);
	logReader.pick({ container: container.name, startedAt: run.startedAt, isComparing: true });
	setDrawerOpen(true);
	setDrawerTab("live");
	openLogs();
}

function cycle(items, delta) {
	if (!items.length) return;
	const idx = items.indexOf(state.picked);
	select(items[idx < 0 ? 0 : (idx + delta + items.length) % items.length]);
}

function seenStorageKey(contextId) {
	return `culture:seen:${contextId}`;
}

function readSeenAt(contextId) {
	try {
		return Number(localStorage.getItem(seenStorageKey(contextId)) || 0);
	} catch {
		return 0;
	}
}

function writeSeenAt(contextId, ms) {
	try {
		localStorage.setItem(seenStorageKey(contextId), String(ms));
	} catch {}
}

// Notes that somebody uses the page. After a long absence, the summary tells what happened since.
function noteReader() {
	const now = Date.now();
	if (state.mode !== "live" || document.hidden || now - state.notedAt < SEEN_STEP_MS) return;
	state.notedAt = now;
	const contextId = state.activeContext.live;
	const lastSeen = readSeenAt(contextId);
	writeSeenAt(contextId, now);
	if (!lastSeen || now - lastSeen < AWAY_MIN_MS) return;
	state.awaySinceMs = lastSeen;
	refreshTimelineView();
}

async function loadTimeline(contextId) {
	if (!state.records || state.mode !== "live" || !contextId) return;
	state.timelineLoadedAt = Date.now();
	try {
		const raw = await getJSON("/api/timeline", { source: "live", context: contextId });
		if (state.mode !== "live" || state.activeContext.live !== contextId) return;
		state.timelineRaw = raw;
		refreshTimelineView();
	} catch {
		if (state.mode === "live" && state.activeContext.live === contextId && !state.timelineRaw) {
			renderTimeline();
		}
	}
}

function refreshTimelineView() {
	const liveNowMs = state.liveSnapshot?.updatedAt ? Date.parse(state.liveSnapshot.updatedAt) : 0;
	state.timeline = state.timelineRaw ? parseTimeline(state.timelineRaw, liveNowMs) : null;
	renderTimeline();
}

function updateTimelinePlayButton() {
	const playing = !!state.replay?.playing;
	const btn = $("tl-play");
	btn.innerHTML =
		'<svg viewBox="0 0 16 16" fill="currentColor"><path d="' +
		(playing ? "M3.5 2.5h3v11h-3zm6 0h3v11h-3Z" : "M4 2.5 13.5 8 4 13.5Z") +
		'"/></svg>';
	btn.title = playing ? "Pause playback" : "Play back recording";
	btn.setAttribute("aria-label", btn.title);
}

function renderTimeline() {
	const show = state.mode === "live" && state.records && state.timeline?.spans.length > 0;
	timelineEl.hidden = !show;
	if (!show) return;

	const now = Date.now();
	const isReplaying = !!state.replay;
	timelineEl.classList.toggle("replaying", isReplaying);

	const win = timelineWindow(state.timeline, {
		rangeMs: state.timelineRangeMs,
		focusMs: isReplaying ? state.replay.atMs : null,
	});
	state.timelineWindow = win;
	if (!win) {
		timelineEl.hidden = true;
		return;
	}

	const clusters = clusterMarks(win.marks, 0.008);
	state.timelineClusters = clusters;
	const headMs = isReplaying ? state.replay.atMs : win.totalEnd;
	const headFrac = fractionAtTime(win, headMs);

	patchChildren(
		$("tl-spans"),
		win.spans.map((s) => {
			const bar = el("div", "tl-span");
			bar.style.left = `${s.left * 100}%`;
			bar.style.width = `${s.width * 100}%`;
			return bar;
		}),
	);

	patchChildren(
		$("tl-marks"),
		clusters.map((c, i) => {
			const active = isReplaying && Math.abs(c.atMs - replayedMs()) <= 2000;
			const tick = button(`tl-mark ${c.kind}${active ? " active" : ""}`);
			tick.style.left = `${c.x * 100}%`;
			tick.dataset.index = String(i);
			tick.setAttribute("aria-label", `${formatMoment(c.atMs, now)} · ${c.label}`);
			return tick;
		}),
	);

	$("tl-head").style.left = `${headFrac * 100}%`;
	tlTrack.setAttribute("aria-valuenow", String(Math.round(headFrac * 100)));
	tlTrack.setAttribute("aria-valuetext", isReplaying ? formatMoment(headMs, now) : "Live");

	setText($("tl-start"), formatShortClock(win.start, now));
	setText($("tl-end"), win.end >= win.totalEnd - 1500 ? "Now" : formatShortClock(win.end, now));

	const windows = availableWindows(win.totalMs);
	const effectiveRange = state.timelineRangeMs ?? (win.totalMs <= 12 * 3_600_000 ? 0 : null);
	patchChildren(
		$("tl-ranges"),
		windows.map((w) => {
			const btn = button("", w.label);
			btn.dataset.range = String(w.ms);
			btn.setAttribute("aria-pressed", String(effectiveRange === w.ms));
			return btn;
		}),
	);

	updateTimelinePlayButton();
	$("tl-prev").disabled = !stepMark(state.timeline.marks, isReplaying ? replayedMs() : headMs, -1);
	$("tl-next").disabled = !isReplaying && !stepMark(state.timeline.marks, headMs, 1);

	const speedBtn = $("tl-speed");
	speedBtn.hidden = !isReplaying;
	if (isReplaying) setText(speedBtn, `${state.replay.speed}×`);
	$("tl-live").hidden = !isReplaying;

	const summaryBtn = $("tl-summary");
	const noteEl = $("tl-note");
	if (isReplaying) {
		summaryBtn.hidden = true;
		noteEl.hidden = false;
		const when = formatMoment(replayedMs(), now);
		let text = `Replaying ${when}`;
		if (state.replay.error) text = `${when} · ${state.replay.error}`;
		else if (state.replay.mark) text = `${when} · ${state.replay.mark.label}`;
		else if (isInGap(state.timeline.spans, state.replay.atMs)) text = `${when} · Nothing recorded here, showing last state before gap`;
		else if (state.replay.loading) text = `${when} · Loading…`;
		setText(noteEl, text);
	} else {
		const summary = summarizePeriod(state.timeline, { sinceMs: state.awaySinceMs, nowMs: now });
		state.summaryMark = summary?.mark || null;
		if (summary?.mark) {
			summaryBtn.hidden = false;
			noteEl.hidden = true;
			setText(summaryBtn, summary.text);
			summaryBtn.className = summary.notable ? "tl-summary notable" : "tl-summary";
			summaryBtn.title = `Jump to ${summary.mark.text}`;
		} else {
			summaryBtn.hidden = true;
			noteEl.hidden = false;
			setText(noteEl, summary ? summary.text : "");
		}
	}
}

// A mark names the moment when something happened. The picture that shows it is from a little later.
const replayedMs = () => state.replay.mark?.atMs ?? state.replay.atMs;

function stopReplayTimer() {
	if (state.replay?.timer) {
		clearInterval(state.replay.timer);
		state.replay.timer = 0;
	}
}

function seekTo(atMs, { mark = null, focusId = "" } = {}) {
	if (!state.timeline?.spans.length) return;
	const clamped = clamp(Math.round(atMs), state.timeline.earliest, state.timeline.latest);
	if (!state.replay) {
		state.replay = {
			atMs: clamped,
			playing: false,
			speed: 60,
			mark,
			focusId,
			loading: false,
			error: "",
			inFlight: false,
			pendingAt: null,
			timer: 0,
		};
	} else {
		state.replay.atMs = clamped;
		state.replay.mark = mark;
		if (focusId) state.replay.focusId = focusId;
	}
	showLink();
	renderTimeline();
	fetchReplay(clamped);
}

async function fetchReplay(atMs) {
	const r = state.replay;
	if (!r) return;
	if (r.inFlight) {
		r.pendingAt = atMs;
		return;
	}
	r.inFlight = true;
	r.pendingAt = null;
	r.loading = true;
	r.error = "";
	const contextId = state.activeContext.live;
	try {
		const snap = await getJSON("/api/replay", { source: "live", context: contextId, at: new Date(atMs).toISOString() });
		if (state.replay !== r || state.mode !== "live" || state.activeContext.live !== contextId) return;
		r.inFlight = false;
		r.loading = false;
		const selectId = r.focusId;
		r.focusId = "";
		applySnapshot(snap, { selectId });
		showLink();
		renderTimeline();
	} catch (err) {
		if (state.replay !== r) return;
		r.inFlight = false;
		r.loading = false;
		r.error = err.message;
		showLink();
		renderTimeline();
	}
	if (state.replay === r && r.pendingAt != null) {
		const next = r.pendingAt;
		r.pendingAt = null;
		fetchReplay(next);
	}
}

function exitReplay() {
	if (!state.replay) return;
	stopReplayTimer();
	state.replay = null;
	if (state.liveSnapshot) applySnapshot(state.liveSnapshot);
	showLink();
	renderTimeline();
	announce("Back to live.");
}

function jumpToMark(mark) {
	if (!mark) return;
	const label = mark.label || mark.text;
	seekTo(mark.seenMs, { mark: { ...mark, label }, focusId: mark.id || "" });
}

function stepTimelineMark(direction) {
	if (!state.timeline?.spans.length) return;
	const current = state.replay ? replayedMs() : state.timeline.latest;
	const found = stepMark(state.timeline.marks, current, direction);
	if (found) {
		if (state.replay?.playing) {
			stopReplayTimer();
			state.replay.playing = false;
		}
		jumpToMark(found);
	} else if (direction > 0 && state.replay) {
		exitReplay();
	}
}

function toggleReplayPlay() {
	if (!state.timeline?.spans.length) return;
	if (state.replay?.playing) {
		stopReplayTimer();
		state.replay.playing = false;
		renderTimeline();
		return;
	}
	if (!state.replay) {
		const win = state.timelineWindow || timelineWindow(state.timeline);
		const first = win?.marks[0];
		const startAt = first ? Math.max(win.start, first.atMs - 120_000) : win.start;
		seekTo(startAt);
	}
	state.replay.playing = true;
	stopReplayTimer();
	state.replay.timer = setInterval(() => {
		const r = state.replay;
		if (!r || !r.playing || !state.timeline) {
			stopReplayTimer();
			return;
		}
		if (r.inFlight) return;
		const prev = r.atMs;
		const next = nextPlaybackTime(state.timeline.spans, prev, PLAYBACK_TICK_MS * r.speed);
		if (next == null) {
			exitReplay();
			return;
		}
		const crossed = state.timeline.marks.find((m) => m.seenMs > prev && m.seenMs <= next);
		seekTo(next, { mark: crossed ? { ...crossed, label: crossed.text } : null, focusId: crossed?.id || "" });
	}, PLAYBACK_TICK_MS);
	renderTimeline();
}

function cycleReplaySpeed() {
	if (!state.replay) return;
	const idx = SPEEDS.indexOf(state.replay.speed);
	state.replay.speed = SPEEDS[(idx + 1) % SPEEDS.length];
	renderTimeline();
}

function showTimelineTip(clientX, cluster = null) {
	const win = state.timelineWindow;
	if (!win) return;
	const rect = tlTrack.getBoundingClientRect();
	if (!rect.width) return;
	const frac = clamp((clientX - rect.left) / rect.width, 0, 1);
	const near = cluster || state.timelineClusters.find((c) => Math.abs(c.x - frac) <= 0.012);
	const ms = near ? near.atMs : timeAtFraction(win, frac);
	const now = Date.now();
	setText(tlTip, near ? `${formatMoment(ms, now)} · ${near.label}` : formatMoment(ms, now));
	tlTip.hidden = false;
	const x = near ? near.x * rect.width : frac * rect.width;
	const half = tlTip.offsetWidth / 2;
	tlTip.style.left = `${clamp(x, half + 2, rect.width - half - 2)}px`;
}

function selectContext(mode, contextId) {
	stopReplayTimer();
	Object.assign(state, {
		mode,
		snapshot: null,
		liveSnapshot: null,
		timelineRaw: null,
		timeline: null,
		timelineWindow: null,
		timelineClusters: [],
		timelineRangeMs: null,
		timelineMarkCount: -1,
		timelineLoadedAt: 0,
		awaySinceMs: 0,
		notedAt: 0,
		summaryMark: null,
		replay: null,
		picked: null,
		hover: null,
		problems: [],
	});
	state.activeContext[mode] = contextId;
	resetCamera(true);
	renderTabs();
	renderTimeline();
	link.open(`/api/stream?${new URLSearchParams({ source: mode, context: contextId })}`);
	if (mode === "live" && state.records) loadTimeline(contextId);
	noteReader();
	showLink();
}

function clearHover() {
	state.hover = null;
	showTooltip();
	if (!state.playing) redrawFrame();
}

function showTooltip() {
	const item = state.hover;
	tooltip.hidden = !item;
	canvas.style.cursor = item ? "pointer" : "default";
	if (!item) return;

	let detail = `${item.podsReady} of ${item.podsTotal} pods ready`;
	if (!item.pods) {
		const links = edgesOf(item).length;
		const note = item.note || (item.outdated ? "old version" : "");
		detail = [`${item.ns} / ${item.status}`, note, links ? `${links} ${links === 1 ? "link" : "links"}` : ""].filter(Boolean).join(" · ");
	} else if (item.trouble) {
		detail += ` · ${item.trouble}`;
	}
	patchChildren(tooltip, [document.createTextNode(item.name), el("small", "", detail)]);

	const { x, y } = state.pointerAt;
	tooltip.style.left = `${clamp(x + 15, 4, renderer.width - tooltip.offsetWidth - 5)}px`;
	tooltip.style.top = `${y > tooltip.offsetHeight + 20 ? y - tooltip.offsetHeight - 13 : y + 15}px`;
}

canvas.addEventListener(
	"wheel",
	(e) => {
		e.preventDefault();
		const rect = canvas.getBoundingClientRect();
		// Normalize delta across trackpads (pixels) and stepped mouse wheels (lines).
		const unit = e.deltaMode === 1 ? 28 : e.deltaMode === 2 ? 320 : 1;
		const dy = e.deltaY * unit;
		// Browsers report a trackpad pinch as a wheel turn with Ctrl held, in much smaller steps.
		const factor = e.ctrlKey ? Math.exp(-clamp(dy, -50, 50) * 0.01) : Math.exp(-clamp(dy, -220, 220) * 0.0022);
		clearHover();
		zoomAt(e.clientX - rect.left, e.clientY - rect.top, factor);
	},
	{ passive: false },
);

// Where the fingers hold the picture, and how far apart they are.
function gripOf(pointers) {
	const [a, b = a] = [...pointers.values()];
	return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, spread: Math.hypot(a.x - b.x, a.y - b.y) };
}

canvas.addEventListener("pointerdown", (e) => {
	if (e.button !== 0 && e.button !== 1) return;
	state.pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
	canvas.setPointerCapture(e.pointerId);
	const isPinch = state.pointers.size > 1;
	Object.assign(state.drag, { moved: isPinch, startX: e.clientX, startY: e.clientY });
	if (isPinch) clearHover();
});

canvas.addEventListener("pointermove", (e) => {
	const rect = canvas.getBoundingClientRect();
	state.pointerAt = { x: e.clientX - rect.left, y: e.clientY - rect.top };
	if (state.pointers.has(e.pointerId)) {
		moveGrip(e, rect);
		return;
	}
	if (e.pointerType === "touch") return;
	state.hover = renderer.hitTest(state.nodes, state.platelets, e.clientX, e.clientY);
	showTooltip();
	if (!state.playing) redrawFrame();
});

function moveGrip(e, rect) {
	const { drag, cam, pointers } = state;
	if (!drag.moved && Math.hypot(e.clientX - drag.startX, e.clientY - drag.startY) <= 5) return;
	if (!drag.moved) {
		drag.moved = true;
		clearHover();
	}
	canvas.classList.add("panning");

	const before = gripOf(pointers);
	pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
	const after = gripOf(pointers);
	cam.targetTx += after.x - before.x;
	cam.targetTy += after.y - before.y;
	if (before.spread > 0 && after.spread > 0) {
		zoomAt(after.x - rect.left, after.y - rect.top, after.spread / before.spread);
	}
	clampCameraTarget();
	Object.assign(cam, { zoom: cam.targetZoom, tx: cam.targetTx, ty: cam.targetTy });
	updateZoomPill();
	redrawFrame();
}

function releasePointer(e) {
	state.pointers.delete(e.pointerId);
	if (state.pointers.size === 0) canvas.classList.remove("panning");
}

canvas.addEventListener("pointerup", releasePointer);
canvas.addEventListener("pointercancel", releasePointer);
canvas.addEventListener("pointerleave", () => {
	if (state.pointers.size === 0) clearHover();
});
canvas.addEventListener("click", (e) => {
	if (state.drag.moved) {
		state.drag.moved = false;
		return;
	}
	const hit = renderer.hitTest(state.nodes, state.platelets, e.clientX, e.clientY);
	clearHover();
	if (hit) select(hit);
});
canvas.addEventListener("dblclick", (e) => {
	const hit = renderer.hitTest(state.nodes, state.platelets, e.clientX, e.clientY);
	if (hit) {
		select(hit);
		setDrawerOpen(true);
	}
});

drawerBody.addEventListener("click", (e) => {
	const target = e.target.closest("[data-select], [data-run], [data-line], #log-new, #log-load");
	if (!target) return;
	if (!target.dataset.select) {
		pressLogControl(target);
		return;
	}
	const item = state.byId.get(target.dataset.select);
	if (!item) return;
	select(item);
	if (target.dataset.focus) focusCameraOn(item);
});

function pressLogControl(target) {
	const { run, line } = target.dataset;
	if (run !== undefined) logReader.pick({ startedAt: run, isComparing: false });
	if (line !== undefined) logReader.pick({ isComparing: false });
	if (target.id === "log-new") logReader.pick({ isComparing: target.getAttribute("aria-pressed") !== "true" });
	openLogs({ reload: target.id === "log-load", line: Number(line || 0) });
}

drawerBody.addEventListener("change", (e) => {
	if (e.target.id !== "log-container") return;
	logReader.pick({ container: e.target.value, startedAt: "", isComparing: false });
	openLogs();
});

$("metrics").addEventListener("click", (e) => {
	if (e.target.closest("#why-restarted")) explainRestart();
});

$("zoom-pill").addEventListener("click", () => resetCamera(false));

$("prev").addEventListener("click", () => state.picked && cycle(peersOf(state.picked), -1));
$("next").addEventListener("click", () => state.picked && cycle(peersOf(state.picked), 1));

$("alerts").addEventListener("click", () => cycle(state.problems, 1));
$("details-btn").addEventListener("click", toggleDrawer);
$("drawer-close").addEventListener("click", () => setDrawerOpen(false));
for (const btn of drawer.querySelectorAll(".drawer-tabs button")) {
	btn.addEventListener("click", () => setDrawerTab(btn.dataset.tab));
}

$("play").addEventListener("click", () => {
	state.playing = !state.playing;
	updatePlayButton();
	if (!state.playing) {
		redrawFrame();
	}
});

$("state").addEventListener("click", () => {
	if (state.replay) {
		exitReplay();
		return;
	}
	if (state.mode === "live") {
		selectContext("simulation", state.activeContext.simulation || "eks");
	} else if (state.liveContexts.length > 0) {
		const fallback = state.liveContexts.find((c) => c.current)?.id || state.liveContexts[0].id;
		selectContext("live", state.activeContext.live || fallback);
	}
});

$("tl-live").addEventListener("click", exitReplay);
$("tl-play").addEventListener("click", toggleReplayPlay);
$("tl-prev").addEventListener("click", () => stepTimelineMark(-1));
$("tl-next").addEventListener("click", () => stepTimelineMark(1));
$("tl-speed").addEventListener("click", cycleReplaySpeed);
$("tl-summary").addEventListener("click", () => jumpToMark(state.summaryMark));

$("tl-ranges").addEventListener("click", (e) => {
	const btn = e.target.closest("button[data-range]");
	if (!btn) return;
	state.timelineRangeMs = Number(btn.dataset.range);
	renderTimeline();
});

$("tl-marks").addEventListener("click", (e) => {
	const btn = e.target.closest(".tl-mark");
	if (!btn) return;
	e.stopPropagation();
	const cluster = state.timelineClusters[Number(btn.dataset.index)];
	if (cluster) {
		if (state.replay?.playing) {
			stopReplayTimer();
			state.replay.playing = false;
		}
		jumpToMark(cluster);
	}
});

function scrubAt(clientX) {
	const win = state.timelineWindow;
	if (!win) return 1;
	const rect = tlTrack.getBoundingClientRect();
	const frac = clamp((clientX - rect.left) / rect.width, 0, 1);
	if (state.replay?.playing) {
		stopReplayTimer();
		state.replay.playing = false;
	}
	seekTo(timeAtFraction(win, frac));
	showTimelineTip(clientX);
	return frac;
}

tlTrack.addEventListener("pointerdown", (e) => {
	if (e.button !== 0 || e.target.closest(".tl-mark")) return;
	state.tlDragging = true;
	tlTrack.setPointerCapture(e.pointerId);
	scrubAt(e.clientX);
});

tlTrack.addEventListener("pointermove", (e) => {
	if (state.tlDragging) {
		scrubAt(e.clientX);
		return;
	}
	const markBtn = e.target.closest(".tl-mark");
	const cluster = markBtn ? state.timelineClusters[Number(markBtn.dataset.index)] : null;
	showTimelineTip(e.clientX, cluster);
});

function endScrub(e) {
	if (!state.tlDragging) return;
	state.tlDragging = false;
	tlTip.hidden = true;
	const win = state.timelineWindow;
	if (win && win.end >= win.totalEnd - 1500) {
		const rect = tlTrack.getBoundingClientRect();
		const frac = (e.clientX - rect.left) / rect.width;
		if (frac >= 0.992) exitReplay();
	}
}

tlTrack.addEventListener("pointerup", endScrub);
tlTrack.addEventListener("pointercancel", endScrub);
tlTrack.addEventListener("pointerleave", () => {
	if (!state.tlDragging) tlTip.hidden = true;
});

tlTrack.addEventListener("keydown", (e) => {
	const win = state.timelineWindow;
	if (!win) return;
	const step = Math.max(15_000, Math.round((win.end - win.start) / 60));
	const current = state.replay ? state.replay.atMs : win.totalEnd;
	if (e.key === "ArrowLeft") {
		e.preventDefault();
		seekTo(current - step);
	} else if (e.key === "ArrowRight") {
		e.preventDefault();
		if (current + step >= win.totalEnd) exitReplay();
		else seekTo(current + step);
	} else if (e.key === "Home") {
		e.preventDefault();
		seekTo(win.start);
	} else if (e.key === "End") {
		e.preventDefault();
		exitReplay();
	} else if (e.key === " ") {
		e.preventDefault();
		toggleReplayPlay();
	}
});

$("expand").addEventListener("click", async () => {
	const app = $("app");
	try {
		if (document.fullscreenElement) {
			await document.exitFullscreen();
		} else {
			await app.requestFullscreen();
		}
	} catch {
		app.classList.toggle("enlarged");
	}
});

const SHORTCUTS = {
	Escape() {
		if (state.drawerOpen) {
			setDrawerOpen(false);
		} else if ($("app").classList.contains("enlarged")) {
			$("app").classList.remove("enlarged");
		} else if (state.replay) {
			exitReplay();
		}
	},
	ArrowRight: () => $("next").click(),
	ArrowLeft: () => $("prev").click(),
	"[": () => stepTimelineMark(-1),
	"]": () => stepTimelineMark(1),
	i: toggleDrawer,
	Enter: toggleDrawer,
	" ": () => $("play").click(),
	0: () => resetCamera(),
	"+": () => zoomCenter(1.28),
	"=": () => zoomCenter(1.28),
	"-": () => zoomCenter(1 / 1.28),
	n: () => $("alerts").click(),
	j: () => cycle(state.platelets, 1),
	f: () => $("expand").click(),
};

document.addEventListener("keydown", (e) => {
	if (e.metaKey || e.ctrlKey || e.altKey || e.target.matches("select, input")) return;
	if (e.target === tlTrack && (e.key === "ArrowLeft" || e.key === "ArrowRight" || e.key === " ")) return;
	const pressesControl = (e.key === "Enter" || e.key === " ") && e.target.closest("a, button");
	const action = SHORTCUTS[e.key];
	if (!action || pressesControl) return;
	e.preventDefault();
	action();
});

// The field stands still while it is paused, out of date, or out of sight.
function isMoving() {
	return state.playing && !state.stale && !document.hidden;
}

function tick(ts) {
	const camMoved = stepCamera();
	if (camMoved && !document.hidden && state.nodes.length > 0) {
		redrawFrame();
	}
	if (ts - state.lastFrame > 31) {
		if (isMoving() && state.nodes.length > 0) {
			const seconds = Math.min(0.08, (ts - state.lastFrame) / 1000);
			state.clock += seconds;
			state.motion.step(state.nodes, seconds);
			redrawFrame();
		}
		state.lastFrame = ts;
	}
	requestAnimationFrame(tick);
}

new ResizeObserver(() => {
	placeCells();
	clampCameraTarget();
	redrawFrame();
}).observe(canvas);

new ResizeObserver(() => {
	if (state.mode === "live") renderTabs();
}).observe($("tabs").parentElement);

for (const sign of ["pointerdown", "pointermove", "wheel", "keydown", "visibilitychange"]) {
	document.addEventListener(sign, noteReader, { passive: true });
}

async function bootstrap() {
	updatePlayButton();
	updateTimelinePlayButton();
	try {
		const res = await fetch("/api/contexts");
		const data = await res.json();
		state.liveContexts = data.live || [];
		state.simContexts = data.simulation || [];
		state.liveError = data.liveError || "";
		state.records = Boolean(data.records);
		link.refreshMs = data.refreshSec * 1000;

		const defaultLive = state.liveContexts.find((c) => c.current)?.id || state.liveContexts[0]?.id || "";
		const defaultSim = state.simContexts[0]?.id || "eks";
		state.activeContext.live = defaultLive;
		state.activeContext.simulation = defaultSim;

		const initialMode = data.defaultMode === "live" && defaultLive ? "live" : "simulation";
		const initialCtx = initialMode === "live" ? defaultLive : defaultSim;

		await document.fonts.ready;
		selectContext(initialMode, initialCtx);
		requestAnimationFrame(tick);
		setInterval(showLink, 1000);
	} catch (err) {
		showBanner(`Failed to initialize Culture: ${err.message}`);
	}
}

bootstrap();
