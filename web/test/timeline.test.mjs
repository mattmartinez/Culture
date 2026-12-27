import assert from "node:assert/strict";
import { test } from "node:test";
import {
	availableWindows,
	clusterMarks,
	fractionAtTime,
	isInGap,
	nextPlaybackTime,
	parseTimeline,
	stepMark,
	summarizePeriod,
	timeAtFraction,
	timelineWindow,
} from "../static/timeline.js";

const T0 = Date.parse("2026-12-24T00:00:00Z");
const min = (n) => T0 + n * 60_000;
const iso = (ms) => new Date(ms).toISOString();

function span(fromMin, toMin) {
	return { from: iso(min(fromMin)), to: iso(min(toMin)) };
}

function mark(atMin, kind, name, text, id = name) {
	return { at: iso(min(atMin)), kind, id, name, text };
}

test("parseTimeline sorts spans and extends the live edge across a quiet minute", () => {
	const raw = {
		spans: [span(60, 90), span(0, 30)],
		marks: [mark(80, "restart", "billing", "billing restarted"), mark(10, "rollout", "catalog", "catalog got a new version")],
	};
	const tl = parseTimeline(raw, min(91));
	assert.deepEqual(
		tl.spans.map((s) => [s.fromMs, s.toMs]),
		[
			[min(0), min(30)],
			[min(60), min(91)],
		],
	);
	assert.equal(tl.marks[0].name, "catalog");
	assert.equal(tl.earliest, min(0));
	assert.equal(tl.latest, min(91));

	// A long gap is not bridged.
	const afterGap = parseTimeline({ spans: [span(0, 30)], marks: [] }, min(40));
	assert.equal(afterGap.spans[0].toMs, min(30));
});

test("a mark knows when the recording first shows it, to the full millisecond after", () => {
	const rollout = { ...mark(0, "rollout", "web", "web got a new version"), at: "2026-12-24T00:12:58Z", seenAt: "2026-12-24T00:12:59.183456789Z" };
	const restart = { ...mark(0, "restart", "billing", "billing restarted"), at: "2026-12-24T00:05:00.564005643Z" };
	const tl = parseTimeline({ spans: [{ from: iso(min(0)), to: rollout.seenAt }], marks: [rollout, restart] });
	const seen = [Date.parse("2026-12-24T00:05:00.565Z"), Date.parse("2026-12-24T00:12:59.184Z")];
	assert.deepEqual(
		tl.marks.map((m) => m.seenMs),
		seen,
	);
	assert.deepEqual(
		clusterMarks(timelineWindow(tl).marks).map((c) => c.seenMs),
		seen,
	);
	assert.equal(tl.latest, seen[1]);
});

test("availableWindows hides range pills for short recordings and offers useful steps for long ones", () => {
	assert.deepEqual(availableWindows(30 * 60_000), []);
	assert.deepEqual(
		availableWindows(8 * 3_600_000).map((w) => w.label),
		["1h", "6h", "All"],
	);
	assert.deepEqual(
		availableWindows(48 * 3_600_000).map((w) => w.label),
		["1h", "6h", "24h", "All"],
	);
});

test("timelineWindow defaults to 12 hours and shifts to include an earlier focus moment", () => {
	const tl = parseTimeline({ spans: [span(0, 24 * 60)], marks: [mark(120, "failure", "shop", "shop is failing"), mark(23 * 60, "rollout", "catalog", "catalog got a new version")] });
	const win = timelineWindow(tl);
	assert.equal(win.start, min(12 * 60));
	assert.equal(win.end, min(24 * 60));
	assert.equal(win.marks.length, 1);
	assert.equal(win.marks[0].name, "catalog");

	const shifted = timelineWindow(tl, { rangeMs: 6 * 3_600_000, focusMs: min(120) });
	assert.ok(shifted.start <= min(120) && shifted.end >= min(120));
	assert.equal(shifted.end - shifted.start, 6 * 3_600_000);
	assert.equal(timeAtFraction(shifted, fractionAtTime(shifted, min(120))), min(120));
});

