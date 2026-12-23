import { arrangePods, layoutNodes } from "./layout.js";

const { sin, cos, hypot, abs, min, max, sqrt, PI } = Math;
const TAU = 2 * PI;
const clamp = (v, lo, hi) => max(lo, min(hi, v));

const VEIN_STYLES = {
	ingress: { color: "#ff4c60", glow: "rgba(255,58,84,0.34)", width: 2.1, pulse: true },
	loadbalancer: { color: "#ff7a64", glow: "rgba(255,112,86,0.30)", width: 2.0, pulse: true },
	tls: { color: "#ffb270", glow: "rgba(255,173,80,0.24)", width: 1.45, pulse: false },
	storage: { color: "#d44058", glow: "rgba(212,64,88,0.26)", width: 1.55, pulse: false },
	service: { color: "#e87886", glow: "rgba(232,120,134,0.24)", width: 1.5, pulse: true },
	sibling: { color: "#b56975", glow: "rgba(181,105,117,0.18)", width: 1.25, pulse: false },
};

function makeRng(initialSeed) {
	let s = initialSeed >>> 0;
	return () => {
		s = (Math.imul(s, 1664525) + 1013904223) >>> 0;
		return s / 4294967296;
	};
}

function disk(c, x, y, r, color) {
	c.fillStyle = color;
	c.beginPath();
	c.arc(x, y, r, 0, TAU);
	c.fill();
}

function strokeArc(c, x, y, r, color, w = 1, a = 0, b = TAU) {
	c.strokeStyle = color;
	c.lineWidth = w;
	c.beginPath();
	c.arc(x, y, r, a, b);
	c.stroke();
}

function bloom(c, x, y, r, rgb, alpha) {
	const grd = c.createRadialGradient(x, y, 0, x, y, r);
	for (const [stop, factor] of [
		[0, 1],
		[0.2, 0.63],
		[0.46, 0.2],
		[0.75, 0.049],
		[1, 0],
	]) {
		grd.addColorStop(stop, `rgba(${rgb},${alpha * factor})`);
	}
	c.fillStyle = grd;
	c.fillRect(x - r, y - r, r * 2, r * 2);
}

function tile(size) {
	const cv = document.createElement("canvas");
	cv.width = cv.height = size;
	return cv.getContext("2d");
}

function line(c, x1, y1, x2, y2, col, w = 1) {
	c.beginPath();
	c.moveTo(x1, y1);
	c.lineTo(x2, y2);
	c.strokeStyle = col;
	c.lineWidth = w;
	c.stroke();
}

function radialGrad(c, x, y, r, stops) {
	const g = c.createRadialGradient(x, y, 0, x, y, r);
	for (const [pos, col] of stops) {
		g.addColorStop(pos, col);
	}
	return g;
}

export function membraneShape(a, p) {
	return 1 + 0.02 * sin(3 * a + p) + 0.015 * cos(5 * a + p) + 0.005 * sin(11 * a + p * 2) + 0.003 * sin(17 * a - p);
}

