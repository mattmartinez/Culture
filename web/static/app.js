import { hashUnit } from "./layout.js";
import { MicroscopeRenderer } from "./renderer.js";

const $ = (id) => document.getElementById(id);
const TAU = 2 * Math.PI;
const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));

const canvas = $("scope");
const portraitCanvas = $("portrait");
const tooltip = $("tooltip");
const banner = $("banner");
const drawer = $("drawer");
const drawerBody = $("drawer-body");
const renderer = new MicroscopeRenderer(canvas, portraitCanvas);

const VEIN_KIND_LABELS = {
	ingress: "Ingress",
	loadbalancer: "LoadBalancer",
	tls: "TLS cert",
	storage: "Storage",
	service: "Service",
	sibling: "Group",
};

const MIN_ZOOM = 0.75;
const MAX_ZOOM = 6.0;

const state = {
	mode: "simulation",
	liveContexts: [],
	simContexts: [],
	activeContext: { live: "", simulation: "eks" },
	liveError: "",
	snapshot: null,
	nodes: [],
	pods: [],
	podById: new Map(),
	edges: [],
	problems: [],
	picked: null,
	hover: null,
	playing: !window.matchMedia("(prefers-reduced-motion: reduce)").matches,
	clock: 0,
	lastFrame: 0,
	stream: null,
	connecting: false,
	podTraits: new Map(),
	drawerOpen: false,
	drawerTab: "connections",
	eventsCache: new Map(),
	logsCache: new Map(),
	selectedContainer: "",
	cam: { zoom: 1, targetZoom: 1, tx: 0, ty: 0, targetTx: 0, targetTy: 0 },
	drag: { active: false, moved: false, startX: 0, startY: 0, origTx: 0, origTy: 0 },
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

function formatAge(sec) {
	if (!sec || sec < 0) return "—";
	if (sec < 60) return `${sec}s`;
	const mins = Math.floor(sec / 60);
	if (mins < 60) return `${mins}m`;
	const hrs = Math.floor(mins / 60);
	if (hrs < 48) return `${hrs}h`;
	return `${Math.floor(hrs / 24)}d`;
}

function shortImage(img) {
	if (!img) return "—";
	const parts = img.split("/");
	return parts[parts.length - 1];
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

function focusCameraOn(item) {
	if (!item || state.cam.targetZoom <= 1.05) return;
	const wx = item.node ? item.cx : item.x;
	const wy = item.node ? item.cy : item.y;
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
	renderer.draw(state.nodes, state.picked, state.hover, state.clock, state.edges, state.podById, renderOptions(), state.cam);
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

	state.snapshot = snap;
	state.connecting = false;
	banner.hidden = true;
	updateStateButton();

	const nodes = [];
	const pods = [];
	const podById = new Map();
	const problems = [];

	snap.nodes.forEach((rawNode, index) => {
		const node = {
			id: rawNode.id,
			skinIndex: index,
			name: rawNode.name,
			ready: rawNode.ready,
			status: rawNode.status,
			kubeletVersion: rawNode.kubeletVersion || "",
			roles: rawNode.roles || [],
			ageSec: rawNode.ageSec || 0,
			cpuPercent: rawNode.cpuPercent,
			memPercent: rawNode.memPercent,
			allocCpuMilli: rawNode.allocCpuMilli,
			allocMemBytes: rawNode.allocMemBytes,
			usedCpuMilli: rawNode.usedCpuMilli,
			usedMemBytes: rawNode.usedMemBytes,
			reqCpuMilli: rawNode.reqCpuMilli || 0,
			reqMemBytes: rawNode.reqMemBytes || 0,
			podsReady: rawNode.podsReady,
			podsTotal: rawNode.podsTotal,
			virtualGroup: !!rawNode.virtualGroup,
			cpuHistory: rawNode.cpuHistory || [],
			memHistory: rawNode.memHistory || [],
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
				shortName: rawPod.shortName || rawPod.name,
				ns: rawPod.ns,
				nodeName: rawPod.nodeName,
				node,
				mode: rawPod.mode,
				status: rawPod.status,
				lastExit: rawPod.lastExit || "",
				cpuMilli: rawPod.cpuMilli,
				memBytes: rawPod.memBytes,
				cpuRequestMilli: rawPod.cpuRequestMilli,
				cpuLimitMilli: rawPod.cpuLimitMilli,
				memRequestBytes: rawPod.memRequestBytes,
				memLimitBytes: rawPod.memLimitBytes,
				restarts: rawPod.restarts,
				ageSec: rawPod.ageSec || 0,
				podIp: rawPod.podIp || "",
				ownerKind: rawPod.ownerKind || "",
				ownerName: rawPod.ownerName || "",
				qosClass: rawPod.qosClass || "",
				readyContainers: rawPod.readyContainers || 0,
				containerCount: rawPod.containerCount || 1,
				hasIngress: !!rawPod.hasIngress,
				hasLoadBalancer: !!rawPod.hasLoadBalancer,
				hasStorage: !!rawPod.hasStorage,
				containers: rawPod.containers || [],
				volumes: rawPod.volumes || [],
				services: rawPod.services || [],
				ingresses: rawPod.ingresses || [],
				certificates: rawPod.certificates || [],
				cpuHistory: rawPod.cpuHistory || [],
				memHistory: rawPod.memHistory || [],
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
			podById.set(pod.id, pod);
			if (pod.mode > 0) {
				problems.push(pod);
			}
		}
		nodes.push(node);
	});

	problems.sort((a, b) => b.mode - a.mode);
	state.nodes = nodes;
	state.pods = pods;
	state.podById = podById;
	state.edges = snap.edges || [];
	state.problems = problems;
	state.hover = null;
	tooltip.hidden = true;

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

	let nextPicked = null;
	if (prevId) {
		nextPicked = podById.get(prevId) || nodes.find((n) => n.id === prevId) || null;
	}
	if (!nextPicked) {
		// In live healthy clusters, default to an edge gateway pod (like traefik) so veins appear immediately.
		nextPicked =
			problems[0] ||
			(snap.source === "live" ? pods.find((p) => p.hasLoadBalancer) : null) ||
			pods[0] ||
			nodes[0] ||
			null;
	}
	state.picked = nextPicked;

	renderer.rebuildBackdrop(state.nodes, snap.source === "live");
	inspect(state.picked);
}

function getEdgesForPod(pod) {
	if (!pod || !pod.node) return [];
	return state.edges.filter((e) => e.fromPodId === pod.id || e.toPodId === pod.id);
}

function inspect(item) {
	const changed = state.picked?.id !== item?.id;
	state.picked = item;
	if (changed) {
		state.selectedContainer = item?.containers?.[0]?.name || "";
	}

	const metricsEl = $("metrics");
	metricsEl.replaceChildren();

	if (!item) {
		$("path").textContent = "No workloads";
		$("kind").textContent = "Cluster";
		$("status").textContent = "Empty";
		$("status").className = "";
		$("prev").disabled = true;
		$("next").disabled = true;
		$("details-label").textContent = "Details";
		renderer.drawPortrait(null);
		redrawFrame();
		if (state.drawerOpen) renderDrawer();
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
				["Node", item.nodeName || "—", ""],
				["Last exit", item.lastExit || "—", ""],
				["Restarts", String(item.restarts), ""],
			];
		} else {
			const cpuSub = item.cpuMilli != null && item.cpuLimitMilli ? ` / ${formatCPU(item.cpuLimitMilli)}` : "";
			const memSub = item.memBytes != null && item.memLimitBytes ? ` / ${formatMemory(item.memLimitBytes)}` : "";
			stats = [
				["Node", item.nodeName || "—", ""],
				["CPU", formatCPU(item.cpuMilli), cpuSub],
				["Memory", formatMemory(item.memBytes), memSub],
				["Restarts", String(item.restarts), ""],
			];
		}
	} else {
		stats = [
			["Pods ready", `${item.podsReady} / ${item.podsTotal}`, ""],
			["CPU", formatPercent(item.cpuPercent), ""],
			["Memory", formatPercent(item.memPercent), ""],
			["Age", formatAge(item.ageSec), ""],
		];
	}

	for (const [key, val, sub] of stats) {
		const cell = document.createElement("div");
		const k = document.createElement("small");
		const v = document.createElement("b");
		k.textContent = key;
		v.textContent = val;
		if (sub) {
			const dim = document.createElement("span");
			dim.className = "dim";
			dim.textContent = sub;
			v.append(dim);
		}
		cell.append(k, v);
		metricsEl.appendChild(cell);
	}

	const linkCount = isPod ? getEdgesForPod(item).length : item.pods.length;
	$("details-label").textContent = isPod && linkCount > 0 ? `Details · ${linkCount}` : "Details";

	const pool = isPod ? state.pods : state.nodes;
	const canPage = pool.length > 1;
	$("prev").disabled = !canPage;
	$("next").disabled = !canPage;

	renderer.drawPortrait(item);
	redrawFrame();

	if (state.drawerOpen) {
		renderDrawer();
		if (state.drawerTab === "live") {
			loadEventsFor(item);
		}
	}
}

