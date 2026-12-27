import { formatAge, formatShortClock } from "./format.js";

const MINUTE_MS = 60_000;
const HOUR_MS = 3_600_000;
const LIVE_GAP_MS = 2 * MINUTE_MS;
const AWAY_MIN_MS = 30 * MINUTE_MS;
const DEFAULT_WINDOW_MS = 12 * HOUR_MS;
const MIN_SUMMARY_MS = 15 * MINUTE_MS;

export const WINDOWS = [
	{ label: "1h", ms: HOUR_MS },
	{ label: "6h", ms: 6 * HOUR_MS },
	{ label: "24h", ms: 24 * HOUR_MS },
	{ label: "All", ms: 0 },
];

export const SPEEDS = [10, 60, 300];

const PRIORITY = { contact: 5, node: 4, failure: 3, restart: 2, rollout: 1, other: 0 };

// Parses /api/timeline JSON into epoch milliseconds and extends the newest span to liveNowMs when live.
export function parseTimeline(raw, liveNowMs = 0) {
	const spans = (raw?.spans || [])
		.map((s) => ({ fromMs: Date.parse(s.from), toMs: Date.parse(s.to) }))
		.filter((s) => Number.isFinite(s.fromMs) && Number.isFinite(s.toMs))
		.sort((a, b) => a.fromMs - b.fromMs);
	if (spans.length > 0 && liveNowMs > spans.at(-1).toMs && liveNowMs - spans.at(-1).toMs <= LIVE_GAP_MS) {
		spans.at(-1).toMs = liveNowMs;
	}
	// The recording first shows an event at seenMs. It keeps finer times than a browser, so the full
	// millisecond after its own time is the first one that is late enough.
	const marks = (raw?.marks || [])
		.map((m) => ({ ...m, atMs: Date.parse(m.at), seenMs: Date.parse(m.seenAt || m.at) + 1 }))
		.filter((m) => Number.isFinite(m.atMs))
		.sort((a, b) => a.atMs - b.atMs);
	const earliest = spans[0]?.fromMs || 0;
	const latest = Math.max(spans.at(-1)?.toMs || 0, ...marks.map((m) => m.seenMs));
	return { spans, marks, earliest, latest };
}

// Returns the range choices that fit a recording of totalMs. Short recordings need none.
export function availableWindows(totalMs) {
	if (totalMs <= HOUR_MS) return [];
	return WINDOWS.filter((w) => w.ms === 0 || w.ms < totalMs);
}

// Computes the visible [start, end] window and places every span and mark as a fraction in [0, 1].
export function timelineWindow(timeline, { rangeMs = null, focusMs = null } = {}) {
	if (!timeline || !timeline.spans.length) return null;
	const totalStart = timeline.earliest;
	const totalEnd = timeline.latest;
	const rawSpan = Math.max(0, totalEnd - totalStart);
	const totalMs = Math.max(MINUTE_MS, rawSpan);

	let spanMs;
	if (rangeMs === 0) spanMs = totalMs;
	else if (rangeMs > 0) spanMs = Math.min(rangeMs, totalMs);
	else spanMs = Math.min(DEFAULT_WINDOW_MS, totalMs);
	spanMs = Math.max(MINUTE_MS, spanMs);

	let end = totalEnd;
	let start = end - spanMs;
	if (focusMs != null && rawSpan > spanMs) {
		if (focusMs < start) {
			start = Math.max(totalStart, focusMs - spanMs * 0.25);
			end = Math.min(totalEnd, start + spanMs);
			start = end - spanMs;
		} else if (focusMs > end) {
			end = Math.min(totalEnd, focusMs + spanMs * 0.25);
			start = Math.max(totalStart, end - spanMs);
		}
	}

	const toFrac = (ms) => Math.max(0, Math.min(1, (ms - start) / (end - start)));
	const spans = [];
	for (const s of timeline.spans) {
		if (s.toMs < start || s.fromMs > end) continue;
		const from = Math.max(s.fromMs, start);
		const to = Math.min(s.toMs, end);
		const left = toFrac(from);
		const right = toFrac(to);
		spans.push({ fromMs: from, toMs: to, left, width: Math.max(0.002, right - left) });
	}
	const marks = timeline.marks
		.filter((m) => m.atMs >= start && m.atMs <= end)
		.map((m) => ({ ...m, x: toFrac(m.atMs) }));

	return { start, end, totalStart, totalEnd, totalMs: rawSpan, spans, marks };
}

export function timeAtFraction(win, frac) {
	const f = Math.max(0, Math.min(1, frac));
	return Math.round(win.start + f * (win.end - win.start));
}

export function fractionAtTime(win, ms) {
	if (!win || win.end <= win.start) return 1;
	return Math.max(0, Math.min(1, (ms - win.start) / (win.end - win.start)));
}

// Groups nearby marks into single clickable ticks so bursts like a node reboot stay legible.
export function clusterMarks(marks, minGap = 0.008) {
	const clusters = [];
	for (const mark of marks) {
		const prev = clusters.at(-1);
		if (prev && mark.x - prev.anchorX <= minGap) {
			prev.marks.push(mark);
			continue;
		}
		clusters.push({ anchorX: mark.x, marks: [mark] });
	}
	return clusters.map(({ marks: group }) => {
		let top = group[0];
		for (const m of group) {
			if ((PRIORITY[m.kind] || 0) > (PRIORITY[top.kind] || 0)) top = m;
		}
		return {
			x: top.x,
			atMs: top.atMs,
			seenMs: top.seenMs,
			kind: top.kind,
			id: top.id || "",
			marks: group,
			label: clusterLabel(group, top),
		};
	});
}

