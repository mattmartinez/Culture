import { LABEL_TOP, PLATELET_NAME, labelFont, microFont } from "./layout.js";
import { restingAlpha } from "./motion.js";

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
	run: { color: "#dcc0c2", glow: "rgba(220,192,194,0.20)", width: 1.4, pulse: true },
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

// Past this many nodes, labels would cover the cells, so only the ones that matter stay.
const MAX_LABELED_NODES = 12;

// High-resolution 960x960 procedural membrane skin so deep optical zoom stays razor sharp.
const MEMBRANE_TILE = 960;
const MEMBRANE_HALF = 480;
const MEMBRANE_R = 375;

function buildMembrane(k) {
	const rand = makeRng(4130 + k * 7919);
	const c = tile(MEMBRANE_TILE);
	const r = MEMBRANE_R;
	const sc = MEMBRANE_TILE / 760;
	const ph = k * 1.13;
	c.translate(MEMBRANE_HALF, MEMBRANE_HALF);

	function shell(factor, tweak) {
		c.beginPath();
		for (let i = 0; i <= 420; i++) {
			const a = (i * TAU) / 420;
			const q = factor * r * (membraneShape(a, ph) + tweak * sin(10 * a + ph));
			c.lineTo(q * cos(a), q * sin(a));
		}
		c.closePath();
	}

	shell(1, 0);
	c.shadowColor = "#ff032e";
	c.shadowBlur = 30 * sc;
	c.fillStyle = "#28040e";
	c.fill();
	c.shadowBlur = 0;

	c.save();
	c.clip();
	c.fillStyle = radialGrad(c, -16 * sc, -33 * sc, 360 * sc, [
		[0, "#1b0309"],
		[0.44, "#200308"],
		[0.68, "#3c040d"],
		[0.79, "#660a17"],
		[0.96, "#910b19"],
		[1, "#49101c"],
	]);
	c.fillRect(-MEMBRANE_HALF, -MEMBRANE_HALF, MEMBRANE_TILE, MEMBRANE_TILE);
	bloom(c, -150 * sc, -212 * sc, 280 * sc, "247,12,44", 0.28);
	bloom(c, 80 * sc, 189 * sc, 220 * sc, "255,9,34", 0.14);

	for (let i = 0; i < 9000; i++) {
		const a = rand() * TAU;
		const u = rand() ** 0.5;
		const z = (0.53 + 0.48 * u) * r * membraneShape(a, ph);
		disk(c, cos(a) * z, sin(a) * z, (0.18 + 1.93 * rand() ** 4) * sc, `rgba(255,71,77,${rand() * 0.49})`);
	}
	for (let i = 0; i < 38; i++) {
		const t = rand() * TAU;
		const len = 0.02 + rand() * 0.6;
		strokeArc(c, 0, 0, r * (0.76 + 0.23 * rand()), "#ff52451c", rand() * 1.8 * sc, t, t + len);
	}
	for (let i = 0; i < 550; i++) {
		const a = rand() * TAU;
		const q = r * rand() ** 0.48;
		disk(c, cos(a) * q, sin(a) * q, rand() * 2.7 * sc, `rgba(255,103,108,${rand() * 0.63})`);
	}
	c.restore();

	const rim = c.createLinearGradient(-180 * sc, -250 * sc, 190 * sc, 260 * sc);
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
		c.lineWidth = lw * sc;
		c.stroke();
	}

	for (let i = 0; i < 2600; i++) {
		const a = rand() * TAU;
		const t = r * membraneShape(a, ph) * (1 + (rand() - 0.5) * rand() ** 3 * 0.18);
		const w = (0.3 + rand() ** 4 * 2.55) * sc;
		disk(c, t * cos(a), t * sin(a), w, `rgba(255,88,80,${rand() * 0.88})`);
	}
	for (let i = 0; i < 13; i++) {
		const a = ph + rand() * TAU;
		const t = r * membraneShape(a, ph);
		bloom(c, t * cos(a), t * sin(a), (6 + rand() * 32) * sc, "250,20,21", 0.85);
		disk(c, t * cos(a), t * sin(a), (1 + rand() * 1.7) * sc, "#ffab85");
	}
	return c.canvas;
}

