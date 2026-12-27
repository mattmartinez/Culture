import { firstContainer, healthyRunFor, podsThatStoppedToo, runsOf } from "./runs.js";

const KEPT_ENTRIES = 24;

// Reads container logs on request, compares them with healthy runs, and remembers the answers.
export class LogReader {
	#entries = new Map();
	#picked = {};

	// read(pod, container, {isEarlier, fromStart}) resolves to {lines, cut}.
	constructor({ read, onChange }) {
		this.read = read;
		this.onChange = onChange;
	}

	// Picks a container, a run by its start time, or the comparison.
	pick(change) {
		Object.assign(this.#picked, change);
	}

	// Goes back to the container and run that matter most, which is what another pod starts with.
	reset() {
		this.#picked = {};
	}

	view(pod, pods) {
		const container = pod.containers.find((c) => c.name === this.#picked.container) || firstContainer(pod);
		if (!container) return null;
		const runs = runsOf(container);
		const run = runs.find((r) => r.startedAt === this.#picked.startedAt) || runs[0] || null;
		const healthy = run && healthyRunFor(pod, container, run, pods);
		const isComparing = Boolean(this.#picked.isComparing && healthy && !healthy.missing);
		const key = entryKey(pod, container, run, isComparing);
		return {
			pod,
			container,
			runs,
			run,
			healthy,
			isComparing,
			key,
			stoppedToo: run ? podsThatStoppedToo(pod, run, pods) : 0,
			entry: this.#entries.get(key) || null,
		};
	}

	async load(view) {
		if (!view?.run) return;
		this.#keep(view.key, { isLoading: true });
		try {
			this.#keep(view.key, view.isComparing ? await this.#compare(view) : await this.read(view.pod, view.container, { isEarlier: view.run.isEarlier }));
		} catch (err) {
			this.#keep(view.key, { error: err.message });
		}
	}

	async #compare({ pod, container, run, healthy }) {
		const [suspect, end] = await Promise.all([
			this.read(pod, container, { isEarlier: run.isEarlier }),
			this.read(healthy.pod, container, { isEarlier: healthy.isEarlier }),
		]);
		this.#keep(entryKey(pod, container, run, false), suspect);
		const parts = [end.lines];
		if (end.cut) parts.push((await this.read(healthy.pod, container, { isEarlier: healthy.isEarlier, fromStart: true })).lines);
		const found = await compareInWorker({ suspect: suspect.lines, healthyRuns: parts });
		return { ...found, words: healthy.words, readLines: suspect.lines.length, healthyLines: parts.flat().length };
	}

	#keep(key, entry) {
		this.#entries.delete(key);
		this.#entries.set(key, entry);
		if (this.#entries.size > KEPT_ENTRIES) this.#entries.delete(this.#entries.keys().next().value);
		this.onChange();
	}
}

function entryKey(pod, container, run, isComparing) {
	return [pod.id, container.name, run?.startedAt, isComparing].join("|");
}

function compareInWorker(message) {
	return new Promise((resolve, reject) => {
		const worker = new Worker("/compare-worker.js", { type: "module" });
		const settle = (error, result) => {
			worker.terminate();
			if (error) reject(new Error(error));
			else resolve(result);
		};
		worker.onmessage = ({ data }) => settle(data.error, data.result);
		worker.onerror = (e) => settle(`Can't compare the logs. ${e.message || "The browser did not start the comparison."}`);
		worker.postMessage(message);
	});
}
