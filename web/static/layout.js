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

// The font size of node labels, in pixels, for one canvas size.
export const labelFont = (width, height) => max(10.2, min(20, width * 0.012, height * 0.038));
// The font size of the small labels at pods and scheduled jobs, in pixels.
export const microFont = (width, zoom) => max(9, min(14, width * 0.0085 * max(1, min(1.32, 0.92 + zoom * 0.14))));
// The canvas starts behind the line of counts, so labels keep this many font sizes of distance from its top.
export const LABEL_TOP = 0.8;

const MONO_WIDTH = 0.605; // Every letter is this wide, as a share of the font size.
const PLATELET_R = 9;
// A platelet label has two lines, the name and the time of the last success.
export const PLATELET_NAME = 16;
const PLATELET_NOTE = 10;
const KEPT_ARRANGEMENTS = 20;

// How close the two cells of a rollout stay, as a share of their radii.
const PAIR_DISTANCE = 0.96;
const LARGEST_POD = 0.41; // Three of this size fit into a node.

const ownerOf = (p) => (p.ownerName ? `${p.ns}/${p.ownerKind}/${p.ownerName}` : "");
const bornAt = (p) => Date.parse(p.createdAt) || 0;

// Keeps every node, pod, and scheduled job where it was, so an update moves only what changed.
export class Places {
	#slots = new Map();
	#spots = new Map();
	#floats = new Map(); // the places of the scheduled jobs, by the size of the field
	#packed = new Map();
	#packedFor = "";
	#look = 0;

	// Playback moves a copy, so the live arrangement comes back unchanged.
	copy() {
		const twin = new Places();
		twin.#slots = new Map(this.#slots);
		twin.#spots = new Map([...this.#spots].map(([key, spot]) => [key, { ...spot }]));
		twin.#floats = new Map([...this.#floats].map(([key, floats]) => [key, new Map(floats)]));
		twin.#packed = new Map(this.#packed);
		twin.#packedFor = this.#packedFor;
		twin.#look = this.#look;
		return twin;
	}

	// Gives each node a slot and each pod a spot. New nodes fill the slots that other nodes left.
	settle(nodes, groupByNamespace, isRewind = false) {
		this.#look++;
		const taken = new Set();
		const claim = (node, slot) => {
			taken.add(slot);
			this.#slots.set(node.id, slot);
			node.slot = slot;
			node.skinIndex = slot;
		};
		const newcomers = [];
		for (const node of nodes) {
			const slot = this.#slots.get(node.id);
			if (slot === undefined || taken.has(slot)) newcomers.push(node);
			else claim(node, slot);
		}
		let free = 0;
		for (const node of newcomers) {
			while (taken.has(free)) free++;
			claim(node, free);
		}
		for (const node of nodes) this.#settlePods(node, groupByNamespace, isRewind);
		this.#forget(nodes);
	}

	// Sets the screen position of every node, label, and platelet for one canvas size.
	layout(nodes, platelets, width, height, small) {
		const vw = small ? 500 : 1000;
		const vh = 500;
		const scale = min(width / vw, height / vh);
		const ox = (width - scale * vw) / 2;
		const oy = (height - scale * vh) / 2;
		const canvas = { left: -ox / scale, right: vw + ox / scale, top: -oy / scale, bottom: vh + oy / scale };

		const real = nodes.filter((n) => !n.virtualGroup).sort((a, b) => a.slot - b.slot);
		const waiting = real.length > 0 ? nodes.filter((n) => n.virtualGroup) : [];
		const cells = real.length > 0 ? real : nodes;
		for (const node of nodes) node.labelSize = labelSize(node, labelFont(width, height) / scale);
		const preset = (small ? PRESETS_MOBILE : PRESETS_WIDE)[cells.length];
		const items = preset
			? cells.map((node, i) => {
					const [x, y, r, lx, ly] = preset[i];
					return { node, x, y, r, label: { x: lx, y: ly, ...node.labelSize } };
				})
			: this.#pack(cells, vw, vh, small);
		if (!preset || !labelsFit(items, canvas)) placeLabels(items, canvas);
		for (const node of waiting) {
			const spot = roomiestCell(items, vw, vh);
			items.push({ node, ...spot });
			items.at(-1).label = placeLabel(items.at(-1), items, canvas);
		}

		for (const it of items) {
			it.node.x = ox + it.x * scale;
			it.node.y = oy + it.y * scale;
			it.node.r = it.r * scale;
			it.node.tx = ox + it.label.x * scale;
			it.node.ty = oy + it.label.y * scale;
		}

		this.#float(platelets, items, canvas, small, microFont(width, 1) / scale);
		for (const job of platelets) {
			job.x = ox + job.x * scale;
			job.y = oy + job.y * scale;
			job.r = max(6, PLATELET_R * scale);
		}
	}

