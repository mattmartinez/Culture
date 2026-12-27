export function formatCPU(milli) {
	if (milli == null) return "—";
	if (milli >= 10000) return `${(milli / 1000).toFixed(1)} cores`;
	return `${milli}m`;
}

export function formatMemory(bytes) {
	if (bytes == null) return "—";
	if (bytes === 0) return "0 MiB";
	const mib = bytes / (1024 * 1024);
	if (mib >= 1024) return `${(mib / 1024).toFixed(1)} GiB`;
	if (mib >= 1) return `${Math.round(mib)} MiB`;
	return `${Math.max(1, Math.round(bytes / 1024))} KiB`;
}

export function formatPercent(val) {
	return val == null ? "—" : `${val}%`;
}

export function formatAge(sec) {
	if (sec == null || sec < 0) return "—";
	if (sec < 60) return `${Math.floor(sec)}s`;
	const mins = Math.floor(sec / 60);
	if (mins < 60) return `${mins}m`;
	const hrs = Math.floor(mins / 60);
	if (hrs < 48) return `${hrs}h`;
	return `${Math.floor(hrs / 24)}d`;
}

// The age of a timestamp at the moment the picture shows, which is in the past during playback.
// The clock of a cluster can run ahead, and then nothing is younger than 0 seconds.
export function ageAt(moment, timestamp) {
	return timestamp ? Math.max(0, Date.parse(moment) - Date.parse(timestamp)) / 1000 : null;
}

export function formatClock(ms) {
	return new Date(ms).toLocaleTimeString([], { hour: "numeric", minute: "2-digit", second: "2-digit" });
}

export function formatShortClock(ms, nowMs = Date.now()) {
	const d = new Date(ms);
	const now = new Date(nowMs);
	const time = d.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });
	if (d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()) {
		return time;
	}
	return `${d.toLocaleDateString([], { month: "short", day: "numeric" })}, ${time}`;
}

export function formatMoment(ms, nowMs = Date.now()) {
	const d = new Date(ms);
	const now = new Date(nowMs);
	const time = formatClock(ms);
	if (d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()) {
		return time;
	}
	return `${d.toLocaleDateString([], { month: "short", day: "numeric" })}, ${time}`;
}

export function shortImage(img) {
	return img ? img.split("/").at(-1) : "—";
}
