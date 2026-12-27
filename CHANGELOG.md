# Changelog

## Unreleased

- Draw each missing pod of a Deployment, StatefulSet, DaemonSet, or Job as an empty amber outline, count it as not ready, and tell why Kubernetes did not create it.
- Draw a rollout as a cell that divides, so a normal deploy never looks like a failure.
- Draw each CronJob as a platelet with the time of its last success, list its recent runs, and link it to the pod that runs now.
- Record live clusters in the background, keep the last seven days by default, and play back any recorded moment from a timeline with marks for failures, restarts, rollouts, and outages.
- Compare the log from before a restart with the log of a healthy run inside the browser through embedded `bloodtrail` WebAssembly.
- Read each cluster once through one shared read-only `kubectl proxy` instead of several `kubectl` commands for every open tab.
- Show nodes under pressure, pods that never get ready, and pods that shut down for what they are, and leave out evicted pods that others have replaced.
- Find the gateway pod by its labels and image, and say so when a cluster stops answering.
- Keep nodes and pods in their places across updates, and support pinch zoom.
- Refuse requests for a host name that Culture does not know, and add `--allow-host` for more names.
- Add the `--record-dir`, `--keep-days`, `--debug`, and `--version` flags.

## v0.1.0 (2026-12-23)

- Build Culture as a single Go binary with zero external module dependencies and embedded Anton and OpenMono Kinky fonts.
- Connect to live Kubernetes clusters through `kubectl` with multi-context switching, Kubernetes Metrics Application Programming Interface readings, and live updates over Server-Sent Events.
- Include four deterministic simulated clusters (`EKS`, `K3s`, `RKE2`, and `K8s`) for demos and offline inspection.
- Extract real pod relationships from Services, Ingresses, MetalLB LoadBalancers, cert-manager Certificates, and PersistentVolumeClaims, rendering curved capillary veins on selection.
- Group live pods by namespace inside node membranes, display quiet workload micro-labels, and mark gateway, storage, and multi-container pods with red-palette visual cues.
- Add an expandable `Connections`, `Spec`, and `Live` inspector drawer with clickable vein traversal, container requests and limits, in-memory rolling processor and memory sparklines, recent Kubernetes events, and on-demand container logs.
- Add high-resolution optical mouse-wheel zoom (`0.75x` to `6.0x`), multi-depth parallax dust, and click-and-drag panning.
