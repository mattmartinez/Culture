package k8s

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

type kubeNodeList struct {
	Items []kubeNode `json:"items"`
}

type kubeNode struct {
	Metadata struct {
		Name              string            `json:"name"`
		UID               string            `json:"uid"`
		CreationTimestamp string            `json:"creationTimestamp"`
		Labels            map[string]string `json:"labels"`
	} `json:"metadata"`
	Spec struct {
		Unschedulable bool `json:"unschedulable"`
	} `json:"spec"`
	Status struct {
		Allocatable map[string]string `json:"allocatable"`
		Capacity    map[string]string `json:"capacity"`
		Conditions  []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
			Reason string `json:"reason"`
		} `json:"conditions"`
		NodeInfo struct {
			KubeletVersion string `json:"kubeletVersion"`
		} `json:"nodeInfo"`
	} `json:"status"`
}

type kubePodList struct {
	Items []kubePod `json:"items"`
}

type kubePod struct {
	Metadata struct {
		Name              string            `json:"name"`
		Namespace         string            `json:"namespace"`
		UID               string            `json:"uid"`
		CreationTimestamp string            `json:"creationTimestamp"`
		DeletionTimestamp string            `json:"deletionTimestamp"`
		Labels            map[string]string `json:"labels"`
		OwnerReferences   []struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"ownerReferences"`
	} `json:"metadata"`
	Spec struct {
		NodeName       string `json:"nodeName"`
		InitContainers []struct {
			Name          string `json:"name"`
			Image         string `json:"image"`
			RestartPolicy string `json:"restartPolicy"`
			Ports         []struct {
				ContainerPort int `json:"containerPort"`
			} `json:"ports"`
			Env []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"env"`
			Resources struct {
				Requests map[string]string `json:"requests"`
				Limits   map[string]string `json:"limits"`
			} `json:"resources"`
		} `json:"initContainers"`
		Containers []struct {
			Name  string `json:"name"`
			Image string `json:"image"`
			Ports []struct {
				ContainerPort int `json:"containerPort"`
			} `json:"ports"`
			Env []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"env"`
			Resources struct {
				Requests map[string]string `json:"requests"`
				Limits   map[string]string `json:"limits"`
			} `json:"resources"`
		} `json:"containers"`
		Volumes []struct {
			Name                  string `json:"name"`
			PersistentVolumeClaim *struct {
				ClaimName string `json:"claimName"`
			} `json:"persistentVolumeClaim,omitempty"`
			ConfigMap *struct {
				Name string `json:"name"`
			} `json:"configMap,omitempty"`
			Secret *struct {
				SecretName string `json:"secretName"`
			} `json:"secret,omitempty"`
			HostPath *struct {
				Path string `json:"path"`
			} `json:"hostPath,omitempty"`
		} `json:"volumes"`
	} `json:"spec"`
	Status struct {
		Phase      string `json:"phase"`
		Reason     string `json:"reason"`
		PodIP      string `json:"podIP"`
		QOSClass   string `json:"qosClass"`
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
			Reason string `json:"reason"`
		} `json:"conditions"`
		InitContainerStatuses []kubeContainerStatus `json:"initContainerStatuses"`
		ContainerStatuses     []kubeContainerStatus `json:"containerStatuses"`
	} `json:"status"`
}

type kubeContainerStatus struct {
	Name         string             `json:"name"`
	Ready        bool               `json:"ready"`
	RestartCount int                `json:"restartCount"`
	State        kubeContainerState `json:"state"`
	LastState    kubeContainerState `json:"lastState"`
}

type kubeContainerState struct {
	Running    *struct{}            `json:"running,omitempty"`
	Waiting    *kubeWaitingState    `json:"waiting,omitempty"`
	Terminated *kubeTerminatedState `json:"terminated,omitempty"`
}

type kubeWaitingState struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type kubeTerminatedState struct {
	ExitCode int    `json:"exitCode"`
	Reason   string `json:"reason"`
}

type kubeNodeMetricsList struct {
	Items []struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
		Usage struct {
			CPU    string `json:"cpu"`
			Memory string `json:"memory"`
		} `json:"usage"`
	} `json:"items"`
}

type kubePodMetricsList struct {
	Items []struct {
		Metadata struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
		Containers []struct {
			Name  string `json:"name"`
			Usage struct {
				CPU    string `json:"cpu"`
				Memory string `json:"memory"`
			} `json:"usage"`
		} `json:"containers"`
	} `json:"items"`
}

type podUsage struct {
	cpuMilli int64
	memBytes int64
	hasCPU   bool
	hasMem   bool
}

type nodeUsage struct {
	cpuMilli int64
	memBytes int64
	hasCPU   bool
	hasMem   bool
}

// BuildSnapshot converts raw Kubernetes API JSON payloads into a Culture ClusterSnapshot.
func BuildSnapshot(contextID, clusterName string, nodesRaw, podsRaw, nodeMetricsRaw, podMetricsRaw []byte) (*model.ClusterSnapshot, error) {
	return BuildSnapshotWithExtras(contextID, clusterName, nodesRaw, podsRaw, nodeMetricsRaw, podMetricsRaw, SnapshotExtras{})
}

// BuildSnapshotWithExtras parses cluster nodes, pods, metrics, and optional topology resources.
func BuildSnapshotWithExtras(contextID, clusterName string, nodesRaw, podsRaw, nodeMetricsRaw, podMetricsRaw []byte, extras SnapshotExtras) (*model.ClusterSnapshot, error) {
	now := time.Now().UTC()

	var nl kubeNodeList
	if err := json.Unmarshal(nodesRaw, &nl); err != nil {
		return nil, fmt.Errorf("parse nodes json: %w", err)
	}
	var pl kubePodList
	if err := json.Unmarshal(podsRaw, &pl); err != nil {
		return nil, fmt.Errorf("parse pods json: %w", err)
	}

	nodeMetrics := make(map[string]nodeUsage)
	metricsReady := false
	if len(nodeMetricsRaw) > 0 {
		var nml kubeNodeMetricsList
		if err := json.Unmarshal(nodeMetricsRaw, &nml); err == nil {
			metricsReady = true
			for _, item := range nml.Items {
				var u nodeUsage
				if item.Usage.CPU != "" {
					if v, err := ParseCPUMilli(item.Usage.CPU); err == nil {
						u.cpuMilli = v
						u.hasCPU = true
					}
				}
				if item.Usage.Memory != "" {
					if v, err := ParseMemBytes(item.Usage.Memory); err == nil {
						u.memBytes = v
						u.hasMem = true
					}
				}
				nodeMetrics[item.Metadata.Name] = u
			}
		}
	}

	podMetrics := make(map[string]podUsage)
	if len(podMetricsRaw) > 0 {
		var pml kubePodMetricsList
		if err := json.Unmarshal(podMetricsRaw, &pml); err == nil {
			metricsReady = true
			for _, item := range pml.Items {
				var u podUsage
				for _, c := range item.Containers {
					if c.Usage.CPU != "" {
						if v, err := ParseCPUMilli(c.Usage.CPU); err == nil {
							u.cpuMilli += v
							u.hasCPU = true
						}
					}
					if c.Usage.Memory != "" {
						if v, err := ParseMemBytes(c.Usage.Memory); err == nil {
							u.memBytes += v
							u.hasMem = true
						}
					}
				}
				key := item.Metadata.Namespace + "/" + item.Metadata.Name
				podMetrics[key] = u
			}
		}
	}

	nodesByName := make(map[string]*model.NodeInfo, len(nl.Items))
	nodeList := make([]*model.NodeInfo, 0, len(nl.Items))
	distro := ""

	for _, kn := range nl.Items {
		if distro == "" && kn.Status.NodeInfo.KubeletVersion != "" {
			distro = detectDistro(kn.Status.NodeInfo.KubeletVersion, kn.Metadata.Labels)
		}

		ready := false
		for _, cond := range kn.Status.Conditions {
			if cond.Type == "Ready" && cond.Status == "True" {
				ready = true
				break
			}
		}

		status := "NotReady"
		if ready {
			status = "Ready"
		}
		if kn.Spec.Unschedulable {
			status += ",SchedulingDisabled"
		}

		allocCPU := resourceQuantity(kn.Status.Allocatable, kn.Status.Capacity, "cpu")
		allocMem := resourceQuantity(kn.Status.Allocatable, kn.Status.Capacity, "memory")

		var allocCPUPtr, allocMemPtr, usedCPUPtr, usedMemPtr *int64
		if allocCPU != "" {
			if v, err := ParseCPUMilli(allocCPU); err == nil && v > 0 {
				allocCPUPtr = &v
			}
		}
		if allocMem != "" {
			if v, err := ParseMemBytes(allocMem); err == nil && v > 0 {
				allocMemPtr = &v
			}
		}

		var cpuPct, memPct *int
		if usage, ok := nodeMetrics[kn.Metadata.Name]; ok {
			if usage.hasCPU {
				u := usage.cpuMilli
				usedCPUPtr = &u
				if allocCPUPtr != nil && *allocCPUPtr > 0 {
					pct := int(math.Round(float64(u) / float64(*allocCPUPtr) * 100))
					if pct > 100 {
						pct = 100
					}
					cpuPct = &pct
				}
			}
			if usage.hasMem {
				u := usage.memBytes
				usedMemPtr = &u
				if allocMemPtr != nil && *allocMemPtr > 0 {
					pct := int(math.Round(float64(u) / float64(*allocMemPtr) * 100))
					if pct > 100 {
						pct = 100
					}
					memPct = &pct
				}
			}
		}

		id := kn.Metadata.UID
		if id == "" {
			id = "node:" + kn.Metadata.Name
		}

		ni := &model.NodeInfo{
			ID:             id,
			Name:           kn.Metadata.Name,
			Ready:          ready,
			Status:         status,
			KubeletVersion: kn.Status.NodeInfo.KubeletVersion,
			Roles:          extractNodeRoles(kn.Metadata.Labels),
			AgeSec:         parseAgeSec(kn.Metadata.CreationTimestamp, now),
			CPUPercent:     cpuPct,
			MemPercent:     memPct,
			AllocCPUMilli:  allocCPUPtr,
			AllocMemBytes:  allocMemPtr,
			UsedCPUMilli:   usedCPUPtr,
			UsedMemBytes:   usedMemPtr,
			Pods:           []model.PodInfo{},
		}
		nodesByName[kn.Metadata.Name] = ni
		nodeList = append(nodeList, ni)
	}

	var unscheduled []model.PodInfo
	totalReady := 0
	totalPods := 0
	notReady := 0
	rawByPodID := make(map[string]kubePod)

	for _, kp := range pl.Items {
		if kp.Status.Phase == "Succeeded" {
			continue
		}

		mode, status, lastExit, restarts := ClassifyPod(kp)
		key := kp.Metadata.Namespace + "/" + kp.Metadata.Name

		var cpuPtr, memPtr *int64
		if usage, ok := podMetrics[key]; ok {
			if usage.hasCPU {
				v := usage.cpuMilli
				cpuPtr = &v
			}
			if usage.hasMem {
				v := usage.memBytes
				memPtr = &v
			}
		}

		id := kp.Metadata.UID
		if id == "" {
			id = "pod:" + key
		}
		rawByPodID[id] = kp

		nodeName := kp.Spec.NodeName
		if nodeName == "" {
			nodeName = "unscheduled"
		}

		containers, readyCount, cpuReq, cpuLim, memReq, memLim := parseContainers(kp)
		vols, hasStorage := parseVolumes(kp)
		ownerKind, ownerName := resolveOwner(kp)

		pi := model.PodInfo{
			ID:              id,
			Name:            kp.Metadata.Name,
			ShortName:       deriveShortName(kp.Metadata.Name, ownerKind, ownerName),
			NS:              kp.Metadata.Namespace,
			NodeName:        nodeName,
			Mode:            mode,
			Status:          status,
			LastExit:        lastExit,
			CPUMilli:        cpuPtr,
			MemBytes:        memPtr,
			CPURequestMilli: cpuReq,
			CPULimitMilli:   cpuLim,
			MemRequestBytes: memReq,
			MemLimitBytes:   memLim,
			Restarts:        restarts,
			AgeSec:          parseAgeSec(kp.Metadata.CreationTimestamp, now),
			PodIP:           kp.Status.PodIP,
			OwnerKind:       ownerKind,
			OwnerName:       ownerName,
			QoSClass:        kp.Status.QOSClass,
			ReadyContainers: readyCount,
			ContainerCount:  len(containers),
			HasStorage:      hasStorage,
			Containers:      containers,
			Volumes:         vols,
		}

		totalPods++
		if mode == model.PodModeReady {
			totalReady++
		} else {
			notReady++
		}

		if kp.Spec.NodeName == "" {
			unscheduled = append(unscheduled, pi)
			continue
		}

		target, ok := nodesByName[kp.Spec.NodeName]
		if !ok {
			target = &model.NodeInfo{
				ID:     "node:" + kp.Spec.NodeName,
				Name:   kp.Spec.NodeName,
				Ready:  false,
				Status: "NotReady",
				Pods:   []model.PodInfo{},
			}
			nodesByName[kp.Spec.NodeName] = target
			nodeList = append(nodeList, target)
		}
		if cpuReq != nil {
			target.ReqCPUMilli += *cpuReq
		}
		if memReq != nil {
			target.ReqMemBytes += *memReq
		}
		target.Pods = append(target.Pods, pi)
	}

	if len(unscheduled) > 0 {
		nodeList = append(nodeList, &model.NodeInfo{
			ID:           "node:unscheduled",
			Name:         "unscheduled",
			Ready:        false,
			Status:       "Pending",
			VirtualGroup: true,
			Pods:         unscheduled,
		})
	}

	realNodeCount := 0
	finalNodes := make([]model.NodeInfo, 0, len(nodeList))
	for _, n := range nodeList {
		sort.SliceStable(n.Pods, func(i, j int) bool {
			if n.Pods[i].Mode != n.Pods[j].Mode {
				return n.Pods[i].Mode > n.Pods[j].Mode
			}
			if n.Pods[i].NS != n.Pods[j].NS {
				return n.Pods[i].NS < n.Pods[j].NS
			}
			return n.Pods[i].Name < n.Pods[j].Name
		})
		readyCount := 0
		for _, p := range n.Pods {
			if p.Mode == model.PodModeReady {
				readyCount++
			}
		}
		n.PodsReady = readyCount
		n.PodsTotal = len(n.Pods)
		if !n.VirtualGroup {
			realNodeCount++
		}
		finalNodes = append(finalNodes, *n)
	}

	sort.SliceStable(finalNodes, func(i, j int) bool {
		if finalNodes[i].VirtualGroup != finalNodes[j].VirtualGroup {
			return !finalNodes[i].VirtualGroup
		}
		if finalNodes[i].PodsTotal != finalNodes[j].PodsTotal {
			return finalNodes[i].PodsTotal > finalNodes[j].PodsTotal
		}
		return finalNodes[i].Name < finalNodes[j].Name
	})

	if clusterName == "" {
		clusterName = contextID
	}

	snap := &model.ClusterSnapshot{
		Source:        "live",
		ContextID:     contextID,
		ClusterName:   clusterName,
		Distro:        distro,
		NodeCount:     realNodeCount,
		PodsReady:     totalReady,
		PodsTotal:     totalPods,
		NotReadyCount: notReady,
		MetricsReady:  metricsReady,
		UpdatedAt:     now,
		Nodes:         finalNodes,
	}

	// Build pointers into finalNodes so topology enrichment mutates the returned snapshot directly.
	records := make(map[string]*podRecord, totalPods)
	for i := range snap.Nodes {
		for j := range snap.Nodes[i].Pods {
			p := &snap.Nodes[i].Pods[j]
			raw := rawByPodID[p.ID]
			records[p.ID] = &podRecord{
				pod:    p,
				labels: raw.Metadata.Labels,
				raw:    raw,
			}
		}
	}
	attachTopology(snap, records, extras)

	return snap, nil
}

// ClassifyPod maps a Kubernetes Pod status to Culture's three health modes.
func ClassifyPod(p kubePod) (mode model.PodMode, status string, lastExit string, restarts int) {
	allStatuses := make([]kubeContainerStatus, 0, len(p.Status.InitContainerStatuses)+len(p.Status.ContainerStatuses))
	allStatuses = append(allStatuses, p.Status.InitContainerStatuses...)
	allStatuses = append(allStatuses, p.Status.ContainerStatuses...)

	var failingReason string
	var startingReason string

	for _, cs := range allStatuses {
		restarts += cs.RestartCount

		if cs.LastState.Terminated != nil {
			if r := formatTerminated(cs.LastState.Terminated); r != "" && lastExit == "" {
				lastExit = r
			}
		}
		if cs.State.Terminated != nil && cs.State.Terminated.ExitCode != 0 {
			if r := formatTerminated(cs.State.Terminated); r != "" {
				lastExit = r
				if failingReason == "" {
					failingReason = r
				}
			}
		}
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
			r := cs.State.Waiting.Reason
			if isFailureWaitingReason(r) {
				if failingReason == "" {
					failingReason = r
				}
			} else if startingReason == "" {
				startingReason = r
			}
		}
	}

	if failingReason != "" {
		if lastExit == "" {
			lastExit = failingReason
		}
		return model.PodModeFailing, failingReason, lastExit, restarts
	}

	if p.Status.Phase == "Failed" {
		reason := p.Status.Reason
		if reason == "" {
			reason = lastExit
		}
		if reason == "" {
			reason = "Failed"
		}
		if lastExit == "" {
			lastExit = reason
		}
		return model.PodModeFailing, reason, lastExit, restarts
	}

	if p.Metadata.DeletionTimestamp != "" {
		return model.PodModeStarting, "Terminating", lastExit, restarts
	}

	if startingReason != "" {
		return model.PodModeStarting, startingReason, lastExit, restarts
	}

	if p.Status.Phase == "Pending" {
		for _, cond := range p.Status.Conditions {
			if cond.Type == "PodScheduled" && cond.Status == "False" && cond.Reason != "" {
				return model.PodModeStarting, cond.Reason, lastExit, restarts
			}
		}
		return model.PodModeStarting, "Pending", lastExit, restarts
	}

	for _, cond := range p.Status.Conditions {
		if cond.Type == "Ready" && cond.Status == "True" {
			return model.PodModeReady, "Ready", lastExit, restarts
		}
	}

	if p.Status.Phase == "Running" {
		return model.PodModeStarting, "NotReady", lastExit, restarts
	}

	fallback := p.Status.Phase
	if fallback == "" {
		fallback = "Unknown"
	}
	return model.PodModeStarting, fallback, lastExit, restarts
}

func parseContainers(kp kubePod) (
	containers []model.ContainerInfo,
	readyCount int,
	totalCPUReq, totalCPULim, totalMemReq, totalMemLim *int64,
) {
	statusByName := make(map[string]kubeContainerStatus, len(kp.Status.ContainerStatuses)+len(kp.Status.InitContainerStatuses))
	for _, cs := range kp.Status.InitContainerStatuses {
		statusByName[cs.Name] = cs
	}
	for _, cs := range kp.Status.ContainerStatuses {
		statusByName[cs.Name] = cs
	}

	var sumCPUReq, sumCPULim, sumMemReq, sumMemLim int64
	var hasCPUReq, hasCPULim, hasMemReq, hasMemLim bool

	appendContainer := func(name, image string, portNums []int, reqs, lims map[string]string) {
		cs := statusByName[name]
		if cs.Ready {
			readyCount++
		}

		cState := "Running"
		switch {
		case cs.State.Waiting != nil && cs.State.Waiting.Reason != "":
			cState = cs.State.Waiting.Reason
		case cs.State.Terminated != nil:
			cState = formatTerminated(cs.State.Terminated)
			if cState == "" {
				cState = "Terminated"
			}
		case cs.State.Running != nil:
			cState = "Running"
		case !cs.Ready:
			cState = "Pending"
		}

		ports := make([]int, 0, len(portNums))
		seenPort := make(map[int]struct{})
		for _, pt := range portNums {
			if pt > 0 {
				if _, ok := seenPort[pt]; !ok {
					seenPort[pt] = struct{}{}
					ports = append(ports, pt)
				}
			}
		}

		var cCPUReq, cCPULim, cMemReq, cMemLim *int64
		if raw := reqs["cpu"]; raw != "" {
			if v, err := ParseCPUMilli(raw); err == nil {
				cCPUReq = &v
				sumCPUReq += v
				hasCPUReq = true
			}
		}
		if raw := lims["cpu"]; raw != "" {
			if v, err := ParseCPUMilli(raw); err == nil {
				cCPULim = &v
				sumCPULim += v
				hasCPULim = true
			}
		}
		if raw := reqs["memory"]; raw != "" {
			if v, err := ParseMemBytes(raw); err == nil {
				cMemReq = &v
				sumMemReq += v
				hasMemReq = true
			}
		}
		if raw := lims["memory"]; raw != "" {
			if v, err := ParseMemBytes(raw); err == nil {
				cMemLim = &v
				sumMemLim += v
				hasMemLim = true
			}
		}

		containers = append(containers, model.ContainerInfo{
			Name:            name,
			Image:           image,
			Ready:           cs.Ready,
			State:           cState,
			Restarts:        cs.RestartCount,
			Ports:           ports,
			CPURequestMilli: cCPUReq,
			CPULimitMilli:   cCPULim,
			MemRequestBytes: cMemReq,
			MemLimitBytes:   cMemLim,
		})
	}

	for _, c := range kp.Spec.Containers {
		ports := make([]int, 0, len(c.Ports))
		for _, pt := range c.Ports {
			ports = append(ports, pt.ContainerPort)
		}
		appendContainer(c.Name, c.Image, ports, c.Resources.Requests, c.Resources.Limits)
	}
	for _, ic := range kp.Spec.InitContainers {
		if ic.RestartPolicy != "Always" {
			continue
		}
		ports := make([]int, 0, len(ic.Ports))
		for _, pt := range ic.Ports {
			ports = append(ports, pt.ContainerPort)
		}
		appendContainer(ic.Name, ic.Image, ports, ic.Resources.Requests, ic.Resources.Limits)
	}

	if hasCPUReq {
		totalCPUReq = &sumCPUReq
	}
	if hasCPULim {
		totalCPULim = &sumCPULim
	}
	if hasMemReq {
		totalMemReq = &sumMemReq
	}
	if hasMemLim {
		totalMemLim = &sumMemLim
	}
	return containers, readyCount, totalCPUReq, totalCPULim, totalMemReq, totalMemLim
}

func parseVolumes(kp kubePod) ([]model.VolumeRef, bool) {
	var vols []model.VolumeRef
	hasStorage := false
	for _, v := range kp.Spec.Volumes {
		switch {
		case v.PersistentVolumeClaim != nil:
			hasStorage = true
			vols = append(vols, model.VolumeRef{Kind: "pvc", Name: v.PersistentVolumeClaim.ClaimName})
		case v.ConfigMap != nil:
			vols = append(vols, model.VolumeRef{Kind: "configMap", Name: v.ConfigMap.Name})
		case v.Secret != nil:
			vols = append(vols, model.VolumeRef{Kind: "secret", Name: v.Secret.SecretName})
		case v.HostPath != nil:
			vols = append(vols, model.VolumeRef{Kind: "hostPath", Name: v.HostPath.Path})
		}
	}
	return vols, hasStorage
}

func resolveOwner(kp kubePod) (string, string) {
	if len(kp.Metadata.OwnerReferences) == 0 {
		return "", ""
	}
	ref := kp.Metadata.OwnerReferences[0]
	if ref.Kind == "ReplicaSet" {
		// Standard Deployment ReplicaSet names end with a 6-10 char pod-template-hash.
		if idx := strings.LastIndex(ref.Name, "-"); idx > 0 {
			suffix := ref.Name[idx+1:]
			if len(suffix) >= 6 && len(suffix) <= 10 && isHexOrAlnum(suffix) {
				return "Deployment", ref.Name[:idx]
			}
		}
	}
	return ref.Kind, ref.Name
}

func deriveShortName(podName, ownerKind, ownerName string) string {
	if ownerName != "" && ownerKind != "Node" {
		return ownerName
	}
	parts := strings.Split(podName, "-")
	if len(parts) >= 3 && len(parts[len(parts)-1]) == 5 {
		return strings.Join(parts[:len(parts)-2], "-")
	}
	if len(parts) >= 2 && len(parts[len(parts)-1]) == 5 {
		return strings.Join(parts[:len(parts)-1], "-")
	}
	return podName
}

func isHexOrAlnum(s string) bool {
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'z')) {
			return false
		}
	}
	return true
}

func extractNodeRoles(labels map[string]string) []string {
	var roles []string
	for k := range labels {
		if strings.HasPrefix(k, "node-role.kubernetes.io/") {
			role := strings.TrimPrefix(k, "node-role.kubernetes.io/")
			if role != "" {
				roles = append(roles, role)
			}
		}
	}
	sort.Strings(roles)
	return roles
}

func parseAgeSec(ts string, now time.Time) int64 {
	if ts == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return 0
	}
	sec := int64(now.Sub(t).Seconds())
	if sec < 0 {
		return 0
	}
	return sec
}

func formatTerminated(t *kubeTerminatedState) string {
	if t == nil {
		return ""
	}
	if t.Reason != "" {
		return t.Reason
	}
	if t.ExitCode != 0 {
		return fmt.Sprintf("Exit %d", t.ExitCode)
	}
	return ""
}

func isFailureWaitingReason(reason string) bool {
	switch reason {
	case "CrashLoopBackOff",
		"ImagePullBackOff",
		"ErrImagePull",
		"CreateContainerConfigError",
		"CreateContainerError",
		"InvalidImageName",
		"RunContainerError",
		"OOMKilled",
		"StartError",
		"PreStartHookError",
		"ContainerStatusUnknown":
		return true
	}
	lower := strings.ToLower(reason)
	return strings.Contains(lower, "error") ||
		strings.Contains(lower, "backoff") ||
		strings.Contains(lower, "fail") ||
		strings.Contains(lower, "oom")
}

func resourceQuantity(alloc, capMap map[string]string, key string) string {
	if v := alloc[key]; v != "" {
		return v
	}
	return capMap[key]
}

func detectDistro(version string, labels map[string]string) string {
	lower := strings.ToLower(version)
	switch {
	case strings.Contains(lower, "k3s"):
		return "K3s"
	case strings.Contains(lower, "rke2"):
		return "RKE2"
	case strings.Contains(lower, "eks"):
		return "EKS"
	case strings.Contains(lower, "gke"):
		return "GKE"
	}
	if inst := strings.ToLower(labels["beta.kubernetes.io/instance-type"]); inst == "k3s" {
		return "K3s"
	}
	return "K8s"
}
