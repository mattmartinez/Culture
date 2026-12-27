import { formatAge, formatClock } from "./format.js";

const MISSED_UPDATES = 2;
const GRACE_MS = 1500;
const DROPPED_MS = 2500;
const RETRY_MS = 5000;

// Tells whether the picture still shows the cluster as it is now, and what to say when it does not.
export function describeLink({ now, receivedAt, dataAt, refreshMs, droppedAt, problem }) {
	const reason = problem
		? `Can't read the cluster. ${problem.replace(/[.\s]*$/, ".")}`
		: droppedAt && now - droppedAt > DROPPED_MS
			? "Lost contact with Culture."
			: "";
	if (!receivedAt) {
		return { state: "connecting", label: "Connecting", note: reason };
	}
	const age = now - receivedAt;
	if (!reason && age <= refreshMs * MISSED_UPDATES + GRACE_MS) {
		return { state: "live", label: "Live", note: "" };
	}
	const behind = formatAge(age / 1000);
	return {
		state: "stale",
		label: `${behind} old`,
		note: `${reason || `No update for ${behind}.`} This is the cluster at ${formatClock(dataAt)}.`,
	};
}

// Follows one cluster over Server-Sent Events and keeps track of how fresh its data is.
export class Link {
	#source = null;
	#retry = 0;

	constructor({ onSnapshot, onChange }) {
		this.onSnapshot = onSnapshot;
		this.onChange = onChange;
		this.refreshMs = 5000;
		this.#reset();
	}

	open(url) {
		this.close();
		this.#reset();
		this.#connect(url);
	}

	close() {
		clearTimeout(this.#retry);
		this.#source?.close();
		this.#source = null;
	}

	describe(now = Date.now()) {
		return describeLink({ ...this.seen, now, refreshMs: this.refreshMs });
	}

	#reset() {
		this.seen = { receivedAt: 0, dataAt: 0, droppedAt: 0, problem: "" };
	}

	#connect(url) {
		const source = new EventSource(url);
		this.#source = source;
		source.addEventListener("snapshot", (ev) => {
			const snap = JSON.parse(ev.data);
			const dataAt = Date.parse(snap.updatedAt);
			// While a cluster does not answer, every problem comes with the last snapshot again.
			if (this.seen.receivedAt && this.seen.dataAt === dataAt) return;
			this.seen = { receivedAt: Date.now(), dataAt, droppedAt: 0, problem: "" };
			this.onSnapshot(snap);
			this.onChange();
		});
		source.addEventListener("problem", (ev) => {
			const { error, ageSec } = JSON.parse(ev.data);
			this.seen.problem = error;
			if (ageSec != null && this.seen.receivedAt) {
				this.seen.receivedAt = Date.now() - ageSec * 1000;
			}
			this.seen.droppedAt = 0;
			this.onChange();
		});
		source.addEventListener("open", () => {
			this.seen.droppedAt = 0;
			this.onChange();
		});
		source.addEventListener("error", () => {
			this.seen.droppedAt ||= Date.now();
			this.onChange();
			// The browser reconnects a dropped stream, but it gives up on a refused one.
			if (source.readyState === EventSource.CLOSED) {
				this.#retry = setTimeout(() => this.#connect(url), RETRY_MS);
			}
		});
	}
}