test("clusterMarks merges simultaneous node-reboot restarts into one readable tick", () => {
	const tl = parseTimeline({
		spans: [span(0, 60)],
		marks: [
			mark(20, "restart", "billing", "billing restarted, Unknown", "p1"),
			mark(20, "restart", "catalog", "catalog restarted, Unknown", "p2"),
			mark(20, "restart", "worker", "worker restarted, Unknown", "p3"),
			mark(45, "other", "shop", "shop appeared", "p4"),
			mark(45, "failure", "shop", "shop is failing, OOMKilled", "p4"),
		],
	});
	const win = timelineWindow(tl);
	const clusters = clusterMarks(win.marks, 0.01);
	assert.equal(clusters.length, 2);
	assert.equal(clusters[0].kind, "restart");
	assert.equal(clusters[0].label, "3 pods restarted");
	assert.equal(clusters[1].kind, "failure");
	assert.equal(clusters[1].label, "shop is failing, OOMKilled (+1 more)");
});

test("stepMark moves cleanly between marks and returns null past the last mark", () => {
	const tl = parseTimeline({ spans: [span(0, 60)], marks: [mark(10, "rollout", "a", "a"), mark(30, "failure", "b", "b")] });
	assert.equal(stepMark(tl.marks, min(60), -1).name, "b");
	assert.equal(stepMark(tl.marks, min(30), -1).name, "a");
	assert.equal(stepMark(tl.marks, min(10), -1), null);
	assert.equal(stepMark(tl.marks, min(10), 1).name, "b");
	assert.equal(stepMark(tl.marks, min(30), 1), null);
});

test("nextPlaybackTime skips empty recording gaps and stops at the live edge", () => {
	const tl = parseTimeline({ spans: [span(0, 30), span(120, 180)], marks: [] });
	assert.equal(nextPlaybackTime(tl.spans, min(25), 2 * 60_000), min(27));
	assert.equal(nextPlaybackTime(tl.spans, min(29), 5 * 60_000), min(120));
	assert.equal(nextPlaybackTime(tl.spans, min(179), 5 * 60_000), null);
	assert.equal(isInGap(tl.spans, min(60)), true);
	assert.equal(isInGap(tl.spans, min(150)), false);
});

test("summarizePeriod builds a one-line overnight summary and picks the most urgent mark", () => {
	const tl = parseTimeline({
		spans: [span(0, 480)],
		marks: [
			mark(60, "rollout", "catalog", "catalog got a new version"),
			mark(180, "restart", "billing", "billing restarted 2 times, OOMKilled"),
			mark(240, "failure", "checkout", "checkout is failing, CrashLoopBackOff"),
			mark(300, "restart", "shop", "shop restarted"),
		],
	});
	const morning = summarizePeriod(tl, { sinceMs: min(30), nowMs: min(480), formatTime: () => "12:30 AM" });
	assert.equal(morning.text, "Since 12:30 AM · 1 failure (checkout), 3 restarts (billing, shop), 1 rollout (catalog)");
	assert.equal(morning.mark.name, "checkout");
	assert.equal(morning.notable, true);

	const quiet = summarizePeriod(parseTimeline({ spans: [span(0, 480)], marks: [] }), { sinceMs: min(30), nowMs: min(480), formatTime: () => "12:30 AM" });
	assert.equal(quiet.text, "Since 12:30 AM · quiet");
	assert.equal(quiet.mark, null);
	assert.equal(quiet.notable, false);

	const shortFresh = summarizePeriod(parseTimeline({ spans: [span(0, 5)], marks: [] }), { nowMs: min(5) });
	assert.equal(shortFresh.text, "Recording · quiet so far");
});

test("summarizePeriod always tells how often the recording stopped", () => {
	const spans = [span(0, 60), span(120, 180), span(300, 480)];
	const summary = (marks, sinceMin) =>
		summarizePeriod(parseTimeline({ spans, marks }), { sinceMs: min(sinceMin), nowMs: min(480), formatTime: () => "12:30 AM" }).text;
	const failure = mark(130, "failure", "shop", "shop is failing");
	assert.equal(summary([failure], 30), "Since 12:30 AM · 1 failure (shop), 2 recording gaps");
	assert.equal(summary([], 30), "Since 12:30 AM · 2 recording gaps");
	assert.equal(summary([mark(310, "other", "shop", "shop appeared")], 200), "Since 12:30 AM · 1 change, 1 recording gap");
	assert.equal(summary([], 310), "Since 12:30 AM · quiet");
});