function buildMembrane(k, rand) {
	const c = tile(760);
	const r = 297;
	const ph = k * 1.13;
	c.translate(380, 380);

	function shell(factor, tweak) {
		c.beginPath();
		for (let i = 0; i <= 384; i++) {
			const a = (i * TAU) / 384;
			const q = factor * r * (membraneShape(a, ph) + tweak * sin(10 * a + ph));
			c.lineTo(q * cos(a), q * sin(a));
		}
		c.closePath();
	}

	shell(1, 0);
	c.shadowColor = "#ff032e";
	c.shadowBlur = 30;
	c.fillStyle = "#28040e";
	c.fill();
	c.shadowBlur = 0;

	c.save();
	c.clip();
	c.fillStyle = radialGrad(c, -16, -33, 360, [
		[0, "#1b0309"],
		[0.44, "#200308"],
		[0.68, "#3c040d"],
		[0.79, "#660a17"],
		[0.96, "#910b19"],
		[1, "#49101c"],
	]);
	c.fillRect(-365, -365, 730, 730);
	bloom(c, -150, -212, 280, "247,12,44", 0.28);
	bloom(c, 80, 189, 220, "255,9,34", 0.14);

	for (let i = 0; i < 9000; i++) {
		const a = rand() * TAU;
		const u = rand() ** 0.5;
		const z = (0.53 + 0.48 * u) * r * membraneShape(a, ph);
		disk(c, cos(a) * z, sin(a) * z, 0.18 + 1.93 * rand() ** 4, `rgba(255,71,77,${rand() * 0.49})`);
	}
	for (let i = 0; i < 38; i++) {
		const t = rand() * TAU;
		const len = 0.02 + rand() * 0.6;
		strokeArc(c, 0, 0, r * (0.76 + 0.23 * rand()), "#ff52451c", rand() * 1.8, t, t + len);
	}
	for (let i = 0; i < 550; i++) {
		const a = rand() * TAU;
		const q = r * rand() ** 0.48;
		disk(c, cos(a) * q, sin(a) * q, rand() * 2.7, `rgba(255,103,108,${rand() * 0.63})`);
	}
	c.restore();

	const rim = c.createLinearGradient(-180, -250, 190, 260);
	for (const [pos, col] of [
		[0, "#ffa28c"],
		[0.12, "#ff3446"],
		[0.3, "#b51631"],
		[0.53, "#8a101c"],
		[0.76, "#ff3a49"],
		[0.89, "#ff9381"],
		[1, "#ac0d19"],
	]) {
		rim.addColorStop(pos, col);
	}

	for (const [rad, lw, ink, jitter] of [
		[1.015, 1, "#ff4250aa", 0.004],
		[1, 13, "#ea011e6a", 0],
		[0.997, 3.3, rim, 0],
		[0.985, 1.4, "#ff433e", 0.002],
		[0.946, 1, "#fc544840", 0.012],
		[0.923, 1, "#fc273750", 0.005],
	]) {
		shell(rad, jitter);
		c.strokeStyle = ink;
		c.lineWidth = lw;
		c.stroke();
	}

	for (let i = 0; i < 2600; i++) {
		const a = rand() * TAU;
		const t = r * membraneShape(a, ph) * (1 + (rand() - 0.5) * rand() ** 3 * 0.18);
		const w = 0.3 + rand() ** 4 * 2.55;
		disk(c, t * cos(a), t * sin(a), w, `rgba(255,88,80,${rand() * 0.88})`);
	}
	for (let i = 0; i < 13; i++) {
		const a = ph + rand() * TAU;
		const t = r * membraneShape(a, ph);
		bloom(c, t * cos(a), t * sin(a), 6 + rand() * 32, "250,20,21", 0.85);
		disk(c, t * cos(a), t * sin(a), 1 + rand() * 1.7, "#ffab85");
	}
	return c.canvas;
}

function buildCorpuscle(tone, rand) {
	const c = tile(176);
	c.translate(88, 88);
	const colors =
		tone === 2
			? ["#ffb757", "#ff7226", "#bd3204", "#6e1006", "#370406"]
			: tone === 1
				? ["#ff8181", "#f42844", "#be021f", "#86051c", "#360512"]
				: ["#ff8870", "#ff3940", "#e60920", "#990417", "#46010a"];
	const [lit, red, mid, low, dark] = colors;

	bloom(c, 0, 0, 87, tone === 2 ? "255,106,4" : "255,0,29", 0.55);
	disk(
		c,
		0,
		0,
		62,
		radialGrad(c, 0, -3, 66, [
			[0, dark],
			[0.34, low],
			[0.59, mid],
			[0.8, red],
			[0.93, mid],
			[0.99, low],
			[1, dark],
		]),
	);

	const sheen = c.createLinearGradient(-20, -57, 15, 57);
	for (const [pos, col] of [
		[0, lit],
		[0.17, red],
		[0.38, mid],
		[0.64, low],
		[0.8, dark],
		[1, mid],
	]) {
		sheen.addColorStop(pos, col);
	}
	disk(c, 0, -5, 57, sheen);

	const pit = radialGrad(c, 1, -6, 56, [
		[0, dark],
		[0.19, dark],
		[0.46, low],
		[0.71, mid],
		[0.88, red],
		[1, `${red}00`],
	]);
	disk(c, 0, -5, 56, pit);

	c.save();
	c.beginPath();
	c.arc(0, -5, 55, 0, TAU);
	c.clip();
	bloom(c, -22, -47, 57, tone === 2 ? "255,225,109" : "255,147,116", 0.6);
	bloom(c, 4, 26, 32, tone === 2 ? "255,148,34" : "255,53,54", 0.55);
	for (let i = 0; i < 450; i++) {
		const a = rand() * TAU;
		const q = sqrt(rand()) * 57;
		disk(c, q * cos(a), q * sin(a), rand() * 1.35, `rgba(255,207,171,${0.18 * rand()})`);
	}
	c.restore();

	strokeArc(c, 0, -2, 59, lit, 1.8, 3.44, 5.35);
	strokeArc(c, 0, -5, 55, `${lit}cc`, 1.4, 3.79, 4.85);
	strokeArc(c, 0, -7, 27, `${lit}83`, 1.9, 0.98, 2.46);
	return c.canvas;
}