function setDrawerOpen(open) {
	state.drawerOpen = open;
	drawer.hidden = !open;
	$("app").classList.toggle("drawer-open", open);
	$("details-btn").setAttribute("aria-expanded", String(open));
	if (open) {
		renderDrawer();
		if (state.drawerTab === "live" && state.picked) {
			loadEventsFor(state.picked);
		}
	}
	requestAnimationFrame(() => {
		if (state.nodes.length > 0 && renderer.rebuildBackdrop(state.nodes, state.mode === "live")) {
			redrawFrame();
		}
	});
}

function setDrawerTab(tab) {
	state.drawerTab = tab;
	for (const btn of drawer.querySelectorAll(".drawer-tabs button")) {
		btn.setAttribute("aria-selected", String(btn.dataset.tab === tab));
	}
	renderDrawer();
	if (tab === "live" && state.picked) {
		loadEventsFor(state.picked);
	}
}

function renderDrawer() {
	drawerBody.replaceChildren();
	const item = state.picked;
	if (!item) {
		drawerBody.append(el("p", "drawer-empty", "Select a pod or node to inspect its connections, spec, and telemetry."));
		return;
	}
	if (state.drawerTab === "connections") {
		renderConnectionsTab(item);
	} else if (state.drawerTab === "spec") {
		renderSpecTab(item);
	} else {
		renderLiveTab(item);
	}
}

