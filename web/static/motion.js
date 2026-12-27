const { exp } = Math;

const SETTLE_RATE = 3.4; // A cell covers most of the way to its place within a second.
const GROWTH_RATE = 1.7;
const FAINTEST = 0.02;

// A pod that shuts down fades, but it stays visible until it is gone.
export const restingAlpha = (p) => (p.mode === 3 ? 0.3 : 1);

// Moves every cell from where the last snapshot left it to where the new one puts it, so a rollout
// reads as growth and not as a jump. Each pod gets its drawn state in pod.now, relative to its node.
export class Motion {
	#cells = new Map(); // pods by ID
	#ghosts = []; // pods that left and still fade

	// Takes over a new snapshot. Without motion, every cell appears in its place at once.
	follow(nodes, { isJump }) {
		const cells = new Map();
		const nodesById = new Map(nodes.map((n) => [n.id, n]));
		for (const node of nodes) {
			for (const p of node.pods) {
				const before = this.#cells.get(p.id);
				if (isJump) p.now = atRest(p);
				else p.now = before?.node.id === node.id ? before.now : newborn(p, this.#cells.get(p.mother?.id)?.now);
				cells.set(p.id, p);
			}
		}
		const left = [...this.#ghosts, ...this.#cells.values()].filter((p) => !cells.has(p.id) && nodesById.has(p.node.id));
		this.#ghosts = isJump ? [] : left;
		for (const p of this.#ghosts) p.node = nodesById.get(p.node.id);
		this.#cells = cells;
		this.#showGhosts(nodes);
	}

	step(nodes, seconds) {
		const move = 1 - exp(-seconds * SETTLE_RATE);
		const grow = 1 - exp(-seconds * GROWTH_RATE);
		for (const p of this.#cells.values()) {
			const { now } = p;
			now.x += (p.x - now.x) * move;
			now.y += (p.y - now.y) * move;
			now.r += (p.r - now.r) * grow;
			now.alpha += (restingAlpha(p) - now.alpha) * grow;
		}
		if (this.#ghosts.length === 0) return;
		for (const p of this.#ghosts) p.now.alpha -= p.now.alpha * grow;
		this.#ghosts = this.#ghosts.filter((p) => p.now.alpha > FAINTEST);
		this.#showGhosts(nodes);
	}

	#showGhosts(nodes) {
		for (const node of nodes) node.ghosts = this.#ghosts.filter((p) => p.node === node);
	}
}

const atRest = (p) => ({ x: p.x, y: p.y, r: p.r, alpha: restingAlpha(p) });

// A new version buds from the middle of the old cell. Any other new pod grows in its own place.
const newborn = (p, old) => ({ x: old?.x ?? p.x, y: old?.y ?? p.y, r: p.r * 0.2, alpha: restingAlpha(p) });