function clusterLabel(group, top) {
	if (group.length === 1) return top.text;
	if (group.every((m) => m.kind === "restart")) {
		const pods = new Set(group.map((m) => m.id || m.name).filter(Boolean));
		const n = pods.size || group.length;
		return `${n} ${n === 1 ? "pod" : "pods"} restarted`;
	}
	return `${top.text} (+${group.length - 1} more)`;
}

// Finds the previous (-1) or next (+1) notable mark relative to currentMs.
export function stepMark(marks, currentMs, direction) {
	const tolerance = 1000;
	if (direction < 0) {
		for (let i = marks.length - 1; i >= 0; i--) {
			if (marks[i].atMs < currentMs - tolerance) return marks[i];
		}
		return null;
	}
	for (const m of marks) {
		if (m.atMs > currentMs + tolerance) return m;
	}
	return null;
}

// Advances playback by deltaMs, skipping empty gaps where nothing was recorded. Returns null at the live edge.
export function nextPlaybackTime(spans, currentMs, deltaMs) {
	if (!spans.length) return null;
	const lastEnd = spans.at(-1).toMs;
	const target = currentMs + deltaMs;
	if (target >= lastEnd) return null;
	for (const s of spans) {
		if (target < s.fromMs) return s.fromMs;
		if (target <= s.toMs) return target;
	}
	return null;
}

// Reports whether atMs falls outside every recorded span.
export function isInGap(spans, atMs) {
	if (!spans.length) return true;
	return !spans.some((s) => atMs >= s.fromMs && atMs <= s.toMs);
}

// Produces a one-line summary of the recorded period or the time while the reader was away.
export function summarizePeriod(timeline, { sinceMs = 0, nowMs = Date.now(), formatTime = formatShortClock } = {}) {
	if (!timeline || !timeline.spans.length) return null;
	const recordedMs = Math.max(0, timeline.latest - timeline.earliest);
	const away = sinceMs > 0 && nowMs - sinceMs >= AWAY_MIN_MS && sinceMs < timeline.latest;

	let fromMs;
	let prefix;
	if (away) {
		fromMs = Math.max(timeline.earliest, sinceMs);
		prefix = `Since ${formatTime(fromMs, nowMs)}`;
	} else if (recordedMs >= MIN_SUMMARY_MS || timeline.marks.length > 0) {
		fromMs = Math.max(timeline.earliest, nowMs - DEFAULT_WINDOW_MS);
		const covered = Math.max(MINUTE_MS, Math.min(nowMs, timeline.latest) - fromMs);
		prefix = `Last ${formatAge(covered / 1000)}`;
	} else {
		return { text: "Recording · quiet so far", mark: null, notable: false };
	}

	const marks = timeline.marks.filter((m) => m.atMs >= fromMs && m.atMs <= nowMs);
	const byKind = { contact: [], node: [], failure: [], restart: [], rollout: [], other: [] };
	for (const m of marks) {
		(byKind[m.kind] || byKind.other).push(m);
	}

	const parts = [];
	if (byKind.contact.length) parts.push(plural(byKind.contact.length, "outage"));
	if (byKind.node.length) parts.push(withNames(plural(byKind.node.length, "node warning"), byKind.node, "nodes"));
	if (byKind.failure.length) parts.push(withNames(plural(byKind.failure.length, "failure"), byKind.failure, "workloads"));
	if (byKind.restart.length) parts.push(summarizeRestarts(byKind.restart));
	if (byKind.rollout.length) parts.push(withNames(plural(byKind.rollout.length, "rollout"), byKind.rollout, "workloads"));

	if (parts.length === 0 && byKind.other.length > 0) {
		parts.push(plural(byKind.other.length, "change"));
	}
	const gaps = countGaps(timeline.spans, fromMs);
	if (gaps > 0) parts.push(plural(gaps, "recording gap"));

	const notable = parts.length > 0;
	const summary = notable ? parts.join(", ") : "quiet";
	const jumpMark = pickJumpMark(marks);
	return { text: `${prefix} · ${summary}`, mark: jumpMark, notable };
}

function summarizeRestarts(restarts) {
	let total = 0;
	for (const m of restarts) {
		const match = /restarted (\d+) times/.exec(m.text || "");
		total += match ? Number(match[1]) : 1;
	}
	return withNames(plural(total, "restart"), restarts, "pods");
}

function withNames(base, marks, unit) {
	const names = [...new Set(marks.map((m) => m.name).filter(Boolean))];
	if (names.length === 0) return base;
	if (names.length <= 2) return `${base} (${names.join(", ")})`;
	return `${base} across ${names.length} ${unit}`;
}

function plural(n, word) {
	return `${n} ${n === 1 ? word : `${word}s`}`;
}

function countGaps(spans, fromMs) {
	return spans.slice(1).filter((s) => s.fromMs > fromMs).length;
}

function pickJumpMark(marks) {
	if (!marks.length) return null;
	let best = marks[0];
	for (const m of marks) {
		if ((PRIORITY[m.kind] || 0) > (PRIORITY[best.kind] || 0)) best = m;
	}
	return best;
}