	#settlePods(node, groupByNamespace, isRewind) {
		const { pods } = node;
		const grouped = groupByNamespace && pods.length > 2;
		const spots = new Map(pods.map((p) => [p, this.#spots.get(`${node.id}|${p.id}`)]));
		pairUp(pods, spots, isRewind);
		sizePods(pods, grouped);

		const settled = this.#bringBack(node, spots);
		if (settled.length === 0) {
			settled.push(...pods.filter((p) => !p.mother));
			if (grouped) scatterByNamespace(settled);
			else scatter(settled, node.slot);
			if (settled.length === pods.length) return this.#remember(node);
		}
		const newcomers = pods.filter((p) => !settled.includes(p));
		for (const p of [...newcomers.filter((p) => !p.mother), ...newcomers.filter((p) => p.mother)]) {
			[p.x, p.y] = p.mother ? spotBeside(p.mother, p, settled) : this.#inherit(node, p, settled) || roomiestSpot(p, settled);
			settled.push(p);
		}
		separate(pods);
		this.#remember(node);
	}

	// Puts pods back where they were. Once the old pod of a rollout is gone, the new one moves to its place.
	// Playback can bring back a pod whose place another one has now. The one that was there last keeps it.
	#bringBack(node, spots) {
		const present = new Set(node.pods.map((p) => p.id));
		const known = node.pods.filter((p) => spots.get(p));
		known.sort((a, b) => spots.get(b).look - spots.get(a).look || !!a.mother - !!b.mother);
		const settled = [];
		for (const p of known) {
			const { motherId } = spots.get(p);
			const old = motherId && !present.has(motherId) && this.#spots.get(`${node.id}|${motherId}`);
			const { x, y } = old || spots.get(p);
			if ((p.mother && !settled.includes(p.mother)) || !isFree(x, y, settled)) continue;
			[p.x, p.y] = [x, y];
			if (old) old.isTaken = true;
			settled.push(p);
		}
		return settled;
	}

	// Finds the place of a pod that left and did the same work, so a workload stays where the reader knows it.
	#inherit(node, p, settled) {
		const owner = ownerOf(p);
		if (!owner) return null;
		const present = new Set(node.pods.map((other) => other.id));
		const left = [...this.#spots.values()].filter((s) => s.nodeId === node.id && s.owner === owner && !s.isTaken && !present.has(s.id) && isFree(s.x, s.y, settled));
		const old = left.findLast((s) => s.name === p.name) || left.at(-1);
		if (!old) return null;
		old.isTaken = true;
		return [old.x, old.y];
	}

	#remember(node) {
		for (const p of node.pods) {
			const key = `${node.id}|${p.id}`;
			this.#spots.delete(key); // The latest ones come last.
			this.#spots.set(key, { id: p.id, nodeId: node.id, name: p.name, owner: ownerOf(p), x: p.x, y: p.y, motherId: p.mother?.id, look: this.#look });
		}
	}

	// Lets each scheduled job float outside the cells, as close to the bottom of the field as there is room.
	// The ones that already have a place come first, so a new job pushes none of them away.
	#float(platelets, items, canvas, small, font) {
		const floats = this.#floatsFor(canvas, small);
		const taken = new Map(); // boxes by job
		const sizeOf = (job, hasLabel) => {
			if (!hasLabel) return { w: PLATELET_R * 2, h: PLATELET_R * 2 };
			const letters = max(min(job.name.length, PLATELET_NAME), PLATELET_NOTE);
			return { w: letters * MONO_WIDTH * font, h: PLATELET_R * 2 + 6 + 2.4 * font };
		};
		const boxAt = ([x, y], { w, h }) => ({ x, y: y + h / 2 - PLATELET_R, w, h });
		const isOpen = (box) => staysInside(box, canvas) && items.every((it) => isClear(it, box));
		const isTaken = (box, job) => {
			for (const [other, b] of taken) {
				if (other !== job && overlap(b, box, 8, 6) > 0) return true;
			}
			return false;
		};
		const put = (job, spot, hasLabel) => {
			floats.set(job.id, { spot, hasLabel });
			taken.set(job, boxAt(spot, sizeOf(job, hasLabel)));
			Object.assign(job, { x: spot[0], y: spot[1], hasLabel });
		};
		const fits = (job, spot, hasLabel) => {
			const box = boxAt(spot, sizeOf(job, hasLabel));
			return isOpen(box) && !isTaken(box, job);
		};

