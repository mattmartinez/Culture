const { sin, cos, hypot, max, min, sqrt, PI } = Math;
const TAU = 2 * PI;

// Curated reference coordinates [x, y, r, labelX, labelY] in 1000x500 (wide) and 500x500 (mobile) space.
const PRESETS_WIDE = {
	1: [[500, 266, 192, 500, 34]],
	2: [
		[378, 262, 166, 360, 44],
		[720, 258, 134, 738, 68],
	],
	3: [
		[505, 239, 175, 475, 33],
		[174, 287, 118, 105, 114],
		[833, 271, 126, 871, 107],
	],
	4: [
		[465, 245, 162, 452, 42],
		[192, 198, 108, 112, 50],
		[790, 206, 120, 868, 46],
		[722, 400, 74, 838, 452],
	],
	5: [
		[484, 238, 155, 469, 43],
		[196, 165, 108, 102, 36],
		[798, 177, 116, 882, 36],
		[275, 385, 80, 167, 449],
		[722, 394, 79, 845, 443],
	],
	6: [
		[484, 238, 155, 469, 43],
		[196, 165, 108, 102, 36],
		[798, 177, 116, 882, 36],
		[275, 385, 80, 167, 449],
		[722, 394, 79, 845, 443],
		[82, 334, 50, 61, 418],
	],
	7: [
		[484, 238, 155, 469, 43],
		[196, 165, 108, 102, 36],
		[798, 177, 116, 882, 36],
		[275, 385, 80, 167, 449],
		[722, 394, 79, 845, 443],
		[82, 334, 50, 61, 418],
		[928, 324, 48, 937, 405],
	],
};

const PRESETS_MOBILE = {
	1: [[250, 266, 164, 250, 48]],
	2: [
		[224, 156, 104, 224, 24],
		[282, 376, 86, 282, 480],
	],
	3: [
		[250, 306, 134, 252, 477],
		[103, 117, 83, 93, 17],
		[388, 111, 83, 405, 16],
	],
	4: [
		[250, 240, 106, 258, 94],
		[102, 122, 68, 72, 28],
		[396, 126, 74, 424, 28],
		[356, 388, 62, 376, 470],
	],
	5: [
		[253, 240, 101, 261, 92],
		[94, 122, 68, 68, 30],
		[402, 126, 73, 429, 31],
		[127, 384, 54, 99, 466],
		[362, 384, 60, 381, 467],
	],
	6: [
		[253, 240, 101, 261, 92],
		[94, 122, 68, 68, 30],
		[402, 126, 73, 429, 31],
		[127, 384, 54, 99, 466],
		[362, 384, 60, 381, 467],
		[62, 250, 40, 53, 302],
	],
	7: [
		[253, 240, 101, 261, 92],
		[94, 122, 68, 68, 30],
		[402, 126, 73, 429, 31],
		[127, 384, 54, 99, 466],
		[362, 384, 60, 381, 467],
		[62, 250, 40, 53, 302],
		[434, 250, 39, 446, 302],
	],
};

// Deterministic FNV-1a hash normalized to [0, 1) for stable per-pod traits across live updates.
export function hashUnit(str, salt = 0) {
	let h = (2166136261 ^ salt) >>> 0;
	for (let i = 0; i < str.length; i++) {
		h ^= str.charCodeAt(i);
		h = Math.imul(h, 16777619) >>> 0;
	}
	return h / 4294967296;
}

