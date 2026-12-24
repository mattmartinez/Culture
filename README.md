# Culture

Culture puts Kubernetes under the microscope.

![Culture desktop view showing simulated EKS cluster prod-us-east-1 with seven nodes and two failing pods](docs/screenshot.png)

Each node appears as a translucent wine membrane. Each active pod floats inside its parent membrane as a biconcave red disc. Amber diamonds mark failing workloads, dashed ivory rings mark starting workloads, and open ivory brackets mark the current selection.

## Optical zoom and inspector views

![Culture zoomed to 2.5x magnification showing sharp pod corpuscles, amber failure diamond, capillary veins, and memory sub-labels](docs/screenshot-zoom.png)

![Culture with the Connections drawer open showing capillary veins and attached Ingress, Service, and ConfigMap resources](docs/screenshot-drawer.png)

![Culture with the Live telemetry tab open showing rolling processor and memory sparklines and recent Kubernetes events](docs/screenshot-telemetry.png)

## Features

- Connects to live Kubernetes clusters through `kubectl`, supporting multiple kubeconfig contexts and real-time updates over Server-Sent Events.
- Extracts real pod relationships from Services, Ingresses, MetalLB LoadBalancers, cert-manager Certificates, and PersistentVolumeClaims, drawing curved capillary veins on selection.
- Groups pods by namespace inside live node membranes, shows quiet workload micro-labels, and marks gateway, storage, and multi-container pods with subtle red-palette cues.
- Keeps the bottom inspector strip minimal and expands a three-tab drawer (`Connections`, `Spec`, and `Live`) for clickable vein traversal, container requests and limits, rolling processor and memory sparklines, recent Kubernetes Events, and on-demand container logs.
- Reads node and pod resource usage from the Kubernetes Metrics Application Programming Interface when available, and displays dashes for unavailable samples.
- Includes four simulated reference clusters (`EKS`, `K3s`, `RKE2`, and `K8s`) for demos and offline inspection.
- Compiles into a single Go binary with no external module dependencies and embedded Anton and OpenMono Kinky fonts.

## Requirements

- Go 1.24 or newer
- `kubectl` configured with cluster access for live mode (optional for simulation mode)

## Build and test

	go test -race ./...
	go build -o culture .

## Usage

Start Culture connected to your active Kubernetes context.

	./culture

Open `http://127.0.0.1:7314` in a browser. Click `Live` or `Simulation` in the top right corner to switch between live kubeconfig contexts and the four simulated clusters.

Start directly in simulation mode without cluster access.

	./culture --demo

Available command-line flags are listed below.

	./culture --addr 127.0.0.1:7314 --kubeconfig ~/.kube/config --context default --poll 5s

## Controls

- Scroll the mouse wheel over the microscope field to zoom smoothly toward the cursor from `0.75x` to `6.0x` at full resolution, and drag to pan.
- Press `0` or click the magnification pill to reset zoom and pan, or press `+` and `-` to step zoom.
- Click any pod disc, node membrane, or node label to inspect it in the bottom strip and illuminate its capillary veins.
- Click `Details`, double-click a pod or node, or press `i` or `Enter` to toggle the `Connections`, `Spec`, and `Live` drawer.
- Click any linked workload inside the `Connections` tab to jump directly along that vein.
- Click the unready summary in the upper right or press `n` to step through failing and starting pods.
- Click the previous and next buttons or press `ArrowLeft` and `ArrowRight` to step through pods or nodes.
- Press `Space` or click the pause button to freeze or resume motion.
- Press `f` or click the fullscreen button to expand the microscope field.

## Project layout

- `main.go` parses command-line flags, starts the Hypertext Transfer Protocol server, and handles shutdown signals.
- `internal/model/types.go` defines cluster snapshots, topology edges, container specs, events, logs, and context payloads.
- `internal/history/ring.go` retains in-memory rolling processor and memory series for sparklines.
- `internal/k8s/quantity.go` parses Kubernetes processor and memory quantity strings.
- `internal/k8s/classify.go` classifies active pods into ready, starting, and failing states, extracts container requests and limits, and filters finished jobs.
- `internal/k8s/topology.go` matches Services, Ingresses, LoadBalancers, Certificates, and PersistentVolumeClaims into verified pod veins.
- `internal/k8s/client.go` discovers kubeconfig contexts, loads cluster resources in parallel, fetches events and container logs on demand, and streams watch events.
- `internal/sim/sim.go` generates the four deterministic simulation clusters with synthetic edges, events, and logs.
- `internal/server/server.go` serves the JavaScript Object Notation endpoints, Server-Sent Events stream, and embedded web assets.
- `web/embed.go` embeds the static frontend and bundled font files into the binary.
- `web/static/layout.js` computes curated presets for one through seven nodes, namespace-aware pod clustering, and general organic packing for larger clusters.
- `web/static/renderer.js` generates procedural membranes, biconcave pod discs, biological cues, capillary veins, and micro-labels on a 2D canvas.
- `web/static/app.js` manages cluster switching, live stream updates, the expandable inspector drawer, and keyboard navigation.

## License

MIT. Bundled Anton and OpenMono Kinky fonts use the SIL Open Font License 1.1 (`web/static/fonts/Anton-OFL.txt` and `web/static/fonts/OpenMono-OFL.txt`).