		const newcomers = [];
		for (const job of platelets) {
			const known = floats.get(job.id);
			if (known && fits(job, known.spot, known.hasLabel)) put(job, known.spot, known.hasLabel);
			else newcomers.push(job);
		}
		for (const job of taken.keys()) {
			const spot = [job.x, job.y];
			if (!job.hasLabel && fits(job, spot, true)) put(job, spot, true);
		}
		if (newcomers.length === 0) return;

		const places = placesFromTheBottom(canvas);
		const open = new Map(); // by the width of the box, the best place last
		const find = (job, hasLabel) => {
			const size = sizeOf(job, hasLabel);
			if (!open.has(size.w)) open.set(size.w, places.filter((spot) => isOpen(boxAt(spot, size))).reverse());
			const left = open.get(size.w);
			// A place that is taken stays taken, so no later job has to look at it again.
			while (left.length > 0 && isTaken(boxAt(left.at(-1), size))) left.pop();
			return left.at(-1);
		};
		const bottom = [(canvas.left + canvas.right) / 2, canvas.bottom - PLATELET_R];
		for (const job of newcomers.sort((a, b) => !!b.failing - !!a.failing)) {
			const labeled = find(job, true);
			put(job, labeled || find(job, false) || bottom, !!labeled);
		}
	}

	// Opening the details makes the field smaller, and closing them must bring the old arrangement back.
	// A new size starts from the latest arrangement, and only jobs without a visible name look for a better place.
	#floatsFor(canvas, small) {
		const key = [small, Math.round(canvas.right), Math.round(canvas.bottom)].join("|");
		const latest = [...this.#floats].findLast(([other]) => other.startsWith(`${small}|`))?.[1] || new Map();
		const floats = this.#floats.get(key) || new Map([...latest].filter(([, place]) => place.hasLabel));
		this.#floats.delete(key);
		this.#floats.set(key, floats);
		if (this.#floats.size > KEPT_ARRANGEMENTS) this.#floats.delete(this.#floats.keys().next().value);
		return floats;
	}

	// Pods that left keep their spot for a while, because playback can bring them back.
	#forget(nodes) {
		const pods = nodes.reduce((sum, n) => sum + n.pods.length, 0);
		for (const key of this.#spots.keys()) {
			if (this.#spots.size <= pods * 4 + 2000) break;
			this.#spots.delete(key);
		}
	}

	#pack(nodes, vw, vh, small) {
		if (this.#packedFor !== String(small)) {
			this.#packed.clear();
			this.#packedFor = String(small);
		}
		const before = this.#packed;
		const items = nodes.map((node) => {
			const old = before.get(node.id);
			const count = max(node.pods.length, 3);
			const sizeChanged = !old || count > old.count * 1.5 || count * 1.5 < old.count;
			return { ...old, node, count: sizeChanged ? count : old.count, sizeChanged };
		});
		if (items.length !== before.size || items.some((it) => it.sizeChanged)) {
			relax(items, vw, vh, small);
			before.clear();
			for (const it of items) before.set(it.node.id, it);
		}
		return fitToField(items, vw, vh, small);
	}
}

// Pack any number of membranes around the first one and preserve dark channels between them.
// Membranes that already have a position start from it, so they barely move.
function relax(items, vw, vh, small) {
	const cx = vw * (small ? 0.5 : 0.485);
	const cy = vh * 0.5;
	const aspectX = small ? 1.0 : 1.85;
	const maxWeight = max(...items.map((it) => sqrt(it.count)));
	const golden = 2.399963229728653;
	items.forEach((it, i) => {
		it.r = 26 + (sqrt(it.count) / maxWeight) * 58;
		if (it.x !== undefined) return;
		const angle = i * golden + 0.55;
		const dist = i === 0 ? 0 : items[0].r + it.r + 22 + sqrt(i) * 28;
		it.x = cx + cos(angle) * dist * (aspectX * 0.62);
		it.y = cy + sin(angle) * dist * 0.72;
	});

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
}

