const SHOWN_LINES = 12;
const SEVERITY = { fatal: 3, error: 2, warn: 1 };
const KLOG_LEVELS = { I: "info", W: "warn", E: "error", F: "fatal" };
const LEVELS = "trace|debug|info|notice|warn|warning|error|err|critical|fatal|panic";
const LEVEL_FIELD = /\b(?:level|lvl|severity)=["']?(\w+)/i;
const LEVEL_FIRST = new RegExp(`^[^A-Za-z]*(${LEVELS})\\b`, "i");
const LEVEL_IN_CAPITALS = new RegExp(`\\b(${LEVELS.toUpperCase()})\\b`);

// Finds lines of one run that healthy runs do not print. Every run is a list of {at, text}.
// Compiling the engine takes longer than most comparisons, so the caller keeps it.
export async function findNewLines(engine, suspect, healthyRuns) {
	const files = [{ path: "suspect", content: toRecords(suspect) }];
	const args = ["--format", "json", "--top", "400", "--incident", "suspect"];
	healthyRuns.forEach((lines, i) => {
		files.push({ path: `healthy-${i}`, content: toRecords(lines) });
		args.push("--baseline", `healthy-${i}`);
	});
	const { stdout, stderr } = await runBloodtrail(engine, { args, files, env: [], is_tty: false });
	if (!stdout) throw new Error(stderr.trim() || "bloodtrail gave no answer");
	const { summary, groups } = JSON.parse(stdout);
	if (summary.status !== "ok") return { problem: summary.status_reason, lines: [], hidden: 0 };

	const severity = (g) => SEVERITY[g.level] || 0;
	const isNew = (g) => g.bucket === "new" || (g.bucket === "surged" && severity(g) > 0);
	const found = groups
		.filter((g) => isNew(g) && suspect[g.last_seen_line - 1].text.trim())
		.sort((a, b) => severity(b) - severity(a) || b.last_seen_line - a.last_seen_line);
	const lines = found.slice(0, SHOWN_LINES).map((g) => {
		const { at, text } = suspect[g.last_seen_line - 1];
		return { number: g.last_seen_line, at, text: messageOf(text), count: g.inc_count, isProblem: severity(g) > 0 };
	});
	return { lines, hidden: found.length - lines.length };
}

function toRecords(lines) {
	return lines.map(({ at, text }) => JSON.stringify({ ts: at, level: levelOf(text), service: "container", msg: withoutMeasurements(text) })).join("\n");
}

// Two lines that differ only in a duration or a size say the same thing.
function withoutMeasurements(text) {
	return text.replace(/\d+\.\d+(?=\s?(?:[num]?s|µs|%|[KMG]i?B|B)\b|%)/g, "N");
}

// Finds the level of a line in the common text formats. bloodtrail reads the level of a JSON line itself.
export function levelOf(text) {
	if (text.startsWith("{")) return undefined;
	const klog = /^([IWEF])\d{4} /.exec(text);
	if (klog) return KLOG_LEVELS[klog[1]];
	const withoutTime = text.replace(/^\[?\d[\d\s:.,TZ/+-]*/, "");
	const found = LEVEL_FIELD.exec(text) || LEVEL_FIRST.exec(withoutTime) || LEVEL_IN_CAPITALS.exec(text.slice(0, 80));
	return found?.[1].toLowerCase();
}

function messageOf(text) {
	if (!text.startsWith("{")) return text;
	try {
		const { msg, message, event, error, err } = JSON.parse(text);
		return [msg || message || event, error || err].filter((part) => typeof part === "string" && part).join(". ") || text;
	} catch {
		return text;
	}
}

// Runs one bloodtrail command. A fresh instance each time gives the memory back afterwards.
async function runBloodtrail(engine, request) {
	const { exports } = await WebAssembly.instantiate(engine, {});
	exports.__wasm_call_ctors?.();
	const input = new TextEncoder().encode(JSON.stringify(request));
	const inputAt = exports.blood_alloc(input.length, 16) >>> 0;
	new Uint8Array(exports.memory.buffer, inputAt, input.length).set(input);

	const attempt = (room) => {
		const outputAt = exports.blood_alloc(room, 16) >>> 0;
		const size = Number(exports.bloodtrail_wasm_exec(inputAt, input.length, outputAt, room));
		return { size, output: new Uint8Array(exports.memory.buffer, outputAt, Math.max(0, size)) };
	};
	let { size, output } = attempt(1 << 20);
	// A negative size tells how much room the answer needs.
	if (size < 0) ({ output } = attempt(-size));
	return JSON.parse(new TextDecoder().decode(output));
}
