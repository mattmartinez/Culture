import { hashUnit } from "./layout.js";
import { MicroscopeRenderer } from "./renderer.js";

const $ = (id) => document.getElementById(id);
const TAU = 2 * Math.PI;
const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));

const canvas = $("scope");
const portraitCanvas = $("portrait");
const tooltip = $("tooltip");
const banner = $("banner");
const renderer = new MicroscopeRenderer(canvas, portraitCanvas);

const state = {
	mode: "simulation",
	liveContexts: [],
	simContexts: [],
	activeContext: { live: "", simulation: "eks" },
	liveError: "",
	snapshot: null,
	nodes: [],
	pods: [],
	problems: [],
	picked: null,
	hover: null,
	playing: !window.matchMedia("(prefers-reduced-motion: reduce)").matches,
	clock: 0,
	lastFrame: 0,
	stream: null,
	connecting: false,
	podTraits: new Map(),
};

function formatCPU(milli) {
	if (milli == null) return "—";
	if (milli >= 10000) return `${(milli / 1000).toFixed(1)} cores`;
	return `${milli}m`;
}

function formatMemory(bytes) {
	if (bytes == null) return "—";
	if (bytes === 0) return "0 MiB";
	const mib = bytes / (1024 * 1024);
	if (mib >= 1024) return `${(mib / 1024).toFixed(1)} GiB`;
	if (mib >= 1) return `${Math.round(mib)} MiB`;
	return `${Math.max(1, Math.round(bytes / 1024))} KiB`;
}

function formatPercent(val) {
	return val == null ? "—" : `${val}%`;
}

