# To do

Items 1 to 3 (the health fixes, restart log comparison, and background recording with playback) are implemented. Items 4, 5, 6, and the live values in 8 build on the shared collector from item 3.

## 4. Show workloads, rollouts, and jobs

Culture reads pods only, so a deployment with no pods is invisible.

- [ ] Read Deployments, ReplicaSets, StatefulSets, DaemonSets, Jobs, and CronJobs through the shared collector.
- [ ] Draw each missing copy as an empty amber outline where the cell belongs, and count it as not ready.
- [ ] Draw a rollout as cell division. The new cell forms as the old one fades.
- [ ] Draw each CronJob as a small platelet with the time of its last success.

## 5. Show real traffic in the veins

Storage, certificate, and sibling veins look the same as the few that carry requests.

- [ ] Read request, error, and latency counters from the Traefik metrics endpoint.
- [ ] Move dots along a vein at the real request rate. Turn the vein amber when its error rate rises.
- [ ] Keep storage, certificate, and sibling veins still, so only traffic moves.
- [ ] Read network bytes for each pod from the kubelet.
- [ ] Draw a NetworkPolicy as a wall around the pods it selects.
- [ ] Read Gateway API routes and Traefik IngressRoutes as well as Ingresses.

Traffic between two pods needs an agent in the cluster. Do not add one.

## 6. Show several clusters in one field

- [ ] Draw each cluster as its own colony, and zoom from all of them to one.
- [ ] Let the user choose which contexts to show together.
- [ ] Mark a cluster that stops answering without hiding the others.

## 7. Find, filter, and link to a pod

- [ ] Press `/` to search by name, namespace, node, or image.
- [ ] Show one namespace and fade the rest.
- [ ] Put the cluster, pod, and tab in the address so a view can be shared or bookmarked.
- [ ] Show the number of failing pods in the browser tab title.
- [ ] Offer a browser notification when a pod starts to fail.

## 8. Show pressure and expiry

- [ ] Show how often each container hits its CPU limit.
- [ ] Show memory against its limit for each container, including pods with several containers.
- [ ] Show the days left on each certificate.

## 9. Automate releases and run inside a cluster

- [ ] Publish a release when a version tag is pushed.
- [ ] Run Continuous Integration on the Go version that builds the release as well as the oldest one Culture supports.
- [ ] Pin Node.js in `.github/workflows/ci.yml` so `tools/check.sh` runs on a known version.
- [ ] Offer an in-cluster install with narrow read-only permissions. Do not grant `nodes/proxy`, because it also allows commands inside any container on the node.
- [ ] Publish the simulation as a static demo page.
- [ ] Let one simulated cluster break and recover.

## Smaller ideas and follow-ups

- [ ] Add an ambient mode that hides controls and leaves only the microscope field for a second monitor.
- [ ] Add `culture snapshot --json` so scripts and agents read the same cluster state the page shows.
- [ ] Add a `?` help overlay that lists every keyboard shortcut.
- [ ] Refresh the images in `docs/` to show the updated layout, restart log comparison, and playback timeline.
- [ ] Verify Safari, Firefox, a real phone, and a live cluster with multiple nodes.