function fitToField(items, vw, vh, small) {
	const left = min(...items.map((it) => it.x - it.r));
	const right = max(...items.map((it) => it.x + it.r));
	const top = min(...items.map((it) => it.y - it.r));
	const bottom = max(...items.map((it) => it.y + it.r));
	const padX = small ? 30 : 48;
	const padY = 46;
	const fit = min((vw - padX * 2) / (right - left), (vh - padY * 2) / (bottom - top));
	return items.map((it) => ({
		node: it.node,
		x: vw / 2 + (it.x - (left + right) / 2) * fit,
		y: vh / 2 + (it.y - (top + bottom) / 2) * fit,
		r: it.r * fit,
	}));
}

function labelSize(node, font) {
	const text = node.trouble ? `${node.name} ${node.trouble}` : node.name;
	return { w: (text.length * MONO_WIDTH + 1.6) * font, h: 1.82 * font };
}

// The curated label positions suit a tall canvas. In a short one the labels grow into each other.
function labelsFit(items, canvas) {
	return items.every((it, i) => {
		const { label } = it;
		if (label.y < canvas.top + labelMargin(label.h)) return false;
		if (items.some((other) => other !== it && distanceToBox(other.x, other.y, label) < other.r)) return false;
		return items.slice(i + 1).every((other) => overlap(label, other.label) === 0);
	});
}

// The closest that the middle of a label comes to the top of the canvas.
const labelMargin = (labelHeight) => labelHeight * (0.5 + LABEL_TOP / 1.82);

function distanceToBox(x, y, box) {
	return hypot(max(0, Math.abs(x - box.x) - box.w / 2), max(0, Math.abs(y - box.y) - box.h / 2));
}

function overlap(a, b, gapX = 0, gapY = 0) {
	const x = (a.w + b.w) / 2 + gapX - Math.abs(a.x - b.x);
	const y = (a.h + b.h) / 2 + gapY - Math.abs(a.y - b.y);
	return x > 0 && y > 0 ? x * y : 0;
}

function staysInside(box, canvas) {
	return box.x - box.w / 2 >= canvas.left + 6 && box.x + box.w / 2 <= canvas.right - 6 && box.y - box.h / 2 >= canvas.top + 24 && box.y + box.h / 2 <= canvas.bottom - 4;
}

function isClear(item, box) {
	return distanceToBox(item.x, item.y, box) > item.r * 1.05 + 4 && overlap(box, item.label, 6, 4) === 0;
}

function placesFromTheBottom(canvas) {
	const places = [];
	for (let x = canvas.left + 12; x < canvas.right; x += 12) {
		for (let y = canvas.top + 12; y < canvas.bottom; y += 8) places.push([x, y]);
	}
	const middle = (canvas.left + canvas.right) / 2;
	const distance = ([x, y]) => hypot((x - middle) * 0.6, canvas.bottom - y);
	return places.sort((a, b) => distance(a) - distance(b));
}

const LABEL_ANGLES = [-PI / 2, PI / 2, -PI / 3, (-2 * PI) / 3, PI / 3, (2 * PI) / 3, 0, PI, -PI / 6, (-5 * PI) / 6, PI / 6, (5 * PI) / 6];

// The second round lets the first labels make room for the later ones.
function placeLabels(items, canvas) {
	for (const it of items) it.label = null;
	for (let round = 0; round < 2; round++) {
		for (const it of items) it.label = placeLabel(it, items, canvas);
	}
}

// Finds the emptiest place beside a membrane for its label.
function placeLabel(it, items, canvas) {
	const { w, h } = it.node.labelSize;
	let best = null;
	let bestScore = Infinity;
	for (const angle of LABEL_ANGLES) {
		const box = {
			x: max(canvas.left + w / 2 + 8, min(canvas.right - w / 2 - 8, it.x + cos(angle) * (it.r + 9 + w / 2))),
			y: max(canvas.top + labelMargin(h), min(canvas.bottom - h / 2 - 6, it.y + sin(angle) * (it.r + 9 + h / 2))),
			w,
			h,
		};
		let score = Math.abs(sin(angle)) < 0.3 ? 12 : 0;
		for (const other of items) {
			score += max(0, other.r + 3 - distanceToBox(other.x, other.y, box)) * 20;
			if (other !== it && other.label) score += overlap(box, other.label, 6, 4) * 3;
		}
		if (score < bestScore) {
			bestScore = score;
			best = box;
		}
	}
	return best;
}