function quadPoint(x0, y0, cx, cy, x1, y1, t) {
	const mt = 1 - t;
	return [mt * mt * x0 + 2 * mt * t * cx + t * t * x1, mt * mt * y0 + 2 * mt * t * cy + t * t * y1];
}

function trimLabel(text, maxChars = 16) {
	if (!text || text.length <= maxChars) return text || "";
	return text.slice(0, maxChars - 1) + "…";
}

export class MicroscopeRenderer {
	constructor(canvas, portraitCanvas) {
		this.canvas = canvas;
		this.ctx = canvas.getContext("2d");
		this.portraitCanvas = portraitCanvas;
		this.portraitCtx = portraitCanvas.getContext("2d");

		const rand = makeRng(413);
		this.sprites = [0, 1, 2].map((tone) => buildCorpuscle(tone, rand));
		this.skins = Array.from({ length: 10 }, (_, i) => buildMembrane(i, rand));

		this.width = 0;
		this.height = 0;
		this.scale = 1;
		this.dpr = 1;
		this.small = false;
		this.backdrop = null;
		this.specks = [];
	}

	rebuildBackdrop(nodes, groupByNamespace = false) {
		const W = this.canvas.clientWidth;
		const H = this.canvas.clientHeight;
		if (!W || !H) return false;

		this.width = W;
		this.height = H;
		this.dpr = min(2.5, max(1.5, window.devicePixelRatio || 1), 3000 / W);
		this.small = W <= 600;

		const { scale } = layoutNodes(nodes, W, H, this.small);
		this.scale = scale;

		this.canvas.width = Math.round(W * this.dpr);
		this.canvas.height = Math.round(H * this.dpr);

		const tmp = document.createElement("canvas");
		tmp.width = this.canvas.width;
		tmp.height = this.canvas.height;
		const c = tmp.getContext("2d");
		c.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);

		const rand = makeRng(8241);
		c.fillStyle = "#090507";
		c.fillRect(0, 0, W, H);
		bloom(c, W * 0.5, H * 0.53, scale * 540, "71,1,16", 0.47);

		c.save();
		c.filter = `blur(${max(3, 7 * scale * this.dpr)}px)`;
		for (let i = 0; i < 34; i++) {
			const x = rand() * W;
			const y = H * (0.13 + 0.7 * rand());
			const sz = (23 + 64 * rand()) * scale;
			c.globalAlpha = 0.06 + 0.14 * rand();
			c.drawImage(this.sprites[i % 2], x - sz / 2, y - sz / 2, sz, sz * 0.78);
		}
		c.restore();

		this.specks = [];
		for (let i = 0; i < 4900; i++) {
			const x = rand() * W;
			const y = rand() * H;
			const z = sin((y / H) * PI);
			const r = 0.15 + rand() ** 4 * 1.65;
			disk(c, x, y, r * scale, `rgba(249,44,58,${z * (0.04 + rand() ** 3 * 0.52)})`);
		}
		for (let i = 0; i < 140; i++) {
			const x = rand() * W;
			const y = H * (0.09 + rand() * 0.81);
			const r = rand() ** 2 * 13 + 1;
			const v = rand();
			bloom(c, x, y, r * scale, "244,12,27", v * 0.36);
			this.specks.push({ x, y, r: 0.48 + 1.12 * rand(), a: rand() * TAU });
		}

		for (const n of nodes) {
			arrangePods(n, groupByNamespace);
			const R = (n.r * 380) / 297;
			bloom(c, n.x, n.y, n.r * 1.36, "193,0,35", 0.41);
			c.drawImage(this.skins[n.skinIndex % this.skins.length], n.x - R, n.y - R, R * 2, R * 2);
		}