function renderConnectionsTab(item) {
	const grid = el("div", "drawer-grid");
	if (!item.node) {
		// Node view: show node-level edge count and direct workload jumps.
		const sec = el("div", "drawer-section");
		sec.append(el("h3", "", `Workloads on ${item.name} (${item.pods.length})`));
		const list = el("div", "vein-list");
		for (const p of item.pods.slice(0, 12)) {
			const btn = document.createElement("button");
			btn.type = "button";
			btn.className = "vein-item";
			const left = el("span", "vein-left");
			left.append(el("i", `vein-dot ${p.hasLoadBalancer ? "loadbalancer" : p.hasIngress ? "ingress" : p.hasStorage ? "storage" : "sibling"}`));
			left.append(el("span", "vein-name", `${p.ns} / ${p.shortName}`));
			btn.append(left, el("span", "vein-meta", `${formatCPU(p.cpuMilli)} · ${formatMemory(p.memBytes)}`));
			btn.addEventListener("click", () => inspect(p));
			list.append(btn);
		}
		sec.append(list);
		grid.append(sec);
		drawerBody.append(grid);
		return;
	}

	const edges = getEdgesForPod(item);
	const veinsSec = el("div", "drawer-section");
	veinsSec.append(el("h3", "", `Capillary veins (${edges.length})`));
	if (edges.length === 0) {
		veinsSec.append(el("p", "drawer-empty", "No direct Ingress, LoadBalancer, certificate, or storage links detected."));
	} else {
		const list = el("div", "vein-list");
		for (const e of edges) {
			const outgoing = e.fromPodId === item.id;
			const otherId = outgoing ? e.toPodId : e.fromPodId;
			const other = state.podById.get(otherId);
			if (!other) continue;

			const btn = document.createElement("button");
			btn.type = "button";
			btn.className = "vein-item";
			const left = el("span", "vein-left");
			left.append(el("i", `vein-dot ${e.kind}`));
			const dir = outgoing ? "to " : "from ";
			left.append(el("span", "vein-name", `${dir}${other.shortName}`));
			const kindText = VEIN_KIND_LABELS[e.kind] || e.kind;
			btn.append(left, el("span", "vein-meta", `${kindText} · ${e.label}`));
			btn.addEventListener("click", () => {
				inspect(other);
				focusCameraOn(other);
			});
			list.append(btn);
		}
		veinsSec.append(list);
	}
	grid.append(veinsSec);

	const resSec = el("div", "drawer-section");
	resSec.append(el("h3", "", "Network, storage, and config"));
	const chips = el("div", "chip-list");

	for (const ing of item.ingresses) {
		const a = document.createElement("a");
		a.className = "chip";
		a.href = `${ing.tls ? "https" : "http"}://${ing.host}`;
		a.target = "_blank";
		a.rel = "noreferrer";
		a.append(document.createTextNode(ing.host), el("small", "", ing.tls ? "HTTPS" : "HTTP"));
		chips.append(a);
	}
	for (const svc of item.services) {
		const chip = el("span", "chip");
		const ip = svc.externalIp || svc.clusterIp || "";
		const ports = (svc.ports || []).slice(0, 2).join(",");
		chip.append(document.createTextNode(`svc/${svc.name}`), el("small", "", `${svc.type} ${ip} ${ports}`.trim()));
		chips.append(chip);
	}
	for (const cert of item.certificates) {
		const chip = el("span", "chip");
		chip.append(document.createTextNode(`cert/${cert.name}`), el("small", "", cert.ready ? "Ready" : "Pending"));
		chips.append(chip);
	}
	for (const vol of item.volumes) {
		const chip = el("span", "chip");
		const tag = vol.kind === "pvc" ? `pvc/${vol.name}` : vol.kind === "configMap" ? `cm/${vol.name}` : `${vol.kind}/${vol.name}`;
		const meta = [vol.capacity, vol.storageClass].filter(Boolean).join(" · ");
		chip.append(document.createTextNode(tag), ...(meta ? [el("small", "", meta)] : []));
		chips.append(chip);
	}
	if (chips.childElementCount === 0) {
		resSec.append(el("p", "drawer-empty", "No services, ingresses, or mounted volumes attached."));
	} else {
		resSec.append(chips);
	}
	grid.append(resSec);
	drawerBody.append(grid);
}