// Pods that wait for a node gather in the emptiest part of the field, close to the real nodes.
// No real node moves to make room.
function roomiestCell(items, vw, vh) {
	let best = { x: vw / 2, y: vh / 2, r: 0 };
	let bestScore = -Infinity;
	for (let x = 30; x <= vw - 30; x += 10) {
		for (let y = 40; y <= vh - 40; y += 10) {
			let room = min(x, vw - x, y - 38, vh - y - 10, 70);
			for (const it of items) {
				room = min(room, hypot(x - it.x, y - it.y) - it.r, distanceToBox(x, y, it.label));
			}
			const score = room - hypot(x - vw / 2, 2 * y - vh) * 0.01;
			if (score > bestScore) {
				bestScore = score;
				best = { x, y, r: room };
			}
		}
	}
	return { ...best, r: max(18, best.r - 22) };
}

// Pairs each new pod with an old one of the same workload on this node, so a rollout looks like a cell
// that divides. Pods that were on the field together keep the partner they had, or none. Going back in
// time can still make them partners.
function pairUp(pods, spots, isRewind) {
	const old = pods.filter((p) => ownerOf(p) && (p.outdated || p.mode === 3));
	for (const p of pods) Object.assign(p, { mother: null, daughter: null });
	const pair = (mother, p) => {
		p.mother = mother;
		mother.daughter = p;
	};
	const wereTogether = (a, b) => !isRewind && spots.get(a) && spots.get(a).look === spots.get(b)?.look;
	const young = pods.filter((p) => !old.includes(p) && p.mode !== 4).sort((a, b) => bornAt(b) - bornAt(a));
	for (const p of young) {
		const mother = old.find((o) => o.id === spots.get(p)?.motherId);
		if (mother) pair(mother, p);
	}
	for (const p of young) {
		if (p.mother) continue;
		const mother = old.find((o) => !o.daughter && replaces(p, o) && !wereTogether(o, p));
		if (!mother) continue;
		pair(mother, p);
		// Playback went back to a moment before the new pod took over the place.
		if (!spots.get(mother)) spots.set(mother, spots.get(p));
		spots.delete(p);
	}
}

// While a new pod starts or fails, its old one waits. Once it is ready, the old one shuts down.
function replaces(p, old) {
	if (ownerOf(p) !== ownerOf(old) || bornAt(old) > bornAt(p)) return false;
	return p.mode === 1 || (old.outdated && (p.mode === 2 || old.mode === 3));
}

// More memory makes a larger disc, and a missing pod gets the size of a copy that runs. A pod that needs
// attention stands out from the others, but a new version that starts beside the old one is a normal rollout.
function sizePods(pods, grouped) {
	const used = pods.map((p) => p.memBytes).filter((v) => v > 0);
	const low = min(...used);
	const high = max(...used);
	const [base, spread, alert] = grouped ? [0.4, 0.34, 1.24] : [0.42, 0.37, 1.26];
	const shareOf = (p) => (p.memBytes != null && high > low ? (p.memBytes - low) / (high - low) : p.vr);
	const needsAttention = (p) => p.mode === 1 || p.mode === 2 || p.mode === 4;
	const hasOthers = !pods.every(needsAttention);
	for (const p of pods) {
		const share = shareOf((p.mode === 4 && pods.find((other) => other.mode === 0 && ownerOf(other) === ownerOf(p))) || p);
		const r = ((base + spread * share) / sqrt(max(pods.length, 3))) * (hasOthers && needsAttention(p) ? alert : 1);
		p.r = min(r, LARGEST_POD);
	}
	for (const p of pods) {
		if (p.mother && p.mode === 1) p.r = p.mother.r * 0.8;
	}
}

function scatter(pods, slot) {
	const m = pods.length;
	pods.forEach((p, i) => {
		const angle = 2.399963 * i + 1.7 * slot;
		const dist = i === 0 ? 0.115 : sqrt((i + 0.2) / m) * 0.81;
		p.x = dist * cos(angle);
		p.y = dist * sin(angle);
	});
	for (let iter = 0; iter < 64; iter++) pushApart(pods, 0.42, 0.897, () => 0.09);
}

