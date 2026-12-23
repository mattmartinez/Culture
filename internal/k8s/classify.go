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
		Name   string            `json:"name"`
		UID    string            `json:"uid"`
		Labels map[string]string `json:"labels"`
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
		Name              string `json:"name"`
		Namespace         string `json:"namespace"`
		UID               string `json:"uid"`
		DeletionTimestamp string `json:"deletionTimestamp"`
	} `json:"metadata"`
	Spec struct {
		NodeName string `json:"nodeName"`
	} `json:"spec"`
	Status struct {
		Phase      string `json:"phase"`
		Reason     string `json:"reason"`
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
	Name         string              `json:"name"`
	Ready        bool                `json:"ready"`
	RestartCount int                 `json:"restartCount"`
	State        kubeContainerState  `json:"state"`
	LastState    kubeContainerState  `json:"lastState"`
}

type kubeContainerState struct {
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

		var cpuPct, memPct *int
		if usage, ok := nodeMetrics[kn.Metadata.Name]; ok {
			if usage.hasCPU && allocCPU != "" {
				if capCPU, err := ParseCPUMilli(allocCPU); err == nil && capCPU > 0 {
					pct := int(math.Round(float64(usage.cpuMilli) / float64(capCPU) * 100))
					if pct > 100 {
						pct = 100
					}
					cpuPct = &pct
				}
			}
			if usage.hasMem && allocMem != "" {
				if capMem, err := ParseMemBytes(allocMem); err == nil && capMem > 0 {
					pct := int(math.Round(float64(usage.memBytes) / float64(capMem) * 100))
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
			ID:         id,
			Name:       kn.Metadata.Name,
			Ready:      ready,
			Status:     status,
			CPUPercent: cpuPct,
			MemPercent: memPct,
			Pods:       []model.PodInfo{},
		}
		nodesByName[kn.Metadata.Name] = ni
		nodeList = append(nodeList, ni)
	}

	var unscheduled []model.PodInfo
	totalReady := 0
	totalPods := 0
	notReady := 0

	for _, kp := range pl.Items {
		// Finished CronJob and Job pods are no longer active workloads.
		if kp.Status.Phase == "Succeeded" {
			continue
		}

		mode, status, lastExit, restarts := ClassifyPod(kp)
		key := kp.Metadata.Namespace + "/" + kp.Metadata.Name

		var cpuPtr, memPtr *int64
		if usage, ok := podMetrics[key]; ok && mode != model.PodModeStarting {
			if usage.hasCPU {
				v := usage.cpuMilli
				cpuPtr = &v
			}
			if usage.hasMem {
				v := usage.memBytes
				memPtr = &v
			}
		} else if usage, ok := podMetrics[key]; ok {
			// Starting pods only show metrics when metrics-server actually has a sample.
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

		nodeName := kp.Spec.NodeName
		if nodeName == "" {
			nodeName = "unscheduled"
		}

		pi := model.PodInfo{
			ID:       id,
			Name:     kp.Metadata.Name,
			NS:       kp.Metadata.Namespace,
			NodeName: nodeName,
			Mode:     mode,
			Status:   status,
			LastExit: lastExit,
			CPUMilli: cpuPtr,
			MemBytes: memPtr,
			Restarts: restarts,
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

	return &model.ClusterSnapshot{
		Source:        "live",
		ContextID:     contextID,
		ClusterName:   clusterName,
		Distro:        distro,
		NodeCount:     realNodeCount,
		PodsReady:     totalReady,
		PodsTotal:     totalPods,
		NotReadyCount: notReady,
		MetricsReady:  metricsReady,
		UpdatedAt:     time.Now().UTC(),
		Nodes:         finalNodes,
	}, nil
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