function renderSpecTab(item) {
	if (!item.node) {
		const facts = el("div", "spec-facts");
		facts.append(
			makeFact("Kubelet", item.kubeletVersion || "—"),
			makeFact("Roles", item.roles.length ? item.roles.join(", ") : "worker"),
			makeFact("Allocatable CPU", formatCPU(item.allocCpuMilli)),
			makeFact("Allocatable memory", formatMemory(item.allocMemBytes)),
			makeFact("Requested CPU", formatCPU(item.reqCpuMilli)),
			makeFact("Requested memory", formatMemory(item.reqMemBytes)),
		);
		drawerBody.append(facts);

		const topSec = el("div", "drawer-section");
		topSec.append(el("h3", "", "Top pods by memory"));
		const sorted = [...item.pods].sort((a, b) => (b.memBytes || 0) - (a.memBytes || 0)).slice(0, 6);
		const list = el("div", "vein-list");
		for (const p of sorted) {
			const btn = document.createElement("button");
			btn.type = "button";
			btn.className = "vein-item";
			btn.append(
				el("span", "vein-name", `${p.ns} / ${p.shortName}`),
				el("span", "vein-meta", `${formatMemory(p.memBytes)} · ${formatCPU(p.cpuMilli)} · ${p.restarts} restarts`),
			);
			btn.addEventListener("click", () => inspect(p));
			list.append(btn);
		}
		topSec.append(list);
		drawerBody.append(topSec);
		return;
	}

	const facts = el("div", "spec-facts");
	const owner = item.ownerKind ? `${item.ownerKind} / ${item.ownerName}` : "Standalone pod";
	facts.append(
		makeFact("Owner", owner),
		makeFact("Pod IP", item.podIp || "—"),
		makeFact("Containers", `${item.readyContainers} / ${item.containerCount}`),
		makeFact("QoS", item.qosClass || "—"),
		makeFact("Age", formatAge(item.ageSec)),
	);
	drawerBody.append(facts);

	for (const c of item.containers) {
		const row = el("div", "container-row");
		const head = el("div", "container-head");
		const left = el("span", "");
		left.append(document.createTextNode(c.name + " "));
		const st = el("span", "");
		st.id = "";
		st.style.color = c.ready ? "#ff8e94" : "#ffbf75";
		st.textContent = `· ${c.state}`;
		left.append(st);

		const ports = c.ports?.length ? ` · ports ${c.ports.join(", ")}` : "";
		head.append(left, el("span", "container-image", `${shortImage(c.image)}${ports}`));
		row.append(head);

		const meters = el("div", "meters");
		const cpuUse = item.containers.length === 1 ? item.cpuMilli : null;
		const memUse = item.containers.length === 1 ? item.memBytes : null;
		meters.append(
			makeMeter("CPU", cpuUse, c.cpuRequestMilli, c.cpuLimitMilli, formatCPU),
			makeMeter("Memory", memUse, c.memRequestBytes, c.memLimitBytes, formatMemory),
		);
		row.append(meters);
		drawerBody.append(row);
	}
}