// Gives each namespace a sector as wide as its share of the pods, so its pods settle side by side.
function scatterByNamespace(pods) {
	const m = pods.length;
	const groups = new Map();
	for (const p of pods) {
		if (!groups.has(p.ns)) groups.set(p.ns, []);
		groups.get(p.ns).push(p);
	}
	const ordered = [...groups.entries()].sort((a, b) => b[1].length - a[1].length || a[0].localeCompare(b[0]));

	let cursor = -PI * 0.65;
	const targets = new Map();
	for (const [, list] of ordered) {
		const span = (list.length / m) * TAU;
		const mid = cursor + span * 0.5;
		list.forEach((p, i) => {
			const angle = list.length === 1 ? mid : cursor + ((i + 0.5) / list.length) * span;
			const dist = p.hasLoadBalancer ? 0.62 : 0.28 + (i % 3) * 0.17 + (list.length === 1 ? 0.16 : 0);
			p.x = dist * cos(angle);
			p.y = dist * sin(angle);
			targets.set(p, [cos(mid) * 0.46, sin(mid) * 0.46]);
		});
		cursor += span;
	}

	for (let iter = 0; iter < 80; iter++) {
		const pull = iter < 35 ? 0.015 * (1 - iter / 35) : 0;
		for (const p of pods) {
			const [tx, ty] = targets.get(p);
			p.x += (tx - p.x) * pull;
			p.y += (ty - p.y) * pull;
		}
		pushApart(pods, 0.45, 0.86, (a, b) => (a.ns === b.ns ? 0.11 : 0.16));
	}
}

const isFree = (x, y, settled) => settled.every((p) => hypot(p.x - x, p.y - y) > p.r);

const isPair = (a, b) => a.mother === b || b.mother === a;

// Pushes neighbors apart and holds the two cells of a rollout together.
function separate(pods) {
	const gap = (a, b) => (isPair(a, b) ? (PAIR_DISTANCE - 1) * (a.r + b.r) : 0.03);
	for (let iter = 0; iter < 60; iter++) pushApart(pods, 0.45, 0.88, gap);
}

function pushApart(pods, strength, rim, gap) {
	for (let i = 0; i < pods.length; i++) {
		const a = pods[i];
		for (let j = i + 1; j < pods.length; j++) {
			const b = pods[j];
			const dx = a.x - b.x;
			const dy = a.y - b.y;
			const d = hypot(dx, dy) || 0.01;
			const over = a.r + b.r + gap(a, b) - d;
			if (over <= 0 && !isPair(a, b)) continue;
			const f = (over * strength) / d;
			a.x += dx * f;
			a.y += dy * f;
			b.x -= dx * f;
			b.y -= dy * f;
		}
		const lim = rim - a.r;
		const d = hypot(a.x, a.y);
		if (d > lim && d > 0) {
			a.x *= lim / d;
			a.y *= lim / d;
		}
	}
}

// Finds the side of the old cell with the most room for the new one.
function spotBeside(mother, p, settled) {
	const reach = (mother.r + p.r) * PAIR_DISTANCE;
	let best = null;
	let bestClear = -Infinity;
	for (let i = 0; i < 24; i++) {
		const x = mother.x + reach * cos((i / 24) * TAU);
		const y = mother.y + reach * sin((i / 24) * TAU);
		let clear = 0.88 - p.r - hypot(x, y);
		for (const q of settled) {
			if (q !== mother) clear = min(clear, hypot(q.x - x, q.y - y) - q.r - p.r);
		}
		if (clear > bestClear) {
			bestClear = clear;
			best = [x, y];
		}
	}
	return best;
}

// Picks a free spot for a new pod and leans toward the pods of its own namespace.
function roomiestSpot(pod, settled) {
	const kin = settled.filter((p) => p.ns === pod.ns);
	const kx = kin.reduce((sum, p) => sum + p.x, 0) / (kin.length || 1);
	const ky = kin.reduce((sum, p) => sum + p.y, 0) / (kin.length || 1);
	let best = [0, 0];
	let bestScore = -Infinity;
	for (let i = 0; i < 600; i++) {
		const angle = i * 2.399963;
		const dist = sqrt(i / 600) * (0.86 - pod.r);
		const x = dist * cos(angle);
		const y = dist * sin(angle);
		let clear = 0.08;
		for (const p of settled) clear = min(clear, hypot(p.x - x, p.y - y) - p.r - pod.r);
		const score = clear - (kin.length > 0 ? 0.06 * hypot(x - kx, y - ky) : 0);
		if (score > bestScore) {
			bestScore = score;
			best = [x, y];
		}
	}
	return best;
}
