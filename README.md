# Culture

Culture puts Kubernetes under the microscope.

![Culture desktop view showing simulated EKS cluster prod-us-east-1 with seven nodes and two failing pods](docs/screenshot.png)

Each node appears as a translucent wine membrane. Each active pod floats inside its parent membrane as a biconcave red disc. Amber diamonds mark failing workloads, dashed ivory rings mark starting workloads, and open ivory brackets mark the current selection. An empty amber outline stands where a pod is missing. A pale platelet outside the membranes stands for a scheduled job.

## Optical zoom and inspector views

![Culture zoomed to 2.5x magnification showing sharp pod corpuscles, amber failure diamond, capillary veins, and memory sub-labels](docs/screenshot-zoom.png)

![Culture with the Connections drawer open showing capillary veins and attached Ingress, Service, and ConfigMap resources](docs/screenshot-drawer.png)

![Culture with the Live telemetry tab open showing rolling processor and memory sparklines and recent Kubernetes events](docs/screenshot-telemetry.png)

## Features

- Connects to live Kubernetes clusters through one shared read-only `kubectl proxy` per cluster, supporting multiple kubeconfig contexts and real-time updates over Server-Sent Events.
- Records cluster snapshots and notable events to compressed local files in the background, with a timeline scrubber, change marks, gap indicators, and a one-line summary for replay.
- Compares failing or restarted container logs against healthy runs inside the browser with WebAssembly `bloodtrail`, including pre-restart logs and exit reasons.
- Extracts real pod relationships from Services, Ingresses, MetalLB LoadBalancers, cert-manager Certificates, and PersistentVolumeClaims, drawing curved capillary veins on selection.
- Groups pods by namespace inside live node membranes, keeps pod and node positions steady across updates, and marks gateway, storage, and multi-container pods with subtle red-palette cues.
- Compares the pods that each Deployment, ReplicaSet, StatefulSet, DaemonSet, and Job asks for with the pods that exist, and draws each missing one as an empty amber outline with the reason that Kubernetes gives, such as a full quota.
- Shows a rollout as cell division, where the new cell grows beside the old one and takes over its place, so a normal deploy never looks like a failure.
- Draws each CronJob as a small platelet with the time of its last success, links it to the pod that runs now, and marks it in amber from a failed run until the next success.
- Keeps the bottom inspector strip minimal and expands a three-tab drawer (`Connections`, `Spec`, and `Live`) for clickable vein traversal, container requests and limits, rolling processor and memory sparklines, recent Kubernetes Events, and on-demand container logs.
- Reads node and pod resource usage from the Kubernetes Metrics Application Programming Interface when available, and displays dashes for unavailable samples.
- Includes four simulated reference clusters (`EKS`, `K3s`, `RKE2`, and `K8s`) for demos and offline inspection.
- Compiles into a single Go binary with no external module dependencies, embedded Anton and OpenMono Kinky fonts, and embedded `bloodtrail` WebAssembly.

## Requirements

- Go 1.24 or newer
- `kubectl` configured with cluster access for live mode (optional for simulation mode)
- Node.js 22 or newer for running browser logic tests with `tools/check.sh`

## Build and test

	./tools/check.sh
	go build -o culture .

## Usage

Start Culture connected to your active Kubernetes context.

	./culture

Open `http://127.0.0.1:7314` in a browser. Click `Live` or `Simulation` in the top right corner to switch between live kubeconfig contexts and the four simulated clusters.

Start directly in simulation mode without cluster access.

	./culture --demo

Available command-line flags are listed below.

	./culture --addr 127.0.0.1:7314 --allow-host culture.lan --kubeconfig ~/.kube/config --context default --poll 5s --record-dir ~/.local/state/culture --keep-days 7

Pass `--keep-days 0` to turn off background recording. Pass `--version` to print the build version and exit. Pass `--debug` to log every step.

## Controls