		this.backdrop = tmp;
		return true;
	}

	paintPod(c, p, x, y, r, t, alpha = 1) {
		const theta = p.rot + 0.31 * sin(p.phase + t * 0.36);
		const a = t + p.phase;
		const tilt = p.mode ? 0.93 : 0.56 + 0.41 * p.tilt + 0.06 * sin(t * 0.51 + p.phase);

		c.save();
		c.globalAlpha = alpha;

		// Edge / LoadBalancer gateway aura: delicate coral rim separating network gateways.
		if (p.hasLoadBalancer && p.mode === 0) {
			strokeArc(c, x, y, r * 1.17, "rgba(255,148,136,0.52)", clamp(r * 0.075, 1, 1.8), 0, TAU);
			for (let q = 0; q < 4; q++) {
				const ga = q * (PI / 2) + t * 0.18;
				disk(c, x + cos(ga) * r * 1.17, y + sin(ga) * r * 1.17, clamp(r * 0.09, 1.4, 2.4), "#ffd4c2");
			}
		}

		c.save();
		c.translate(x, y);
		c.rotate(theta);
		c.scale(1, tilt);
		const rr = r * 1.43;
		const spriteIdx = p.mode === 2 ? 2 : p.tone > 0.55 ? 1 : 0;
		c.drawImage(this.sprites[spriteIdx], -rr, -rr, rr * 2, rr * 2);

		// Subtle biological cues inside healthy corpuscles (storage nucleus & multi-container ring).
		if (p.mode === 0) {
			if (p.containerCount > 1) {
				strokeArc(c, 0, -2, r * 0.62, "rgba(255,214,196,0.44)", clamp(r * 0.06, 0.9, 1.5), 0.3, TAU - 0.3);
			}
			if (p.hasStorage) {
				disk(c, 0, -2, clamp(r * 0.21, 2.2, 5.2), "rgba(255,190,170,0.45)");
				strokeArc(c, 0, -2, clamp(r * 0.27, 3.0, 6.4), "rgba(255,136,120,0.5)", 0.9, 0, TAU);
			}
		}
		c.restore();

		if (p.mode === 2) {
			const lw = clamp(r * 0.095, 1.35, 3);
			bloom(c, x, y, r * 1.87, "255,106,6", 0.22 + 0.17 * sin(3 * a));
			c.save();
			c.translate(x, y);
			c.rotate(PI / 4);
			c.strokeStyle = "#ffac55";
			c.lineWidth = lw;
			const b = r * 0.91;
			c.strokeRect(-b, -b, 2 * b, 2 * b);
			c.restore();
			disk(c, x, y, max(5, r * 0.55), "#47100a");
			line(c, x, y - r * 0.35, x, y + r * 0.045, "#fff1ce", lw * 1.35);
			disk(c, x, y + r * 0.26, lw * 0.78, "#fff1ce");
		}
		if (p.mode === 1) {
			c.setLineDash([3, 3]);
			strokeArc(c, x, y, r * 1.13, "#fff4df", 1.65, a, a + TAU);
			c.setLineDash([]);
		}
		c.restore();
	}

	drawReticle(x, y, r, ink, thick) {
		const d = 0.41;
		for (let j = 0; j < 4; j++) {
			strokeArc(this.ctx, x, y, r, ink, thick, (j * PI) / 2 - d, (j * PI) / 2 + d);
		}
	}

	drawVeins(activeEdges, podById, focusPod, clock) {
		if (!activeEdges.length || !focusPod) return;
		const g = this.ctx;

		// Pair parallel edges between the same two pods so each gets its own slight curve arc.
		const pairCounts = new Map();
		for (const e of activeEdges) {
			const pairKey = e.fromPodId < e.toPodId ? `${e.fromPodId}|${e.toPodId}` : `${e.toPodId}|${e.fromPodId}`;
			pairCounts.set(pairKey, (pairCounts.get(pairKey) || 0) + 1);
		}
		const pairSeen = new Map();
		const labelCandidates = [];

		for (let idx = 0; idx < activeEdges.length; idx++) {
			const e = activeEdges[idx];
			const from = podById.get(e.fromPodId);
			const to = podById.get(e.toPodId);
			if (!from || !to) continue;

			const style = VEIN_STYLES[e.kind] || VEIN_STYLES.sibling;
			const dx = to.cx - from.cx;
			const dy = to.cy - from.cy;
			const dist = hypot(dx, dy) || 1;
			const ux = dx / dist;
			const uy = dy / dist;

			const x0 = from.cx + ux * from.cr * 0.85;
			const y0 = from.cy + uy * from.cr * 0.85;
			const x1 = to.cx - ux * to.cr * 0.85;
			const y1 = to.cy - uy * to.cr * 0.85;

			const pairKey = e.fromPodId < e.toPodId ? `${e.fromPodId}|${e.toPodId}` : `${e.toPodId}|${e.fromPodId}`;
			const totalOnPair = pairCounts.get(pairKey) || 1;
			const seenIdx = pairSeen.get(pairKey) || 0;
			pairSeen.set(pairKey, seenIdx + 1);

			const baseBend = (seenIdx - (totalOnPair - 1) / 2) * 34 + (totalOnPair === 1 ? (idx % 2 === 0 ? 1 : -1) * min(38, dist * 0.16) : 0);
			const nx = -uy;
			const ny = ux;
			const mx = (x0 + x1) / 2 + nx * baseBend;
			const my = (y0 + y1) / 2 + ny * baseBend;

			// Soft capillary glow under-stroke.
			g.save();
			g.beginPath();
			g.moveTo(x0, y0);
			g.quadraticCurveTo(mx, my, x1, y1);
			g.strokeStyle = style.glow;
			g.lineWidth = style.width * 3.1;
			g.lineCap = "round";
			g.stroke();

			// Crisp organic capillary vessel.
			g.beginPath();
			g.moveTo(x0, y0);
			g.quadraticCurveTo(mx, my, x1, y1);
			g.strokeStyle = style.color;
			g.lineWidth = style.width;
			if (e.kind === "tls") g.setLineDash([4, 4]);
			g.stroke();
			g.setLineDash([]);

			// Endpoint capillary anchors.
			disk(g, x0, y0, 2.3, style.color);
			disk(g, x1, y1, 2.6, "#fff1e2");

			// Traveling blood pulse bead along active traffic veins.
			if (style.pulse) {
				const phase = ((clock * 0.42) + idx * 0.23) % 1;
				const [px, py] = quadPoint(x0, y0, mx, my, x1, y1, phase);
				bloom(g, px, py, 9, "255,140,120", 0.55);
				disk(g, px, py, 2.4, "#fff6eb");
			}
			g.restore();

			const [lx, ly] = quadPoint(x0, y0, mx, my, x1, y1, 0.5);
			labelCandidates.push({ x: lx, y: ly, label: e.label, color: style.color });
		}

		// Render non-overlapping midpoint edge labels only in clear negative space away from pod cells.
		const lf = clamp(this.width * 0.0082, 8.5, 11.5);
		g.save();
		g.font = `${lf}px "OpenMono Kinky", monospace`;
		g.textAlign = "center";
		g.textBaseline = "middle";
		const placed = [];
		const allPods = [...podById.values()];

		for (const item of labelCandidates.slice(0, 5)) {
			const text = trimLabel(item.label, 18);
			if (!text) continue;
			const tw = g.measureText(text).width;
			const w = tw + lf * 1.1;
			const h = lf * 1.55;
			const x = clamp(item.x, w * 0.5 + 6, this.width - w * 0.5 - 6);
			const y = clamp(item.y, h * 0.5 + 4, this.height - h * 0.5 - 4);
			const hitsPod = allPods.some((p) => abs(p.cx - x) < p.cr + w * 0.42 && abs(p.cy + p.cr * 0.2 - y) < p.cr + h * 0.7);
			if (hitsPod) continue;
			if (placed.some((p) => abs(p.x - x) < (p.w + w) * 0.54 && abs(p.y - y) < (p.h + h) * 0.6)) {
				continue;
			}
			placed.push({ x, y, w, h });
			g.fillStyle = "rgba(18,6,10,0.9)";
			g.strokeStyle = item.color;
			g.lineWidth = 0.85;
			g.beginPath();
			g.roundRect(x - w / 2, y - h / 2, w, h, 2);
			g.fill();
			g.stroke();
			g.fillStyle = "#ffe8dc";
			g.fillText(text, x, y + 0.03 * lf);
		}
		g.restore();
	}

	draw(nodes, picked, hover, clock, edges = [], podById = new Map(), options = {}) {
		if (!this.backdrop) return;
		const g = this.ctx;
		const W = this.width;
		const H = this.height;
		const S = this.scale;
		const showMicroLabels = !!options.showMicroLabels;

		g.setTransform(1, 0, 0, 1, 0, 0);
		g.drawImage(this.backdrop, 0, 0);
		g.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);

		for (const m of this.specks) {
			const v = m.a + clock * 0.29;
			disk(g, m.x + cos(v) * 6, m.y + sin(v) * 10, m.r * max(0.6, S), `rgba(255,76,76,${0.34 + 0.29 * sin(v * 2)})`);
		}

		// Compute positions first so veins can connect live pod centers accurately.
		for (const n of nodes) {
			for (const p of n.pods) {
				const cpu = p.cpuMilli != null ? min(p.cpuMilli, 1000) : 90;
				const tt = clock * (0.14 + cpu * 0.00094);
				const a = tt + p.phase;
				p.cx = n.x + (p.x + 0.023 * cos(a) + 0.012 * sin(tt * 1.71)) * n.r;
				p.cy = n.y + (p.y + 0.028 * sin(a * 1.25)) * n.r;
				p.cr = p.r * n.r * (1 + 0.03 * sin(clock * 1.23 + p.phase));
			}
		}

		// Identify focused pod and its connected capillary veins.
		const focusPod = hover?.node ? hover : picked?.node ? picked : null;
		let activeEdges = [];
		const connectedIds = new Set();
		if (focusPod && edges.length > 0) {
			activeEdges = edges.filter((e) => e.fromPodId === focusPod.id || e.toPodId === focusPod.id);
			if (activeEdges.length > 0) {
				connectedIds.add(focusPod.id);
				for (const e of activeEdges) {
					connectedIds.add(e.fromPodId);
					connectedIds.add(e.toPodId);
				}
			}
		}

		// Draw capillary veins underneath the focused pods so corpuscles sit cleanly on top of vessels.
		if (activeEdges.length > 0) {
			this.drawVeins(activeEdges, podById, focusPod, clock);
		}

		const dimUnrelated = activeEdges.length > 0 && options.dimUnrelated !== false;

		for (const n of nodes) {
			const ph = (n.skinIndex % this.skins.length) * 1.13;
			for (const p of n.pods) {
				const isRelated = !dimUnrelated || connectedIds.has(p.id) || p.mode === 2;
				const alpha = isRelated ? 1 : 0.36;
				this.paintPod(g, p, p.cx, p.cy, p.cr, clock, alpha);

				// Subtle rose focus ring on vein-connected neighbors.
				if (dimUnrelated && connectedIds.has(p.id) && p !== focusPod) {
					strokeArc(g, p.cx, p.cy, max(7, p.cr * 1.3), "rgba(255,198,176,0.52)", 1.1, 0, TAU);
				}
			}

			for (let j = 0; j < 21; j++) {
				const a = j * 8.217 + clock * 0.052;
				const q = n.r * (0.94 + 0.013 * cos(j + clock)) * membraneShape(a, ph);
				disk(g, n.x + cos(a) * q, n.y + sin(a) * q, (0.66 + 0.47 * sin(j + clock)) * max(0.75, S), "#ff8381");
			}

			if (!n.ready && !n.virtualGroup) {
				g.setLineDash([5, 5]);
				strokeArc(g, n.x, n.y, n.r * 1.03, "#ffad50aa", 1.5);
				g.setLineDash([]);
			}

			if (n === picked || n === hover) {
				this.drawReticle(n.x, n.y, n.r * 1.065, "#ffe0c9", 1.5);
			}
		}

		// Subtle workload micro-labels for spaced nodes (such as a single-node homelab) and connected neighbors.
		const mf = clamp(W * 0.0085, 8.8, 12.2);
		g.save();
		g.font = `${mf}px "OpenMono Kinky", monospace`;
		g.textAlign = "center";
		g.textBaseline = "top";
		const placedMicro = [];

		for (const n of nodes) {
			const autoLabelNode = showMicroLabels && n.pods.length <= 20 && n.r >= 95;
			for (const p of n.pods) {
				const isFocus = p === picked || p === hover;
				const isNeighbor = connectedIds.has(p.id);
				if (!autoLabelNode && !isNeighbor) continue;
				if (!isFocus && !isNeighbor && p.cr < 12) continue;

				const text = trimLabel(p.shortName || p.name, 16);
				const tw = g.measureText(text).width;
				const lx = p.cx;
				const ly = p.cy + p.cr * 1.18 + 3;

				if (!isFocus && placedMicro.some((m) => abs(m.x - lx) < (m.w + tw) * 0.52 && abs(m.y - ly) < mf * 1.25)) {
					continue;
				}
				placedMicro.push({ x: lx, y: ly, w: tw });

				g.shadowColor = "rgba(9,5,7,0.95)";
				g.shadowBlur = 4;
				g.fillStyle = isFocus
					? "#fff4e6"
					: isNeighbor
						? "#ffd9cd"
						: dimUnrelated
							? "rgba(214,174,178,0.34)"
							: "rgba(236,198,200,0.82)";
				g.fillText(text, lx, ly);
			}
		}
		g.restore();

		for (const p of [picked, hover]) {
			if (!p || !p.node) continue;
			const r = max(9, p.cr * 1.52);
			this.drawReticle(p.cx, p.cy, r, "#fff9e8", clamp(S * 1.7, 1.25, 3));
			if (p === picked) {
				strokeArc(g, p.cx, p.cy, r + 2, "#ffdcc855", 0.8);
				if (p.mode === 2) {
					const v = (clock * 0.67) % 1;
					strokeArc(g, p.cx, p.cy, r + v * p.cr * 1.9, `rgba(255,159,61,${0.74 * (1 - v) ** 2})`, 1.4);
				}
			}
		}

		// Spatial node tags.
		const f = clamp(W * 0.012, 10.2, 23);
		g.font = `${f}px "OpenMono Kinky", monospace`;
		g.textBaseline = "middle";
		g.textAlign = "center";

		for (const n of nodes) {
			const ph = (n.skinIndex % this.skins.length) * 1.13;
			const active = (picked?.node || picked) === n;
			const over = (hover?.node || hover) === n;
			const label = n.name;
			const tw = g.measureText(label).width;
			const h = f * 1.82;
			const w = tw + f * 1.6;
			const lx = clamp(n.tx, w * 0.5 + 6, W - w * 0.5 - 6);
			const ly = clamp(n.ty, h * 0.5 + 4, H - h * 0.5 - 3);
			const a = Math.atan2(ly - n.y, lx - n.x);
			const rx = n.x + n.r * cos(a) * membraneShape(a, ph);
			const ry = n.y + n.r * sin(a) * membraneShape(a, ph);
			const color = active || over ? "#ff5365" : "#b04854";

			line(g, rx, ry, lx, ly, color, 0.85);
			disk(g, rx, ry, 2.15, color);

			g.fillStyle = active || over ? "#ef213d" : "#190a0ff5";
			g.strokeStyle = active || over ? "#ff495d" : "#682832";
			g.lineWidth = 1;
			g.beginPath();
			g.roundRect(lx - w / 2, ly - h / 2, w, h, 2);
			g.fill();
			g.stroke();

			g.fillStyle = active || over ? "#fff8ef" : "#f3d1ce";
			g.fillText(label, lx, ly + 0.035 * f);
			n.hit = [lx, ly, w, h];
		}
	}

	drawPortrait(item) {
		const c = this.portraitCtx;
		c.clearRect(0, 0, 144, 144);
		if (!item) return;

		if (item.node) {
			this.paintPod(c, item, 72, 72, 41, 0, 1);
			for (let i = 0; i < 4; i++) {
				strokeArc(c, 72, 72, 68, "#81323b", 2, (i * PI) / 2 - 0.56, (i * PI) / 2 + 0.56);
			}
		} else {
			c.drawImage(this.skins[item.skinIndex % this.skins.length], -10, -10, 164, 164);
		}
	}

	hitTest(nodes, clientX, clientY) {
		const rect = this.canvas.getBoundingClientRect();
		const x = clientX - rect.left;
		const y = clientY - rect.top;

		for (const n of nodes) {
			if (!n.hit) continue;
			const [lx, ly, w, h] = n.hit;
			if (abs(x - lx) < w * 0.5 + 3 && abs(y - ly) < h * 0.5 + 3) {
				return n;
			}
		}
		for (const n of nodes) {
			if (hypot(x - n.x, y - n.y) > n.r * 1.06) continue;
			let closest = null;
			let dist = 1e6;
			for (const p of n.pods) {
				const d = hypot(x - p.cx, y - p.cy);
				if (d < max(9, p.cr * 1.25) && d < dist) {
					dist = d;
					closest = p;
				}
			}
			return closest || n;
		}
		return null;
	}
}
