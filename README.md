# Culture

Culture puts Kubernetes under the microscope.

![Culture desktop view showing simulated EKS cluster prod-us-east-1 with seven nodes and two failing pods](docs/screenshot.png)

Each node appears as a translucent wine membrane. Each active pod floats inside its parent membrane as a biconcave red disc. Amber diamonds mark failing workloads, dashed ivory rings mark starting workloads, and open ivory brackets mark the current selection.

## Features

- Connects to live Kubernetes clusters through `kubectl`, supporting multiple kubeconfig contexts and real-time updates over Server-Sent Events.
- Reads node and pod resource usage from the Kubernetes Metrics Application Programming Interface when available, and displays dashes for unavailable samples.
- Includes four simulated reference clusters (`EKS`, `K3s`, `RKE2`, and `K8s`) for demos and offline inspection.
- Packs clusters of any size into non-overlapping membranes with spatial node labels and responsive desktop, compact, and phone layouts.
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

- Click any pod disc, node membrane, or node label to inspect it in the bottom strip.
- Click the unready summary in the upper right or press `n` to step through failing and starting pods.
- Click the previous and next buttons or press `ArrowLeft` and `ArrowRight` to step through pods or nodes.
- Press `Space` or click the pause button to freeze or resume motion.
- Press `f` or click the fullscreen button to expand the microscope field.

## Project layout

- `main.go` parses command-line flags, starts the Hypertext Transfer Protocol server, and handles shutdown signals.
- `internal/model/types.go` defines cluster snapshots, nodes, pods, and context payloads.
- `internal/k8s/quantity.go` parses Kubernetes processor and memory quantity strings.
- `internal/k8s/classify.go` classifies active pods into ready, starting, and failing states while filtering finished jobs.
- `internal/k8s/client.go` discovers kubeconfig contexts, loads nodes, pods, and metrics in parallel, and streams watch events.
- `internal/sim/sim.go` generates the four deterministic simulation clusters.
- `internal/server/server.go` serves the JavaScript Object Notation endpoints, Server-Sent Events stream, and embedded web assets.
- `web/embed.go` embeds the static frontend and bundled font files into the binary.
- `web/static/layout.js` computes curated presets for one through seven nodes and general organic packing for larger clusters.
- `web/static/renderer.js` generates procedural membranes and biconcave pod discs on a 2D canvas.
- `web/static/app.js` manages cluster switching, live stream updates, selection preservation, and keyboard navigation.

## License

MIT. Bundled Anton and OpenMono Kinky fonts use the SIL Open Font License 1.1 (`web/static/fonts/Anton-OFL.txt` and `web/static/fonts/OpenMono-OFL.txt`).
