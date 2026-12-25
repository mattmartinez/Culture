import { findNewLines } from "./compare.js";

const engine = WebAssembly.compileStreaming(fetch("/vendor/bloodtrail-0.1.3.wasm"));

onmessage = async ({ data }) => {
	try {
		postMessage({ result: await findNewLines(await engine, data.suspect, data.healthyRuns) });
	} catch (err) {
		postMessage({ error: `Can't compare the logs. ${err.message}` });
	}
};