- Scroll the mouse wheel or pinch on a touchscreen or trackpad over the microscope field to zoom smoothly from `0.75x` to `6.0x` at full resolution, and drag to pan.
- Press `0` or click the magnification pill to reset zoom and pan, or press `+` and `-` to step zoom.
- Click any pod disc, missing outline, platelet, node membrane, or node label to inspect it in the bottom strip and illuminate its capillary veins.
- Click `Details`, double-click a pod or node, or press `i` or `Enter` to toggle the `Connections`, `Spec`, and `Live` drawer.
- Click any linked workload inside the `Connections` tab to jump directly along that vein.
- Click the restart count in the inspector strip, or open the `Live` tab and click `Before restart` or `What is new`, to inspect pre-restart logs and compare them with a healthy run.
- Drag the timeline below the field to replay recorded history, click any mark or press `[` and `]` to jump between changes, click the play button to play back history, or click `Back to live` or press `Escape` to return to live.
- Click the summary in the upper right or press `n` to step through everything that needs a look, with troubled nodes and failing pods first and starting pods last.
- Click the previous and next buttons or press `ArrowLeft` and `ArrowRight` to step through pods, nodes, or scheduled jobs. Press `j` to jump to the scheduled jobs.
- Press `Space` or click the pause button to freeze or resume motion.
- Press `f` or click the fullscreen button to expand the microscope field.

## Project layout

- `main.go` parses command-line flags, opens the recording store, starts the Hypertext Transfer Protocol server, and handles clean shutdown signals.
- `internal/model/types.go` defines cluster snapshots, topology edges, container specs, run ends, events, logs, timelines, and marks.
- `internal/history/history.go` retains one hour of rolling processor and memory series for sparklines.
- `internal/k8s/proxy.go` runs a read-only `kubectl proxy` per cluster restricted to Culture's allowed read paths.
- `internal/k8s/mirror.go` and `internal/k8s/follow.go` keep live object copies current through Kubernetes watches and periodic metrics refreshes.
- `internal/k8s/health.go` and `internal/k8s/classify.go` classify pods and nodes, track container run ends and restart times, and filter finished jobs.
- `internal/k8s/workloads.go` and `internal/k8s/cronjobs.go` find the workload behind each pod, the pods that are missing, and the health of each scheduled job.
- `internal/k8s/topology.go` matches Services, Ingresses, LoadBalancers, Certificates, and PersistentVolumeClaims into verified pod veins.
- `internal/k8s/client.go` discovers kubeconfig contexts and fetches events and container logs through the shared proxy.
- `internal/record/` writes compressed incremental cluster recordings, extracts timeline marks, prunes old files, and replays any recorded moment.
- `internal/sim/` generates the four deterministic simulation clusters with synthetic edges, events, and logs.
- `internal/server/hub.go` and `internal/server/server.go` share each cluster collector across tabs, serve the JavaScript Object Notation endpoints, stream Server-Sent Events, and serve embedded web assets.
- `web/embed.go` embeds the static frontend, bundled fonts, and `bloodtrail` WebAssembly into the binary.
- `web/static/layout.js` computes curated presets, namespace-aware pod clustering, stable remembered positions, and organic packing for larger clusters.
- `web/static/motion.js` moves each cell from one snapshot to the next, so a rollout reads as growth and not as a jump.
- `web/static/workloads.js` lists what needs a look, counts the copies of a workload, and explains missing pods.
- `web/static/renderer.js` draws procedural membranes, biconcave pod discs, platelets, biological cues, capillary veins, and micro-labels on a two-dimensional canvas.
- `web/static/timeline.js` computes timeline windows, clusters marks, advances gap-skipping playback, and builds one-line period summaries.
- `web/static/runs.js`, `web/static/logs.js`, `web/static/compare.js`, and `web/static/compare-worker.js` pick healthy reference runs and compare container logs in a Web Worker using `bloodtrail`.
- `web/static/link.js`, `web/static/drawer.js`, `web/static/dom.js`, `web/static/format.js`, and `web/static/app.js` manage live freshness tracking, non-resetting Document Object Model updates, playback scrubbing, and keyboard navigation.

## License

MIT. Bundled Anton and OpenMono Kinky fonts use the SIL Open Font License 1.1 (`web/static/fonts/Anton-OFL.txt` and `web/static/fonts/OpenMono-OFL.txt`). Embedded `bloodtrail` WebAssembly uses the MIT license (`web/static/vendor/bloodtrail-LICENSE.txt`).