function renderLiveTab(item) {
	const sparkGrid = el("div", "spark-grid");
	if (item.node) {
		sparkGrid.append(
			makeSparkCard("CPU history", item.cpuHistory, formatCPU(item.cpuMilli), item.cpuLimitMilli ? `limit ${formatCPU(item.cpuLimitMilli)}` : "no limit", item.cpuLimitMilli),
			makeSparkCard("Memory history", item.memHistory, formatMemory(item.memBytes), item.memLimitBytes ? `limit ${formatMemory(item.memLimitBytes)}` : "no limit", item.memLimitBytes),
		);
	} else {
		sparkGrid.append(
			makeSparkCard("Node CPU %", item.cpuHistory, formatPercent(item.cpuPercent), "rolling samples", 100),
			makeSparkCard("Node memory %", item.memHistory, formatPercent(item.memPercent), "rolling samples", 100),
		);
	}
	drawerBody.append(sparkGrid);

	const evSec = el("div", "drawer-section");
	evSec.append(el("h3", "", "Recent Kubernetes events"));
	const evKey = `${state.mode}|${state.activeContext[state.mode]}|${item.id}`;
	const evState = state.eventsCache.get(evKey);
	if (!evState || evState.loading) {
		evSec.append(el("p", "drawer-empty", "Loading events…"));
	} else if (evState.error) {
		evSec.append(el("p", "drawer-empty", evState.error));
	} else if (evState.events.length === 0) {
		evSec.append(el("p", "drawer-empty", "No recent events recorded for this object."));
	} else {
		const list = el("div", "event-list");
		for (const ev of evState.events.slice(0, 8)) {
			const row = el("div", `event-row${ev.type === "Warning" ? " warn" : ""}`);
			row.append(
				el("span", "event-age", ev.count > 1 ? `${formatAge(ev.ageSec)} ×${ev.count}` : formatAge(ev.ageSec)),
				el("span", "event-reason", ev.reason),
				el("span", "event-msg", ev.message),
			);
			list.append(row);
		}
		evSec.append(list);
	}
	drawerBody.append(evSec);

	if (item.node) {
		const logSec = el("div", "drawer-section");
		const bar = el("div", "logs-bar");
		bar.append(el("h3", "", "Container logs"));
		const controls = el("div", "logs-controls");

		if (item.containers.length > 1) {
			const sel = document.createElement("select");
			for (const c of item.containers) {
				const opt = document.createElement("option");
				opt.value = c.name;
				opt.textContent = c.name;
				opt.selected = c.name === state.selectedContainer;
				sel.append(opt);
			}
			sel.addEventListener("change", () => {
				state.selectedContainer = sel.value;
				loadLogsFor(item, true);
			});
			controls.append(sel);
		}

		const containerName = state.selectedContainer || item.containers[0]?.name || "";
		const logKey = `${evKey}|${containerName}`;
		const logState = state.logsCache.get(logKey);

		const loadBtn = document.createElement("button");
		loadBtn.type = "button";
		loadBtn.textContent = logState && !logState.loading ? "Refresh" : "Load last 60 lines";
		loadBtn.addEventListener("click", () => loadLogsFor(item, true));
		controls.append(loadBtn);
		bar.append(controls);
		logSec.append(bar);

		if (logState?.loading) {
			logSec.append(el("p", "drawer-empty", "Fetching container logs…"));
		} else if (logState?.error) {
			logSec.append(el("p", "drawer-empty", logState.error));
		} else if (logState?.lines) {
			const pre = el("pre", "log-pre", logState.lines.length ? logState.lines.join("\n") : "(no log output)");
			logSec.append(pre);
		}
		drawerBody.append(logSec);
	}
}