function getPodTraits(id) {
	let t = state.podTraits.get(id);
	if (!t) {
		t = {
			phase: hashUnit(id, 11) * TAU,
			rot: hashUnit(id, 29) * TAU,
			tilt: hashUnit(id, 47),
			tone: hashUnit(id, 71),
			vr: hashUnit(id, 97),
		};
		state.podTraits.set(id, t);
	}
	return t;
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

function updateStateButton() {
	const btn = $("state");
	const hasLive = state.liveContexts.length > 0;
	btn.classList.remove("live", "connecting");

	if (state.mode === "live") {
		if (state.connecting) {
			btn.textContent = "Connecting";
			btn.classList.add("connecting");
		} else {
			btn.textContent = "Live";
			btn.classList.add("live");
		}
		btn.disabled = false;
		btn.title = "Switch to simulation clusters";
	} else {
		btn.textContent = "Simulation";
		btn.disabled = !hasLive;
		btn.title = hasLive ? "Switch to live Kubernetes cluster" : state.liveError || "No kubeconfig contexts detected";
	}
}

function renderTabs() {
	const nav = $("tabs");
	nav.replaceChildren();
	const list = state.mode === "live" ? state.liveContexts : state.simContexts;
	const activeId = state.activeContext[state.mode];
	nav.setAttribute("aria-label", state.mode === "live" ? "Live clusters" : "Simulated clusters");

	for (const item of list) {
		const btn = document.createElement("button");
		btn.type = "button";
		btn.textContent = item.label;
		btn.title = item.cluster;
		btn.setAttribute("aria-pressed", String(item.id === activeId));
		btn.addEventListener("click", () => {
			if (state.activeContext[state.mode] === item.id && state.snapshot?.contextId === item.id) return;
			selectContext(state.mode, item.id);
		});
		nav.appendChild(btn);
	}
}

function applySnapshot(snap, preserveSelection = true) {
	const prevId = preserveSelection && state.picked ? state.picked.id : null;
	const prevLayoutKey = state.nodes.map((n) => `${n.id}:${n.pods.length}`).join("|");

	state.snapshot = snap;
	state.connecting = false;
	banner.hidden = true;
	updateStateButton();

	const nodes = [];
	const pods = [];
	const problems = [];

	snap.nodes.forEach((rawNode, index) => {
		const node = {
			id: rawNode.id,
			skinIndex: index,
			name: rawNode.name,
			ready: rawNode.ready,
			status: rawNode.status,
			cpuPercent: rawNode.cpuPercent,
			memPercent: rawNode.memPercent,
			podsReady: rawNode.podsReady,
			podsTotal: rawNode.podsTotal,
			virtualGroup: !!rawNode.virtualGroup,
			pods: [],
			x: 0,
			y: 0,
			r: 0,
			tx: 0,
			ty: 0,
			hit: null,
		};

		for (const rawPod of rawNode.pods || []) {
			const traits = getPodTraits(rawPod.id);
			const pod = {
				id: rawPod.id,
				name: rawPod.name,
				ns: rawPod.ns,
				nodeName: rawPod.nodeName,
				node,
				mode: rawPod.mode,
				status: rawPod.status,
				lastExit: rawPod.lastExit || "",
				cpuMilli: rawPod.cpuMilli,
				memBytes: rawPod.memBytes,
				restarts: rawPod.restarts,
				phase: traits.phase,
				rot: traits.rot,
				tilt: traits.tilt,
				tone: traits.tone,
				vr: traits.vr,
				x: 0,
				y: 0,
				r: 0,
				cx: 0,
				cy: 0,
				cr: 0,
			};
			node.pods.push(pod);
			pods.push(pod);
			if (pod.mode > 0) {
				problems.push(pod);
			}
		}
		nodes.push(node);
	});

	problems.sort((a, b) => b.mode - a.mode);
	state.nodes = nodes;
	state.pods = pods;
	state.problems = problems;
	state.hover = null;
	tooltip.hidden = true;

	// Header stats line.
	$("stats").hidden = false;
	const title = snap.distro && snap.source === "live" ? `${snap.clusterName} · ${snap.distro}` : snap.clusterName;
	$("cluster").textContent = title;
	$("nodes").textContent = String(snap.nodeCount);
	$("nodes-label").textContent = snap.nodeCount === 1 ? "node" : "nodes";
	$("count").textContent = `${snap.podsReady} / ${snap.podsTotal}`;

	const alertsBtn = $("alerts");
	if (problems.length > 0) {
		$("acount").textContent = `${problems.length} not ready ›`;
		alertsBtn.disabled = false;
		alertsBtn.classList.remove("clear");
	} else {
		$("acount").textContent = "0 not ready";
		alertsBtn.disabled = true;
		alertsBtn.classList.add("clear");
	}

	// Preserve current selection across live stream refreshes whenever possible.
	let nextPicked = null;
	if (prevId) {
		nextPicked = pods.find((p) => p.id === prevId) || nodes.find((n) => n.id === prevId) || null;
	}
	if (!nextPicked) {
		nextPicked = problems[0] || pods[0] || nodes[0] || null;
	}
	state.picked = nextPicked;

	const nextLayoutKey = nodes.map((n) => `${n.id}:${n.pods.length}`).join("|");
	if (nextLayoutKey !== prevLayoutKey || !renderer.backdrop) {
		renderer.rebuildBackdrop(state.nodes);
	} else {
		// Copy existing membrane coordinates and rebuild only pod packing if counts match.
		renderer.rebuildBackdrop(state.nodes);
	}

	inspect(state.picked);
}

function inspect(item) {
	state.picked = item;
	const metricsEl = $("metrics");
	metricsEl.replaceChildren();

	if (!item) {
		$("path").textContent = "No workloads";
		$("kind").textContent = "Cluster";
		$("status").textContent = "Empty";
		$("status").className = "";
		$("prev").disabled = true;
		$("next").disabled = true;
		renderer.drawPortrait(null);
		renderer.draw(state.nodes, state.picked, state.hover, state.clock);
		return;
	}

	const isPod = !!item.node;
	const isWarn = isPod ? item.mode === 2 : !item.ready;

	$("path").textContent = item.name;
	$("kind").textContent = isPod ? item.ns : item.virtualGroup ? "Pending" : "Node";
	$("status").textContent = item.status;
	$("status").className = isWarn ? "warn" : "";

	let stats;
	if (isPod) {
		if (item.mode === 2) {
			stats = [
				["Node", item.nodeName || "—"],
				["Last exit", item.lastExit || "—"],
				["Restarts", String(item.restarts)],
			];
		} else {
			stats = [
				["Node", item.nodeName || "—"],
				["CPU", formatCPU(item.cpuMilli)],
				["Memory", formatMemory(item.memBytes)],
				["Restarts", String(item.restarts)],
			];
		}
	} else {
		stats = [
			["Pods ready", `${item.podsReady} / ${item.podsTotal}`],
			["CPU", formatPercent(item.cpuPercent)],
			["Memory", formatPercent(item.memPercent)],
		];
	}

	for (const [key, val] of stats) {
		const cell = document.createElement("div");
		const k = document.createElement("small");
		const v = document.createElement("b");
		k.textContent = key;
		v.textContent = val;
		cell.append(k, v);
		metricsEl.appendChild(cell);
	}

	const pool = isPod ? state.pods : state.nodes;
	const canPage = pool.length > 1;
	$("prev").disabled = !canPage;
	$("next").disabled = !canPage;

	renderer.drawPortrait(item);
	renderer.draw(state.nodes, state.picked, state.hover, state.clock);
}

function cycle(items, delta) {
	if (!items.length) return;
	const idx = items.indexOf(state.picked);
	const next = idx < 0 ? 0 : (idx + delta + items.length) % items.length;
	inspect(items[next]);
}

function closeStream() {
	if (state.stream) {
		state.stream.close();
		state.stream = null;
	}
}

function selectContext(mode, contextId) {
	closeStream();
	state.mode = mode;
	state.activeContext[mode] = contextId;
	state.connecting = mode === "live";
	state.picked = null;
	renderTabs();
	updateStateButton();

	const url = `/api/stream?source=${encodeURIComponent(mode)}&context=${encodeURIComponent(contextId)}`;
	const es = new EventSource(url);
	state.stream = es;

	let firstMessage = true;
	es.addEventListener("snapshot", (ev) => {
		if (state.stream !== es) return;
		const snap = JSON.parse(ev.data);
		applySnapshot(snap, !firstMessage);
		firstMessage = false;
	});

	es.addEventListener("error", (ev) => {
		if (state.stream !== es) return;
		if (ev.data) {
			try {
				const parsed = JSON.parse(ev.data);
				showBanner(`Cluster error: ${parsed.error}`);
			} catch {
				showBanner("Unable to reach cluster API.");
			}
			state.connecting = false;
			updateStateButton();
		}
	});
}

function showBanner(msg) {
	banner.textContent = msg;
	banner.hidden = false;
}

function clearHover() {
	state.hover = null;
	tooltip.hidden = true;
	canvas.style.cursor = "default";
	if (!state.playing) {
		renderer.draw(state.nodes, state.picked, state.hover, state.clock);
	}
}

canvas.addEventListener("pointermove", (e) => {
	if (e.pointerType === "touch") return;
	const hit = renderer.hitTest(state.nodes, e.clientX, e.clientY);
	state.hover = hit;
	if (!hit) {
		clearHover();
		return;
	}

	const rect = canvas.getBoundingClientRect();
	canvas.style.cursor = "pointer";
	tooltip.hidden = false;
	tooltip.textContent = hit.name;

	const desc = document.createElement("small");
	desc.textContent = hit.node
		? `${hit.ns} / ${hit.status}`
		: `${hit.podsReady} of ${hit.podsTotal} pods ready`;
	tooltip.appendChild(desc);

	const x = e.clientX - rect.left;
	const y = e.clientY - rect.top;
	tooltip.style.left = `${clamp(x + 15, 4, renderer.width - tooltip.offsetWidth - 5)}px`;
	tooltip.style.top = `${y > tooltip.offsetHeight + 20 ? y - tooltip.offsetHeight - 13 : y + 15}px`;

	if (!state.playing) {
		renderer.draw(state.nodes, state.picked, state.hover, state.clock);
	}
});

canvas.addEventListener("pointerleave", clearHover);
canvas.addEventListener("click", (e) => {
	const hit = renderer.hitTest(state.nodes, e.clientX, e.clientY);
	clearHover();
	if (hit) inspect(hit);
});

$("prev").addEventListener("click", () => {
	if (!state.picked) return;
	cycle(state.picked.node ? state.pods : state.nodes, -1);
});

$("next").addEventListener("click", () => {
	if (!state.picked) return;
	cycle(state.picked.node ? state.pods : state.nodes, 1);
});

$("alerts").addEventListener("click", () => cycle(state.problems, 1));

$("play").addEventListener("click", () => {
	state.playing = !state.playing;
	updatePlayButton();
	if (!state.playing) {
		renderer.draw(state.nodes, state.picked, state.hover, state.clock);
	}
});

$("state").addEventListener("click", () => {
	if (state.mode === "live") {
		selectContext("simulation", state.activeContext.simulation || "eks");
	} else if (state.liveContexts.length > 0) {
		const fallback = state.liveContexts.find((c) => c.current)?.id || state.liveContexts[0].id;
		selectContext("live", state.activeContext.live || fallback);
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

document.addEventListener("keydown", (e) => {
	if (e.key === "Escape") $("app").classList.remove("enlarged");
	if (e.key === "ArrowRight") $("next").click();
	if (e.key === "ArrowLeft") $("prev").click();
	if (e.key === "n" && !e.metaKey && !e.ctrlKey && !e.altKey) $("alerts").click();
	if (e.key === "f" && !e.metaKey && !e.ctrlKey && !e.altKey) $("expand").click();
	if (e.code === "Space" && e.target.tagName !== "BUTTON") {
		e.preventDefault();
		$("play").click();
	}
});

function tick(ts) {
	if (ts - state.lastFrame > 31) {
		if (state.playing && !document.hidden && state.nodes.length > 0) {
			state.clock += Math.min(0.08, (ts - state.lastFrame) / 1000);
			renderer.draw(state.nodes, state.picked, state.hover, state.clock);
		}
		state.lastFrame = ts;
	}
	requestAnimationFrame(tick);
}

new ResizeObserver(() => {
	if (state.nodes.length > 0 && renderer.rebuildBackdrop(state.nodes)) {
		renderer.draw(state.nodes, state.picked, state.hover, state.clock);
	}
}).observe(canvas);

async function bootstrap() {
	updatePlayButton();
	try {
		const res = await fetch("/api/contexts");
		const data = await res.json();
		state.liveContexts = data.live || [];
		state.simContexts = data.simulation || [];
		state.liveError = data.liveError || "";

		const defaultLive = state.liveContexts.find((c) => c.current)?.id || state.liveContexts[0]?.id || "";
		const defaultSim = state.simContexts[0]?.id || "eks";
		state.activeContext.live = defaultLive;
		state.activeContext.simulation = defaultSim;

		const initialMode = data.defaultMode === "live" && defaultLive ? "live" : "simulation";
		const initialCtx = initialMode === "live" ? defaultLive : defaultSim;

		await document.fonts.ready;
		selectContext(initialMode, initialCtx);
		requestAnimationFrame(tick);
	} catch (err) {
		showBanner(`Failed to initialize Culture: ${err.message}`);
	}
}

bootstrap();