// Compute organic membrane positions and non-overlapping label positions for any number of nodes.
export function layoutNodes(nodes, width, height, small) {
	const vw = small ? 500 : 1000;
	const vh = 500;
	const scale = min(width / vw, height / vh);
	const ox = (width - scale * vw) / 2;
	const oy = (height - scale * vh) / 2;

	const count = nodes.length;
	if (count === 0) {
		return { scale, ox, oy };
	}

	const preset = (small ? PRESETS_MOBILE : PRESETS_WIDE)[count];
	if (preset) {
		for (let i = 0; i < count; i++) {
			const [x, y, r, lx, ly] = preset[i];
			const n = nodes[i];
			n.x = ox + x * scale;
			n.y = oy + y * scale;
			n.r = r * scale;
			n.tx = ox + lx * scale;
			n.ty = oy + ly * scale;
		}
		return { scale, ox, oy };
	}

	// General N-node organic membrane packing (8+ nodes) preserving dark channels between cells.
	const cx = vw * (small ? 0.5 : 0.485);
	const cy = vh * 0.5;
	const aspectX = small ? 1.0 : 1.85;

	const items = nodes.map((n, i) => {
		const weight = sqrt(max(n.pods.length, 3));
		return { node: n, i, weight, x: cx, y: cy, r: weight * 24 };
	});

	const maxWeight = max(...items.map((it) => it.weight), 1);
	for (const it of items) {
		it.r = 26 + (it.weight / maxWeight) * 58;
	}

	// Golden-angle spiral seed centered on the largest node.
	const golden = 2.399963229728653;
	for (let i = 1; i < items.length; i++) {
		const angle = i * golden + 0.55;
		const dist = items[0].r + items[i].r + 22 + sqrt(i) * 28;
		items[i].x = cx + cos(angle) * dist * (aspectX * 0.62);
		items[i].y = cy + sin(angle) * dist * 0.72;
	}

	// Iterative repulsion with early centering, followed by pure separation passes to guarantee dark channels.
	for (let iter = 0; iter < 220; iter++) {
		const centerPull = iter < 100 ? 1 - iter / 100 : 0;
		for (let i = 0; i < items.length; i++) {
			const a = items[i];
			for (let j = i + 1; j < items.length; j++) {
				const b = items[j];
				const dx = b.x - a.x;
				const dy = b.y - a.y;
				const d = hypot(dx, dy) || 0.01;
				const channel = max(16, min(a.r, b.r) * 0.28);
				const minDist = a.r + b.r + channel;
				if (d < minDist) {
					const push = ((minDist - d) * 0.52) / d;
					const wA = i === 0 ? 0.15 : 0.5;
					const wB = 1 - wA;
					a.x -= dx * push * wA;
					a.y -= dy * push * wA;
					b.x += dx * push * wB;
					b.y += dy * push * wB;
				}
			}
			if (i > 0 && centerPull > 0) {
				a.x += (cx - a.x) * 0.012 * centerPull;
				a.y += (cy - a.y) * 0.022 * centerPull;
			}
		}
	}

	// Fit packed bounds into the virtual field with margin for labels.
	let minX = Infinity;
	let maxX = -Infinity;
	let minY = Infinity;
	let maxY = -Infinity;
	for (const it of items) {
		minX = min(minX, it.x - it.r);
		maxX = max(maxX, it.x + it.r);
		minY = min(minY, it.y - it.r);
		maxY = max(maxY, it.y + it.r);
	}

	const padX = small ? 30 : 48;
	const padY = 46;
	const spanX = max(1, maxX - minX);
	const spanY = max(1, maxY - minY);
	const fit = min((vw - padX * 2) / spanX, (vh - padY * 2) / spanY);
	const midX = (minX + maxX) / 2;
	const midY = (minY + maxY) / 2;

	for (const it of items) {
		it.vx = vw / 2 + (it.x - midX) * fit;
		it.vy = vh / 2 + (it.y - midY) * fit;
		it.vr = it.r * fit;
		it.node.x = ox + it.vx * scale;
		it.node.y = oy + it.vy * scale;
		it.node.r = it.vr * scale;
	}

	// Place node labels in negative space outside membranes with minimal overlap.
	const placedLabels = [];
	const angles = [-PI / 2, PI / 2, -PI / 3, -2 * PI / 3, PI / 3, 2 * PI / 3, 0, PI, -PI / 6, -5 * PI / 6, PI / 6, 5 * PI / 6];
	for (const it of items) {
		const estW = max(58, it.node.name.length * 6.4 + 18);
		const estH = 22;
		let bestScore = Infinity;
		let bestX = it.vx;
		let bestY = it.vy - it.vr - 24;

		for (const ang of angles) {
			const dist = it.vr + 22;
			const lx = Math.max(estW / 2 + 8, Math.min(vw - estW / 2 - 8, it.vx + cos(ang) * dist));
			const ly = Math.max(estH / 2 + 6, Math.min(vh - estH / 2 - 6, it.vy + sin(ang) * dist));
			let score = Math.abs(sin(ang)) < 0.3 ? 12 : 0;

			for (const other of items) {
				const d = hypot(lx - other.vx, ly - other.vy);
				const clearance = other.vr + 14;
				if (d < clearance) {
					score += (clearance - d) * 20;
				}
			}
			for (const prev of placedLabels) {
				const oxGap = (estW + prev.w) / 2 + 6 - Math.abs(lx - prev.x);
				const oyGap = (estH + prev.h) / 2 + 4 - Math.abs(ly - prev.y);
				if (oxGap > 0 && oyGap > 0) {
					score += oxGap * oyGap * 3;
				}
			}
			if (score < bestScore) {
				bestScore = score;
				bestX = lx;
				bestY = ly;
			}
		}

		placedLabels.push({ x: bestX, y: bestY, w: estW, h: estH });
		it.node.tx = ox + bestX * scale;
		it.node.ty = oy + bestY * scale;
	}

	return { scale, ox, oy };
}