async function loadEventsFor(item) {
	const ctx = state.activeContext[state.mode];
	const key = `${state.mode}|${ctx}|${item.id}`;
	const existing = state.eventsCache.get(key);
	if (existing && Date.now() - existing.ts < 8000) return;

	state.eventsCache.set(key, { loading: true, events: [], ts: Date.now() });
	if (state.drawerOpen && state.drawerTab === "live") renderDrawer();

	const kind = item.node ? "Pod" : "Node";
	const ns = item.node ? item.ns : "";
	const url = `/api/events?source=${encodeURIComponent(state.mode)}&context=${encodeURIComponent(ctx)}&namespace=${encodeURIComponent(ns)}&kind=${kind}&name=${encodeURIComponent(item.name)}`;
	try {
		const res = await fetch(url);
		const data = await res.json();
		if (!res.ok) throw new Error(data.error || "failed to load events");
		state.eventsCache.set(key, { loading: false, events: data.events || [], ts: Date.now() });
	} catch (err) {
		state.eventsCache.set(key, { loading: false, events: [], error: err.message, ts: Date.now() });
	}
	if (state.drawerOpen && state.drawerTab === "live" && state.picked?.id === item.id) {
		renderDrawer();
	}
}

async function loadLogsFor(item, force = false) {
	if (!item?.node) return;
	const ctx = state.activeContext[state.mode];
	const container = state.selectedContainer || item.containers[0]?.name || "";
	const key = `${state.mode}|${ctx}|${item.id}|${container}`;
	if (!force && state.logsCache.has(key)) return;

	state.logsCache.set(key, { loading: true });
	if (state.drawerOpen && state.drawerTab === "live") renderDrawer();

	const url = `/api/logs?source=${encodeURIComponent(state.mode)}&context=${encodeURIComponent(ctx)}&namespace=${encodeURIComponent(item.ns)}&pod=${encodeURIComponent(item.name)}&container=${encodeURIComponent(container)}&tail=60`;
	try {
		const res = await fetch(url);
		const data = await res.json();
		if (!res.ok) throw new Error(data.error || "failed to load logs");
		state.logsCache.set(key, { loading: false, lines: data.lines || [] });
	} catch (err) {
		state.logsCache.set(key, { loading: false, error: err.message });
	}
	if (state.drawerOpen && state.drawerTab === "live" && state.picked?.id === item.id) {
		renderDrawer();
	}
}

function makeFact(label, value) {
	const d = el("div", "spec-fact");
	d.append(el("small", "", label), el("b", "", value));
	return d;
}

function makeMeter(label, used, req, lim, fmt) {
	const wrap = el("div", "");
	const head = el("div", "meter-label");
	const detail = [
		req != null ? `req ${fmt(req)}` : "",
		lim != null ? `lim ${fmt(lim)}` : "",
	]
		.filter(Boolean)
		.join(" · ") || "unbounded";
	head.append(el("span", "", `${label} `), el("strong", "", used != null ? `${fmt(used)} (${detail})` : detail));

	const track = el("div", "meter-track");
	const fill = el("div", "meter-fill");
	let pct = 0;
	if (used != null && lim != null && lim > 0) {
		pct = Math.min(100, Math.round((used / lim) * 100));
		if (pct >= 80) fill.classList.add("warn");
	} else if (used != null && req != null && req > 0) {
		pct = Math.min(100, Math.round((used / req) * 50));
	}
	fill.style.width = `${pct}%`;
	track.append(fill);
	wrap.append(head, track);
	return wrap;
}