// High-resolution 264x264 biconcave corpuscle disc so zooming in reveals crisp detail.
function buildCorpuscle(tone, rand) {
	const sz = 264;
	const sc = sz / 176;
	const c = tile(sz);
	c.translate(sz / 2, sz / 2);
	const colors =
		tone === 2
			? ["#ffb757", "#ff7226", "#bd3204", "#6e1006", "#370406"]
			: tone === 1
				? ["#ff8181", "#f42844", "#be021f", "#86051c", "#360512"]
				: ["#ff8870", "#ff3940", "#e60920", "#990417", "#46010a"];
	const [lit, red, mid, low, dark] = colors;

	bloom(c, 0, 0, 87 * sc, tone === 2 ? "255,106,4" : "255,0,29", 0.55);
	disk(
		c,
		0,
		0,
		62 * sc,
		radialGrad(c, 0, -3 * sc, 66 * sc, [
			[0, dark],
			[0.34, low],
			[0.59, mid],
			[0.8, red],
			[0.93, mid],
			[0.99, low],
			[1, dark],
		]),
	);

	const sheen = c.createLinearGradient(-20 * sc, -57 * sc, 15 * sc, 57 * sc);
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
	disk(c, 0, -5 * sc, 57 * sc, sheen);

	const pit = radialGrad(c, 1 * sc, -6 * sc, 56 * sc, [
		[0, dark],
		[0.19, dark],
		[0.46, low],
		[0.71, mid],
		[0.88, red],
		[1, `${red}00`],
	]);
	disk(c, 0, -5 * sc, 56 * sc, pit);

	c.save();
	c.beginPath();
	c.arc(0, -5 * sc, 55 * sc, 0, TAU);
	c.clip();
	bloom(c, -22 * sc, -47 * sc, 57 * sc, tone === 2 ? "255,225,109" : "255,147,116", 0.6);
	bloom(c, 4 * sc, 26 * sc, 32 * sc, tone === 2 ? "255,148,34" : "255,53,54", 0.55);
	for (let i = 0; i < 520; i++) {
		const a = rand() * TAU;
		const q = sqrt(rand()) * 57 * sc;
		disk(c, q * cos(a), q * sin(a), rand() * 1.35 * sc, `rgba(255,207,171,${0.18 * rand()})`);
	}
	c.restore();

	strokeArc(c, 0, -2 * sc, 59 * sc, lit, 1.8 * sc, 3.44, 5.35);
	strokeArc(c, 0, -5 * sc, 55 * sc, `${lit}cc`, 1.4 * sc, 3.79, 4.85);
	strokeArc(c, 0, -7 * sc, 27 * sc, `${lit}83`, 1.9 * sc, 0.98, 2.46);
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

const reticleRadius = (item) => max(9, item.sr * 1.52);

const needsHelp = (item) => item.mode === 2 || item.mode === 4 || !!item.failing;

function formatPodSub(p) {
	if (p.mode === 2) return p.lastExit || p.status;
	if (p.mode === 1 || p.mode === 4) return p.status;
	if (p.memBytes != null) {
		const mib = p.memBytes / 1048576;
		return mib >= 1024 ? `${(mib / 1024).toFixed(1)} GiB` : `${Math.round(mib)} MiB`;
	}
	return p.ns;
}

export class MicroscopeRenderer {
	constructor(canvas, portraitCanvas) {
		this.canvas = canvas;
		this.ctx = canvas.getContext("2d");
		this.portraitCanvas = portraitCanvas;
		this.portraitCtx = portraitCanvas.getContext("2d");

		const rand = makeRng(413);
		this.sprites = [0, 1, 2].map((tone) => buildCorpuscle(tone, rand));
		this.skinCache = new Map();

		this.width = 0;
		this.height = 0;
		this.scale = 1;
		this.dpr = 1;
		this.small = false;
		this.deepField = null;
		this.specks = [];
	}

	getSkin(index) {
		const key = index % 10;
		let skin = this.skinCache.get(key);
		if (!skin) {
			skin = buildMembrane(key);
			this.skinCache.set(key, skin);
		}
		return skin;
	}

	worldToScreen(wx, wy, cam) {
		return [wx * cam.zoom + cam.tx, wy * cam.zoom + cam.ty];
	}

	// Matches the canvas to its place on the page. The backdrop takes long to paint without a GPU,
	// so it is painted again only when the size changes. Returns false while the canvas is not visible.
	fit() {
		const W = this.canvas.clientWidth;
		const H = this.canvas.clientHeight;
		if (!W || !H) return false;
		const dpr = min(2.5, max(1.5, window.devicePixelRatio || 1), 3000 / W);
		if (W === this.width && H === this.height && dpr === this.dpr) return true;

		this.width = W;
		this.height = H;
		this.dpr = dpr;
		this.small = W <= 600;
		this.scale = min(W / (this.small ? 500 : 1000), H / 500);
		this.canvas.width = Math.round(W * dpr);
		this.canvas.height = Math.round(H * dpr);
		this.paintBackdrop();
		return true;
	}

	paintBackdrop() {
		const { width: W, height: H, scale } = this;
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
		for (let i = 0; i < 4200; i++) {
			const x = rand() * W;
			const y = rand() * H;
			const z = sin((y / H) * PI);
			const r = 0.15 + rand() ** 4 * 1.65;
			disk(c, x, y, r * scale, `rgba(249,44,58,${z * (0.04 + rand() ** 3 * 0.5)})`);
		}
		for (let i = 0; i < 160; i++) {
			const x = rand() * W;
			const y = H * (0.06 + rand() * 0.88);
			const r = rand() ** 2 * 12 + 1;
			const v = rand();
			bloom(c, x, y, r * scale, "244,12,27", v * 0.34);
			this.specks.push({
				x,
				y,
				r: 0.48 + 1.15 * rand(),
				a: rand() * TAU,
				depth: 0.35 + rand() * 0.9, // Multi-depth parallax for expanding-universe feel.
			});
		}
		this.deepField = tmp;
	}

	paintPod(c, p, x, y, r, t, alpha = 1) {
		const theta = p.rot + 0.31 * sin(p.phase + t * 0.36);
		const a = t + p.phase;
		c.save();
		if (p.mode === 3) {
			c.globalAlpha = min(1, alpha / restingAlpha(p));
			strokeArc(c, x, y, r * 1.04, "rgba(255,120,124,0.55)", clamp(r * 0.05, 0.9, 1.8), 0, TAU);
		}
		c.globalAlpha = alpha;
		if (p.mode === 4) {
			this.paintOutline(c, p, x, y, r, t);
			c.restore();
			return;
		}
		// A cell that divides turns its face to the reader, so both halves show.
		const isFlat = p.mode || p.mother || p.daughter;
		const tilt = isFlat ? 0.93 : 0.56 + 0.41 * p.tilt + 0.06 * sin(t * 0.51 + p.phase);

		if (p.hasLoadBalancer && p.mode === 0) {
			strokeArc(c, x, y, r * 1.17, "rgba(255,148,136,0.52)", clamp(r * 0.065, 1, 2.4), 0, TAU);
			for (let q = 0; q < 4; q++) {
				const ga = q * (PI / 2) + t * 0.18;
				disk(c, x + cos(ga) * r * 1.17, y + sin(ga) * r * 1.17, clamp(r * 0.075, 1.4, 3.2), "#ffd4c2");
			}
		}

		c.save();
		c.translate(x, y);
		c.rotate(theta);
		c.scale(1, tilt);
		const rr = r * 1.43;
		const spriteIdx = p.mode === 2 ? 2 : p.tone > 0.55 ? 1 : 0;
		c.drawImage(this.sprites[spriteIdx], -rr, -rr, rr * 2, rr * 2);

		if (p.mode === 0) {
			if (p.containerCount > 1) {
				strokeArc(c, 0, -2, r * 0.62, "rgba(255,214,196,0.44)", clamp(r * 0.055, 0.9, 2.2), 0.3, TAU - 0.3);
			}
			if (p.hasStorage) {
				disk(c, 0, -2, clamp(r * 0.21, 2.2, 8.5), "rgba(255,190,170,0.45)");
				strokeArc(c, 0, -2, clamp(r * 0.27, 3.0, 10.5), "rgba(255,136,120,0.5)", clamp(r * 0.04, 0.9, 1.6), 0, TAU);
			}
		}
		c.restore();

		if (p.mode === 2) this.paintAlarm(c, x, y, r, a);
		if (p.mode === 1) {
			const dash = clamp(r * 0.14, 3, 6);
			c.setLineDash([dash, dash]);
			strokeArc(c, x, y, r * 1.13, "#fff4df", clamp(r * 0.075, 1.5, 2.8), a, a + TAU);
			c.setLineDash([]);
		}
		c.restore();
	}

	paintAlarm(c, x, y, r, a) {
		const lw = clamp(r * 0.09, 1.35, 4.2);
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

	// A pod that should exist and does not is a cell with nothing inside.
	paintOutline(c, p, x, y, r, t) {
		const alpha = c.globalAlpha;
		disk(c, x, y, r * 0.96, "rgba(14,5,8,0.72)");
		c.globalAlpha = alpha * (0.86 + 0.14 * sin(1.7 * t + p.phase));
		strokeArc(c, x, y, r, "#ffad50", clamp(r * 0.1, 1.4, 3.4));
		c.globalAlpha *= 0.5;
		strokeArc(c, x, y, r * 0.55, "#ffad50", clamp(r * 0.05, 0.8, 1.8));
	}

	// Joins the old and the new cell of a rollout. The neck gets thinner while the old cell fades.
	paintNeck(c, mother, p, alpha) {
		const dx = p.sx - mother.sx;
		const dy = p.sy - mother.sy;
		const d = hypot(dx, dy);
		const small = min(p.sr, mother.sr);
		if (d < max(p.sr, mother.sr)) return;
		const [ux, uy] = [dx / d, dy / d];
		const strength = clamp((mother.now.alpha - 0.3) / 0.7, 0, 1);
		const waist = small * (0.14 + 0.36 * strength);
		const edge = (item, side, sign) => {
			const along = item.sr * 0.62 * side;
			const across = item.sr * 0.66 * sign;
			return [item.sx + ux * along - uy * across, item.sy + uy * along + ux * across];
		};
		const between = (mother.sr + (d - p.sr)) / 2;
		const middle = (sign) => [mother.sx + ux * between - uy * waist * sign, mother.sy + uy * between + ux * waist * sign];

		c.save();
		if (mother.mode === 3) {
			// The old cell is see-through now, so the neck ends at its rim.
			c.beginPath();
			c.rect(mother.sx - 2 * d, mother.sy - 2 * d, 4 * d, 4 * d);
			c.arc(mother.sx, mother.sy, mother.sr, 0, TAU);
			c.clip("evenodd");
		}
		c.globalAlpha = alpha * (0.45 + 0.55 * strength);
		c.beginPath();
		c.moveTo(...edge(mother, 1, 1));
		c.quadraticCurveTo(...middle(1), ...edge(p, -1, 1));
		c.lineTo(...edge(p, -1, -1));
		c.quadraticCurveTo(...middle(-1), ...edge(mother, 1, -1));
		c.closePath();
		const across = c.createLinearGradient(...middle(1.6), ...middle(-1.6));
		for (const [stop, color] of [
			[0, "#ff5a52"],
			[0.3, "#be021f"],
			[0.6, "#5c0411"],
			[1, "#e60920"],
		]) {
			across.addColorStop(stop, color);
		}
		c.fillStyle = across;
		c.fill();
		c.restore();
	}

	// A platelet is small and uneven. One that works puts out arms, like the ones that close a wound.
	paintPlatelet(c, job, x, y, r, t, alpha = 1) {
		const { phase } = job;
		c.save();
		c.globalAlpha = alpha * (job.suspended ? 0.5 : 1);
		c.save();
		c.translate(x, y);
		c.rotate(job.rot + 0.24 * sin(t * 0.27 + phase));
		if (job.running) {
			c.beginPath();
			for (let i = 0; i < 9; i++) {
				const a = (i / 9) * TAU + 0.18 * sin(phase + i * 2.4);
				const reach = r * (1.36 + 0.16 * sin(i * 2.1 + phase) + 0.07 * sin(t * 1.9 + i));
				c.moveTo(r * 0.7 * cos(a - 0.2), r * 0.7 * sin(a - 0.2));
				c.lineTo(reach * cos(a), reach * sin(a));
				c.lineTo(r * 0.7 * cos(a + 0.2), r * 0.7 * sin(a + 0.2));
			}
			c.fillStyle = "#dcc0c2";
			c.fill();
		}
		c.beginPath();
		for (let i = 0; i < 48; i++) {
			const a = (i / 48) * TAU;
			const q = r * (0.88 + 0.12 * sin(2 * a + phase) + 0.07 * sin(3 * a - phase * 2));
			c.lineTo(q * cos(a), q * sin(a));
		}
		c.closePath();
		if (job.suspended) {
			c.fillStyle = "#1d0d12";
		} else {
			c.fillStyle = radialGrad(c, -r * 0.2, -r * 0.3, r * 1.25, [
				[0, "#f4dedd"],
				[0.42, "#c39da2"],
				[1, "#5f3a44"],
			]);
		}
		c.fill();
		c.strokeStyle = "#ecd3d3";
		c.lineWidth = clamp(r * 0.09, 0.9, 2.4);
		c.stroke();
		if (!job.suspended) {
			for (let i = 0; i < 6; i++) {
				const a = phase + i * 2.4;
				disk(c, r * 0.42 * cos(a), r * 0.42 * sin(a), max(0.6, r * 0.09), "#7c3f4d");
			}
		}
		c.restore();
		if (job.suspended) {
			for (const side of [-1, 1]) line(c, x + side * r * 0.24, y - r * 0.36, x + side * r * 0.24, y + r * 0.36, "#ecd3d3", clamp(r * 0.2, 1.4, 5));
		}
		if (job.failing) this.paintAlarm(c, x, y, r * 1.1, t + phase);
		c.restore();
	}

	drawReticle(x, y, r, ink, thick) {
		const d = 0.41;
		for (let j = 0; j < 4; j++) {
			strokeArc(this.ctx, x, y, r, ink, thick, (j * PI) / 2 - d, (j * PI) / 2 + d);
		}
	}

	drawVeins(activeEdges, byId, clock, zoom) {
		const g = this.ctx;

		const pairCounts = new Map();
		for (const e of activeEdges) {
			const pairKey = e.fromPodId < e.toPodId ? `${e.fromPodId}|${e.toPodId}` : `${e.toPodId}|${e.fromPodId}`;
			pairCounts.set(pairKey, (pairCounts.get(pairKey) || 0) + 1);
		}
		const pairSeen = new Map();
		const labelCandidates = [];
		const widthBoost = clamp(sqrt(zoom), 0.9, 1.85);

		for (let idx = 0; idx < activeEdges.length; idx++) {
			const e = activeEdges[idx];
			const from = byId.get(e.fromPodId);
			const to = byId.get(e.toPodId);
			if (!from || !to) continue;

			const style = VEIN_STYLES[e.kind] || VEIN_STYLES.sibling;
			const dx = to.sx - from.sx;
			const dy = to.sy - from.sy;
			const dist = hypot(dx, dy) || 1;
			const ux = dx / dist;
			const uy = dy / dist;

			const x0 = from.sx + ux * from.sr * 0.85;
			const y0 = from.sy + uy * from.sr * 0.85;
			const x1 = to.sx - ux * to.sr * 0.85;
			const y1 = to.sy - uy * to.sr * 0.85;

			const pairKey = e.fromPodId < e.toPodId ? `${e.fromPodId}|${e.toPodId}` : `${e.toPodId}|${e.fromPodId}`;
			const totalOnPair = pairCounts.get(pairKey) || 1;
			const seenIdx = pairSeen.get(pairKey) || 0;
			pairSeen.set(pairKey, seenIdx + 1);

			const baseBend =
				(seenIdx - (totalOnPair - 1) / 2) * 34 * widthBoost +
				(totalOnPair === 1 ? (idx % 2 === 0 ? 1 : -1) * min(44 * widthBoost, dist * 0.16) : 0);
			const nx = -uy;
			const ny = ux;
			const mx = (x0 + x1) / 2 + nx * baseBend;
			const my = (y0 + y1) / 2 + ny * baseBend;

			g.save();
			g.beginPath();
			g.moveTo(x0, y0);
			g.quadraticCurveTo(mx, my, x1, y1);
			g.strokeStyle = style.glow;
			g.lineWidth = style.width * 3.1 * widthBoost;
			g.lineCap = "round";
			g.stroke();

			g.beginPath();
			g.moveTo(x0, y0);
			g.quadraticCurveTo(mx, my, x1, y1);
			g.strokeStyle = style.color;
			g.lineWidth = style.width * widthBoost;
			if (e.kind === "tls") g.setLineDash([4 * widthBoost, 4 * widthBoost]);
			g.stroke();
			g.setLineDash([]);

			disk(g, x0, y0, 2.3 * widthBoost, style.color);
			disk(g, x1, y1, 2.6 * widthBoost, "#fff1e2");

			if (style.pulse) {
				const phase = (clock * 0.42 + idx * 0.23) % 1;
				const [px, py] = quadPoint(x0, y0, mx, my, x1, y1, phase);
				bloom(g, px, py, 9 * widthBoost, "255,140,120", 0.55);
				disk(g, px, py, 2.4 * widthBoost, "#fff6eb");
			}
			g.restore();

			const [lx, ly] = quadPoint(x0, y0, mx, my, x1, y1, 0.5);
			labelCandidates.push({ x: lx, y: ly, label: e.label, color: style.color });
		}

		const lf = clamp(this.width * 0.0082 * clamp(sqrt(zoom), 0.95, 1.3), 8.5, 13.5);
		g.save();
		g.font = `${lf}px "OpenMono Kinky", monospace`;
		g.textAlign = "center";
		g.textBaseline = "middle";
		const placed = [];
		const cells = [...byId.values()];

		for (const item of labelCandidates.slice(0, 6)) {
			const text = trimLabel(item.label, 20);
			if (!text) continue;
			const tw = g.measureText(text).width;
			const w = tw + lf * 1.1;
			const h = lf * 1.55;
			const x = clamp(item.x, w * 0.5 + 6, this.width - w * 0.5 - 6);
			const y = clamp(item.y, h * 0.5 + 4, this.height - h * 0.5 - 4);
			const hitsCell = cells.some((p) => abs(p.sx - x) < p.sr + w * 0.42 && abs(p.sy + p.sr * 0.2 - y) < p.sr + h * 0.7);
			if (hitsCell) continue;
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

	draw({ nodes, platelets, picked, hover, clock, edges, byId, cam }, options) {
		if (!this.deepField) return;
		const g = this.ctx;
		const W = this.width;
		const H = this.height;
		const S = this.scale;
		const zoom = cam.zoom || 1;
		const showMicroLabels = !!options.showMicroLabels || zoom >= 1.35;

		// 1. Deep-field microscope backdrop with subtle parallax expansion as you zoom in.
		g.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
		g.fillStyle = "#090507";
		g.fillRect(0, 0, W, H);

		const bgZoom = 1 + (zoom - 1) * 0.24;
		const cx = W * 0.5;
		const cy = H * 0.5;
		const panShiftX = (cam.tx - cx * (1 - zoom)) * 0.22;
		const panShiftY = (cam.ty - cy * (1 - zoom)) * 0.22;
		g.save();
		g.translate(cx + panShiftX, cy + panShiftY);
		g.scale(bgZoom, bgZoom);
		g.drawImage(this.deepField, -W / 2, -H / 2, W, H);
		g.restore();

		// 2. Multi-depth parallax dust motes so zooming feels like moving into a living 3D field.
		for (const m of this.specks) {
			const v = m.a + clock * 0.29;
			const zLayer = 1 + (zoom - 1) * m.depth;
			const sx = (m.x - cx) * zLayer + cx + (cam.tx - cx * (1 - zoom)) * m.depth + cos(v) * 6 * zLayer;
			const sy = (m.y - cy) * zLayer + cy + (cam.ty - cy * (1 - zoom)) * m.depth + sin(v) * 10 * zLayer;
			if (sx < -20 || sx > W + 20 || sy < -20 || sy > H + 20) continue;
			const sr = clamp(m.r * max(0.6, S) * (0.75 + 0.25 * zLayer), 0.5, 3.6);
			disk(g, sx, sy, sr, `rgba(255,76,76,${0.32 + 0.28 * sin(v * 2)})`);
		}

		// 3. Draw high-resolution node membranes live at exact zoomed screen coordinates.
		for (const n of nodes) {
			const [nx, ny] = this.worldToScreen(n.x, n.y, cam);
			const nr = n.r * zoom;
			n.sx = nx;
			n.sy = ny;
			n.sr = nr;

			if (nx + nr * 1.45 >= 0 && nx - nr * 1.45 <= W && ny + nr * 1.45 >= 0 && ny - nr * 1.45 <= H) {
				const R = (nr * MEMBRANE_HALF) / MEMBRANE_R;
				bloom(g, nx, ny, nr * 1.36, "193,0,35", 0.41);
				g.drawImage(this.getSkin(n.skinIndex), nx - R, ny - R, R * 2, R * 2);
			}

			for (const p of [...n.ghosts, ...n.pods]) {
				const cpu = p.cpuMilli != null ? min(p.cpuMilli, 1000) : 90;
				const tt = clock * (0.14 + cpu * 0.00094);
				const a = tt + p.phase;
				p.cx = n.x + (p.now.x + 0.023 * cos(a) + 0.012 * sin(tt * 1.71)) * n.r;
				p.cy = n.y + (p.now.y + 0.028 * sin(a * 1.25)) * n.r;
				p.cr = p.now.r * n.r * (1 + 0.03 * sin(clock * 1.23 + p.phase));
				const [psx, psy] = this.worldToScreen(p.cx, p.cy, cam);
				p.sx = psx;
				p.sy = psy;
				p.sr = p.cr * zoom;
			}
		}
		for (const job of platelets) {
			[job.sx, job.sy] = this.worldToScreen(job.x + 2 * cos(clock * 0.21 + job.phase), job.y + 2.6 * sin(clock * 0.29 + job.phase), cam);
			job.sr = job.r * zoom;
		}

		// 4. Capillary veins for the focused cell.
		const focus = [hover, picked].find((item) => item && !item.pods);
		const activeEdges = focus ? edges.filter((e) => e.fromPodId === focus.id || e.toPodId === focus.id) : [];
		const connectedIds = new Set(activeEdges.flatMap((e) => [e.fromPodId, e.toPodId]));
		if (activeEdges.length > 0) this.drawVeins(activeEdges, byId, clock, zoom);

		const dimUnrelated = activeEdges.length > 0 && options.dimUnrelated !== false;

		const isOutside = (item) => item.sx + item.sr * 2 < 0 || item.sx - item.sr * 2 > W || item.sy + item.sr * 2 < 0 || item.sy - item.sr * 2 > H;
		const presence = (item) => (!dimUnrelated || connectedIds.has(item.id) || needsHelp(item) ? 1 : 0.36);
		const ringRelated = (item) => {
			if (!dimUnrelated || !connectedIds.has(item.id) || item === focus) return;
			strokeArc(g, item.sx, item.sy, max(7, item.sr * 1.3), "rgba(255,198,176,0.52)", clamp(1.1 * sqrt(zoom), 1.1, 2.2), 0, TAU);
		};
		for (const job of platelets) {
			if (isOutside(job)) continue;
			this.paintPlatelet(g, job, job.sx, job.sy, job.sr, clock, presence(job));
			ringRelated(job);
		}

		// 5. Pods, rim grit, and node reticles at full vector/high-res crispness.
		for (const n of nodes) {
			const ph = (n.skinIndex % 10) * 1.13;
			for (const p of n.pods) {
				if (p.mother && !isOutside(p)) this.paintNeck(g, p.mother, p, max(presence(p), presence(p.mother)));
			}
			for (const p of [...n.ghosts, ...n.pods]) {
				if (isOutside(p)) continue;
				this.paintPod(g, p, p.sx, p.sy, p.sr, clock, presence(p) * p.now.alpha);
				ringRelated(p);
			}

			for (let j = 0; j < 21; j++) {
				const a = j * 8.217 + clock * 0.052;
				const q = n.sr * (0.94 + 0.013 * cos(j + clock)) * membraneShape(a, ph);
				const gx = n.sx + cos(a) * q;
				const gy = n.sy + sin(a) * q;
				if (gx < -8 || gx > W + 8 || gy < -8 || gy > H + 8) continue;
				disk(g, gx, gy, (0.66 + 0.47 * sin(j + clock)) * max(0.75, S) * clamp(sqrt(zoom), 0.9, 1.9), "#ff8381");
			}

			if (n.trouble) {
				g.setLineDash([5, 5]);
				strokeArc(g, n.sx, n.sy, n.sr * 1.03, "#ffad50aa", 1.5);
				g.setLineDash([]);
			}

			if (n === picked || n === hover) {
				this.drawReticle(n.sx, n.sy, n.sr * 1.065, "#ffe0c9", clamp(1.5 * sqrt(zoom), 1.4, 2.6));
			}
		}

		// 6. Crisp screen-space workload micro-labels (unlocking extra metric sub-lines on deep zoom).
		const mf = microFont(W, zoom);
		const showSubMetrics = zoom >= 2.15;
		g.save();
		g.textAlign = "center";
		g.textBaseline = "top";
		const placedMicro = [];

		g.shadowColor = "rgba(9,5,7,0.96)";
		g.shadowBlur = 4;
		for (const job of platelets) {
			const isFocus = job === picked || job === hover;
			const isFaint = dimUnrelated && !connectedIds.has(job.id) && !job.failing && !isFocus;
			if (isOutside(job) || (!job.hasLabel && !isFocus && zoom < 1.6)) continue;
			const top = job.sy + (isFocus ? reticleRadius(job) : job.sr * (job.failing ? 1.45 : 1.12)) + 3;
			g.globalAlpha = isFaint ? 0.4 : 1;
			g.font = `${mf}px "OpenMono Kinky", monospace`;
			g.fillStyle = isFocus ? "#fff4e6" : "rgba(236,198,200,0.92)";
			g.fillText(trimLabel(job.name, PLATELET_NAME), job.sx, top);
			g.fillStyle = job.failing ? "#ffbf75" : "rgba(205,166,171,0.95)";
			g.fillText(job.note, job.sx, top + mf * 1.18);
		}
		g.globalAlpha = 1;

		for (const n of nodes) {
			const autoLabelNode = showMicroLabels && (n.pods.length <= 20 || zoom >= 1.6) && n.sr >= 85;
			for (const p of n.pods) {
				if (p.sx < -40 || p.sx > W + 40 || p.sy < -40 || p.sy > H + 40) continue;
				const partner = p.mother || p.daughter;
				if (partner && partner.y > p.y) continue; // One label below the pair is enough for both cells.
				const focused = [picked, hover].find((item) => item && (item === p || item === partner));
				const isNeighbor = connectedIds.has(p.id) || connectedIds.has(partner?.id);
				if (!autoLabelNode && !isNeighbor) continue;
				if (!focused && !isNeighbor && p.sr < 12) continue;

				const text = trimLabel(p.shortName || p.name, zoom >= 2.2 ? 22 : 16);
				g.font = `${mf}px "OpenMono Kinky", monospace`;
				const tw = g.measureText(text).width;
				const lx = p.sx;
				const ly = max(p.sy + p.sr * 1.16, focused ? focused.sy + reticleRadius(focused) : 0) + 3;
				const lh = showSubMetrics && p.sr >= 24 ? mf * 2.25 : mf * 1.25;

				if (!focused && placedMicro.some((m) => abs(m.x - lx) < (m.w + tw) * 0.52 && abs(m.y - ly) < max(m.h, lh))) {
					continue;
				}
				placedMicro.push({ x: lx, y: ly, w: tw, h: lh });

				g.fillStyle = focused
					? "#fff4e6"
					: isNeighbor
						? "#ffd9cd"
						: dimUnrelated
							? "rgba(214,174,178,0.34)"
							: "rgba(236,198,200,0.84)";
				g.fillText(text, lx, ly);

				if (showSubMetrics && p.sr >= 24 && (!dimUnrelated || isNeighbor || focused)) {
					g.font = `${mf * 0.84}px "OpenMono Kinky", monospace`;
					g.fillStyle = needsHelp(focused || p) ? "#ffbf75" : "rgba(195,157,162,0.85)";
					g.fillText(formatPodSub(focused || p), lx, ly + mf * 1.15);
				}
			}
		}
		g.restore();

		// 7. Crisp vector selection brackets and failure pulse halo.
		for (const p of [picked, hover]) {
			if (!p || p.pods) continue;
			const r = reticleRadius(p);
			this.drawReticle(p.sx, p.sy, r, "#fff9e8", clamp(S * 1.7 * sqrt(zoom), 1.35, 3.4));
			if (p === picked) {
				strokeArc(g, p.sx, p.sy, r + 2, "#ffdcc855", 0.9);
				if (needsHelp(p)) {
					const v = (clock * 0.67) % 1;
					strokeArc(g, p.sx, p.sy, r + v * p.sr * 1.9, `rgba(255,159,61,${0.74 * (1 - v) ** 2})`, clamp(1.4 * sqrt(zoom), 1.4, 2.5));
				}
			}
		}

		// 8. Spatial node tags rendered crisp in screen space.
		const f = labelFont(W, H);
		g.font = `${f}px "OpenMono Kinky", monospace`;
		g.textBaseline = "middle";
		g.textAlign = "left";

		for (const n of nodes) {
			const ph = (n.skinIndex % 10) * 1.13;
			const active = (picked?.node || picked) === n;
			const over = (hover?.node || hover) === n;
			const trouble = n.trouble ? ` ${n.trouble}` : "";
			const nameWidth = g.measureText(n.name).width;
			const tw = nameWidth + g.measureText(trouble).width;
			const h = f * 1.82;
			const w = tw + f * 1.6;
			const [rawLx, rawLy] = this.worldToScreen(n.tx, n.ty, cam);

			// Hide off-screen node tags only if the whole membrane is completely outside view.
			const outside = n.sx + n.sr * 1.2 < 0 || n.sx - n.sr * 1.2 > W || n.sy + n.sr * 1.2 < 0 || n.sy - n.sr * 1.2 > H;
			const tooCrowded = nodes.length > MAX_LABELED_NODES && n.sr * 2 < w;
			const matters = active || over || n.trouble || n.pods.some(needsHelp);
			if (outside || (tooCrowded && !matters)) {
				n.hit = null;
				continue;
			}

			const lx = clamp(rawLx, w * 0.5 + 6, W - w * 0.5 - 6);
			const ly = clamp(rawLy, h * 0.5 + f * LABEL_TOP, H - h * 0.5 - 3);
			const a = Math.atan2(ly - n.sy, lx - n.sx);
			const rx = n.sx + n.sr * cos(a) * membraneShape(a, ph);
			const ry = n.sy + n.sr * sin(a) * membraneShape(a, ph);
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
			g.fillText(n.name, lx - tw / 2, ly + 0.035 * f);
			g.fillStyle = active || over ? "#fff1ce" : "#ffbf75";
			g.fillText(trouble, lx - tw / 2 + nameWidth, ly + 0.035 * f);
			n.hit = [lx, ly, w, h];
		}
	}

	drawPortrait(item) {
		const c = this.portraitCtx;
		c.clearRect(0, 0, 144, 144);
		if (!item) return;

		if (item.pods) {
			c.drawImage(this.getSkin(item.skinIndex), -10, -10, 164, 164);
			return;
		}
		if (item.node) this.paintPod(c, item, 72, 72, 41, 0, restingAlpha(item));
		else this.paintPlatelet(c, item, 72, 72, 34, 0);
		for (let i = 0; i < 4; i++) {
			strokeArc(c, 72, 72, 68, "#81323b", 2, (i * PI) / 2 - 0.56, (i * PI) / 2 + 0.56);
		}
	}

	hitTest(nodes, platelets, clientX, clientY) {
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
		const job = platelets.find((item) => hypot(x - item.sx, y - item.sy) < max(12, item.sr * 1.35));
		if (job) return job;
		for (const n of nodes) {
			if (hypot(x - n.sx, y - n.sy) > n.sr * 1.06) continue;
			let closest = null;
			let dist = 1e6;
			for (const p of n.pods) {
				const d = hypot(x - p.sx, y - p.sy);
				if (d < max(9, p.sr * 1.25) && d < dist) {
					dist = d;
					closest = p;
				}
			}
			return closest || n;
		}
		return null;
	}
}