// Allocate stable, non-overlapping relative pod coordinates inside a node membrane.
// When groupByNamespace is true (live clusters), pods in the same namespace settle into neighboring sectors.
export function arrangePods(node, groupByNamespace = false) {
	const pods = node.pods;
	const m = pods.length;
	if (m === 0) return;

	let minMem = Infinity;
	let maxMem = 0;
	for (const p of pods) {
		if (p.memBytes != null && p.memBytes > 0) {
			minMem = min(minMem, p.memBytes);
			maxMem = max(maxMem, p.memBytes);
		}
	}
	const hasSpread = maxMem > minMem;

	if (groupByNamespace && m > 2) {
		// Assign each namespace an angular sector weighted by pod count so siblings cluster organically.
		const groups = new Map();
		for (const p of pods) {
			if (!groups.has(p.ns)) groups.set(p.ns, []);
			groups.get(p.ns).push(p);
		}
		const nsList = [...groups.entries()].sort((a, b) => b[1].length - a[1].length || a[0].localeCompare(b[0]));

		let cursor = -PI * 0.65;
		const targets = new Map();
		for (const [, list] of nsList) {
			const span = (list.length / m) * TAU;
			const mid = cursor + span * 0.5;
			list.forEach((p, idx) => {
				const memNorm = p.memBytes != null && hasSpread ? (p.memBytes - minMem) / (maxMem - minMem) : p.vr;
				const sizeBase = 0.4 + 0.34 * memNorm;
				p.r = (sizeBase / sqrt(max(m, 3))) * (p.mode ? 1.24 : 1);

				// Edge/LoadBalancer pods sit nearer the rim; central apps float closer to the middle.
				const subAngle = list.length === 1 ? mid : cursor + ((idx + 0.5) / list.length) * span;
				const radial = p.hasLoadBalancer ? 0.62 : 0.28 + ((idx % 3) * 0.17) + (list.length === 1 ? 0.16 : 0);
				p.x = radial * cos(subAngle);
				p.y = radial * sin(subAngle);
				targets.set(p, { ax: cos(mid) * 0.46, ay: sin(mid) * 0.46 });
			});
			cursor += span;
		}

		for (let iter = 0; iter < 80; iter++) {
			const pull = iter < 35 ? 0.015 * (1 - iter / 35) : 0;
			for (let i = 0; i < m; i++) {
				const p = pods[i];
				if (pull > 0) {
					const tgt = targets.get(p);
					p.x += (tgt.ax - p.x) * pull;
					p.y += (tgt.ay - p.y) * pull;
				}
				for (let j = i + 1; j < m; j++) {
					const b = pods[j];
					const dx = p.x - b.x;
					const dy = p.y - b.y;
					const d = hypot(dx, dy) || 0.01;
					const pad = p.ns === b.ns ? 0.11 : 0.16;
					const over = p.r + b.r + pad - d;
					if (over > 0) {
						const f = (over * 0.45) / d;
						p.x += dx * f;
						p.y += dy * f;
						b.x -= dx * f;
						b.y -= dy * f;
					}
				}
				const lim = 0.86 - p.r;
				const d = hypot(p.x, p.y);
				if (d > lim && d > 0) {
					p.x *= lim / d;
					p.y *= lim / d;
				}
			}
		}
		return;
	}

	pods.forEach((p, i) => {
		const memNorm = p.memBytes != null && hasSpread ? (p.memBytes - minMem) / (maxMem - minMem) : p.vr;
		const ang = 2.399963 * i + 1.7 * node.skinIndex;
		const rr = i === 0 ? 0.115 : sqrt((i + 0.2) / m) * 0.81;
		p.x = rr * cos(ang);
		p.y = rr * sin(ang);
		const sizeBase = 0.42 + 0.37 * memNorm;
		p.r = (sizeBase / sqrt(max(m, 3))) * (p.mode ? 1.26 : 1);
	});

	for (let iter = 0; iter < 64; iter++) {
		for (let i = 0; i < m; i++) {
			const p = pods[i];
			for (let j = i + 1; j < m; j++) {
				const b = pods[j];
				const dx = p.x - b.x;
				const dy = p.y - b.y;
				const d = hypot(dx, dy) || 0.01;
				const over = p.r + b.r + 0.09 - d;
				if (over > 0) {
					const f = (over * 0.42) / d;
					p.x += dx * f;
					p.y += dy * f;
					b.x -= dx * f;
					b.y -= dy * f;
				}
			}
			const lim = 0.897 - p.r;
			const d = hypot(p.x, p.y);
			if (d > lim && d > 0) {
				p.x *= lim / d;
				p.y *= lim / d;
			}
		}
	}
}