function makeSparkCard(title, samples, currentText, subText, ceiling) {
	const card = el("div", "spark-card");
	const head = el("div", "spark-head");
	head.append(el("small", "", title), el("span", "", `${currentText} · ${subText}`));
	card.append(head);

	const svgNS = "http://www.w3.org/2000/svg";
	const svg = document.createElementNS(svgNS, "svg");
	svg.setAttribute("class", "spark-svg");
	svg.setAttribute("viewBox", "0 0 200 36");
	svg.setAttribute("preserveAspectRatio", "none");

	const vals = samples && samples.length > 0 ? samples : [];
	if (vals.length === 0) {
		card.append(el("p", "drawer-empty", "Collecting samples…"));
		return card;
	}

	const maxVal = Math.max(...vals, ceiling || 0, 1);
	const pts = vals.map((v, i) => {
		const x = vals.length === 1 ? 200 : (i / (vals.length - 1)) * 200;
		const y = 33 - (v / maxVal) * 29;
		return `${x.toFixed(1)},${y.toFixed(1)}`;
	});

	const area = document.createElementNS(svgNS, "polygon");
	area.setAttribute("points", `0,36 ${pts.join(" ")} 200,36`);
	area.setAttribute("fill", "rgba(250,34,65,0.16)");

	const poly = document.createElementNS(svgNS, "polyline");
	poly.setAttribute("points", pts.join(" "));
	poly.setAttribute("fill", "none");
	poly.setAttribute("stroke", "#fa2241");
	poly.setAttribute("stroke-width", "1.6");

	svg.append(area, poly);
	card.append(svg);
	return card;
}

function el(tag, className, text) {
	const node = document.createElement(tag);
	if (className) node.className = className;
	if (text != null) node.textContent = text;
	return node;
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
	resetCamera(true);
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
		redrawFrame();
	}
}

canvas.addEventListener(
	"wheel",
	(e) => {
		e.preventDefault();
		const rect = canvas.getBoundingClientRect();
		const sx = e.clientX - rect.left;
		const sy = e.clientY - rect.top;
		// Normalize delta across trackpads (pixels) and stepped mouse wheels (lines).
		const unit = e.deltaMode === 1 ? 28 : e.deltaMode === 2 ? 320 : 1;
		const dy = clamp(e.deltaY * unit, -220, 220);
		const factor = Math.exp(-dy * 0.0022);
		clearHover();
		zoomAt(sx, sy, factor);
	},
	{ passive: false },
);

canvas.addEventListener("pointerdown", (e) => {
	if (e.button !== 0 && e.button !== 1) return;
	state.drag.active = true;
	state.drag.moved = false;
	state.drag.startX = e.clientX;
	state.drag.startY = e.clientY;
	state.drag.origTx = state.cam.targetTx;
	state.drag.origTy = state.cam.targetTy;
	canvas.setPointerCapture(e.pointerId);
});

canvas.addEventListener("pointermove", (e) => {
	if (state.drag.active) {
		const dx = e.clientX - state.drag.startX;
		const dy = e.clientY - state.drag.startY;
		if (!state.drag.moved && Math.hypot(dx, dy) > 5) {
			state.drag.moved = true;
			clearHover();
			canvas.classList.add("panning");
		}
		if (state.drag.moved) {
			state.cam.targetTx = state.drag.origTx + dx;
			state.cam.targetTy = state.drag.origTy + dy;
			clampCameraTarget();
			state.cam.tx = state.cam.targetTx;
			state.cam.ty = state.cam.targetTy;
			updateZoomPill();
			redrawFrame();
		}
		return;
	}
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
	if (hit.node) {
		const linkCount = getEdgesForPod(hit).length;
		const linkSuffix = linkCount ? ` · ${linkCount} ${linkCount === 1 ? "link" : "links"}` : "";
		desc.textContent = `${hit.ns} / ${hit.status}${linkSuffix}`;
	} else {
		desc.textContent = `${hit.podsReady} of ${hit.podsTotal} pods ready`;
	}
	tooltip.appendChild(desc);

	const x = e.clientX - rect.left;
	const y = e.clientY - rect.top;
	tooltip.style.left = `${clamp(x + 15, 4, renderer.width - tooltip.offsetWidth - 5)}px`;
	tooltip.style.top = `${y > tooltip.offsetHeight + 20 ? y - tooltip.offsetHeight - 13 : y + 15}px`;

	if (!state.playing) {
		redrawFrame();
	}
});

function endDrag(e) {
	if (!state.drag.active) return;
	state.drag.active = false;
	canvas.classList.remove("panning");
	if (e && canvas.hasPointerCapture(e.pointerId)) {
		canvas.releasePointerCapture(e.pointerId);
	}
}

canvas.addEventListener("pointerup", endDrag);
canvas.addEventListener("pointercancel", endDrag);
canvas.addEventListener("pointerleave", () => {
	if (!state.drag.active) clearHover();
});
canvas.addEventListener("click", (e) => {
	if (state.drag.moved) {
		state.drag.moved = false;
		return;
	}
	const hit = renderer.hitTest(state.nodes, e.clientX, e.clientY);
	clearHover();
	if (hit) inspect(hit);
});
canvas.addEventListener("dblclick", (e) => {
	const hit = renderer.hitTest(state.nodes, e.clientX, e.clientY);
	if (hit) {
		inspect(hit);
		setDrawerOpen(true);
	}
});

$("zoom-pill").addEventListener("click", () => resetCamera(false));

$("prev").addEventListener("click", () => {
	if (!state.picked) return;
	cycle(state.picked.node ? state.pods : state.nodes, -1);
});

$("next").addEventListener("click", () => {
	if (!state.picked) return;
	cycle(state.picked.node ? state.pods : state.nodes, 1);
});

$("alerts").addEventListener("click", () => cycle(state.problems, 1));
$("details-btn").addEventListener("click", () => setDrawerOpen(!state.drawerOpen));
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
	if (e.target.tagName === "SELECT" || e.target.tagName === "INPUT") return;
	if (e.key === "Escape") {
		if (state.drawerOpen) setDrawerOpen(false);
		$("app").classList.remove("enlarged");
	}
	if (e.key === "ArrowRight") $("next").click();
	if (e.key === "ArrowLeft") $("prev").click();
	if ((e.key === "i" || e.key === "Enter") && !e.metaKey && !e.ctrlKey && !e.altKey && e.target.tagName !== "BUTTON") {
		e.preventDefault();
		setDrawerOpen(!state.drawerOpen);
	}
	if (e.key === "0" && !e.metaKey && !e.ctrlKey && !e.altKey) resetCamera(false);
	if ((e.key === "+" || e.key === "=") && !e.metaKey && !e.ctrlKey && !e.altKey) {
		zoomAt(renderer.width * 0.5, renderer.height * 0.5, 1.28);
	}
	if (e.key === "-" && !e.metaKey && !e.ctrlKey && !e.altKey) {
		zoomAt(renderer.width * 0.5, renderer.height * 0.5, 1 / 1.28);
	}
	if (e.key === "n" && !e.metaKey && !e.ctrlKey && !e.altKey) $("alerts").click();
	if (e.key === "f" && !e.metaKey && !e.ctrlKey && !e.altKey) $("expand").click();
	if (e.code === "Space" && e.target.tagName !== "BUTTON") {
		e.preventDefault();
		$("play").click();
	}
});

function tick(ts) {
	const camMoved = stepCamera();
	if (camMoved && !document.hidden && state.nodes.length > 0) {
		redrawFrame();
	}
	if (ts - state.lastFrame > 31) {
		if (state.playing && !document.hidden && state.nodes.length > 0) {
			state.clock += Math.min(0.08, (ts - state.lastFrame) / 1000);
			redrawFrame();
		}
		state.lastFrame = ts;
	}
	requestAnimationFrame(tick);
}

new ResizeObserver(() => {
	if (state.nodes.length > 0 && renderer.rebuildBackdrop(state.nodes, state.mode === "live")) {
		clampCameraTarget();
		redrawFrame();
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
