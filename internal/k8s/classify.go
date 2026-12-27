package k8s

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

type kubeList[T any] struct {
	Metadata struct {
		ResourceVersion string `json:"resourceVersion"`
		Continue        string `json:"continue"`
	} `json:"metadata"`
	Items []T `json:"items"`
}

// kubeObject is the part that every Kubernetes object has.
type kubeObject struct {
	Metadata struct {
		Name              string            `json:"name"`
		Namespace         string            `json:"namespace"`
		UID               string            `json:"uid"`
		ResourceVersion   string            `json:"resourceVersion"`
		CreationTimestamp string            `json:"creationTimestamp"`
		DeletionTimestamp string            `json:"deletionTimestamp"`
		Labels            map[string]string `json:"labels"`
		Annotations       struct {
			Revision           string `json:"deployment.kubernetes.io/revision"`
			TemplateGeneration string `json:"deprecated.daemonset.template.generation"`
		} `json:"annotations"`
		OwnerReferences []kubeOwner `json:"ownerReferences"`
	} `json:"metadata"`
}

type kubeOwner struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

func (o kubeObject) key() string     { return o.Metadata.Namespace + "/" + o.Metadata.Name }
func (o kubeObject) version() string { return o.Metadata.ResourceVersion }

// creator names the object that created this one, such as "ReplicaSet/shop/web-7d4b9c".
func (o kubeObject) creator() string {
	if len(o.Metadata.OwnerReferences) == 0 {
		return ""
	}
	ref := o.Metadata.OwnerReferences[0]
	return ref.Kind + "/" + o.Metadata.Namespace + "/" + ref.Name
}

type kubeCondition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Reason             string `json:"reason"`
	Message            string `json:"message"`
	LastTransitionTime string `json:"lastTransitionTime"`
}

type kubeTaint struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Effect string `json:"effect"`
}

type kubeToleration struct {
	Key      string `json:"key"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
	Effect   string `json:"effect"`
}

type kubeNode struct {
	kubeObject
	Spec struct {
		Unschedulable bool        `json:"unschedulable"`
		Taints        []kubeTaint `json:"taints"`
	} `json:"spec"`
	Status struct {
		Allocatable map[string]string `json:"allocatable"`
		Capacity    map[string]string `json:"capacity"`
		Conditions  []kubeCondition   `json:"conditions"`
		NodeInfo    struct {
			KubeletVersion string `json:"kubeletVersion"`
		} `json:"nodeInfo"`
	} `json:"status"`
}

type kubePodSpec struct {
	NodeName       string            `json:"nodeName"`
	NodeSelector   map[string]string `json:"nodeSelector"`
	Tolerations    []kubeToleration  `json:"tolerations"`
	InitContainers []kubeContainer   `json:"initContainers"`
	Containers     []kubeContainer   `json:"containers"`
	Volumes        []struct {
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
}

type kubePod struct {
	kubeObject
	Spec   kubePodSpec `json:"spec"`
	Status struct {
		Phase                 string                `json:"phase"`
		Reason                string                `json:"reason"`
		PodIP                 string                `json:"podIP"`
		QOSClass              string                `json:"qosClass"`
		Conditions            []kubeCondition       `json:"conditions"`
		InitContainerStatuses []kubeContainerStatus `json:"initContainerStatuses"`
		ContainerStatuses     []kubeContainerStatus `json:"containerStatuses"`
	} `json:"status"`

	lineage lineage
	absence *absence // Set for a pod that does not exist.
}

type kubeContainer struct {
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
}

type kubeContainerStatus struct {
	Name         string             `json:"name"`
	Ready        bool               `json:"ready"`
	RestartCount int                `json:"restartCount"`
	State        kubeContainerState `json:"state"`
	LastState    kubeContainerState `json:"lastState"`
}

type kubeContainerState struct {
	Running    *kubeRunningState    `json:"running,omitempty"`
	Waiting    *kubeWaitingState    `json:"waiting,omitempty"`
	Terminated *kubeTerminatedState `json:"terminated,omitempty"`
}

type kubeRunningState struct {
	StartedAt string `json:"startedAt"`
}

type kubeWaitingState struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type kubeTerminatedState struct {
	ExitCode   int    `json:"exitCode"`
	Reason     string `json:"reason"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt"`
}

type kubeUsage struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}

type kubeNodeMetrics struct {
	kubeObject
	Usage kubeUsage `json:"usage"`
}

type kubePodMetrics struct {
	kubeObject
	Containers []struct {
		Name  string    `json:"name"`
		Usage kubeUsage `json:"usage"`
	} `json:"containers"`
}

// clusterObjects holds everything Culture reads from one cluster.
type clusterObjects struct {
	nodes        []kubeNode
	pods         []kubePod
	services     []kubeService
	ingresses    []kubeIngress
	volumeClaims []kubePVC
	certificates []kubeCert
	deployments  []kubeWorkload
	replicaSets  []kubeWorkload
	statefulSets []kubeWorkload
	daemonSets   []kubeWorkload
	jobs         []kubeWorkload
	cronJobs     []kubeCronJob
	nodeMetrics  []kubeNodeMetrics
	podMetrics   []kubePodMetrics
	metricsReady bool
	missing      []model.MissingSource
}

func (o clusterObjects) isUnread(source string) bool {
	return slices.ContainsFunc(o.missing, func(m model.MissingSource) bool { return m.Source == source })
}

type usage struct {
	cpuMilli *int64
	memBytes *int64
}

func (u *usage) add(k kubeUsage) {
	if v, err := ParseCPUMilli(k.CPU); err == nil {
		u.cpuMilli = addTo(u.cpuMilli, v)
	}
	if v, err := ParseMemBytes(k.Memory); err == nil {
		u.memBytes = addTo(u.memBytes, v)
	}
}

func addTo(sum *int64, v int64) *int64 {
	if sum != nil {
		v += *sum
	}
	return &v
}

// buildSnapshot turns the objects read from one cluster into what the page draws.
func buildSnapshot(contextID, clusterName string, objs clusterObjects, now time.Time) *model.ClusterSnapshot {
	nodeUsage := make(map[string]usage, len(objs.nodeMetrics))
	for _, m := range objs.nodeMetrics {
		var u usage
		u.add(m.Usage)
		nodeUsage[m.Metadata.Name] = u
	}
	podUsage := make(map[string]usage, len(objs.podMetrics))
	for _, m := range objs.podMetrics {
		var u usage
		for _, c := range m.Containers {
			u.add(c.Usage)
		}
		podUsage[m.Metadata.Namespace+"/"+m.Metadata.Name] = u
	}

	snap := &model.ClusterSnapshot{
		Source:       "live",
		ContextID:    contextID,
		ClusterName:  firstNonEmpty(clusterName, contextID),
		NodeCount:    len(objs.nodes),
		MetricsReady: objs.metricsReady,
		Missing:      objs.missing,
		UpdatedAt:    now,
		CronJobs:     describeCronJobs(objs, now),
	}

	nodesByName := make(map[string]*model.NodeInfo, len(objs.nodes))
	nodeList := make([]*model.NodeInfo, 0, len(objs.nodes))
	addNode := func(n *model.NodeInfo) *model.NodeInfo {
		nodesByName[n.Name] = n
		nodeList = append(nodeList, n)
		return n
	}
	for _, kn := range objs.nodes {
		if snap.Distro == "" && kn.Status.NodeInfo.KubeletVersion != "" {
			snap.Distro = detectDistro(kn.Status.NodeInfo.KubeletVersion, kn.Metadata.Labels)
		}
		addNode(describeNode(kn, nodeUsage[kn.Metadata.Name]))
	}

	owners := findLineages(objs)
	for i := range objs.pods {
		objs.pods[i].lineage = owners.of(objs.pods[i])
	}
	replaced := replacedPods(objs, now)
	addressed := addressedServices(objs.services)
	rawByID := make(map[string]kubePod, len(objs.pods))
	for _, kp := range objs.pods {
		if kp.Status.Phase == "Succeeded" || replaced[podID(kp)] || isIdleLoadBalancerHelper(kp, addressed) {
			continue
		}
		pod := describePod(kp, podUsage[kp.Metadata.Namespace+"/"+kp.Metadata.Name], now)
		rawByID[pod.ID] = kp

		node := nodesByName[pod.NodeName]
		if node == nil && kp.Spec.NodeName == "" {
			node = addNode(&model.NodeInfo{ID: "node:unscheduled", Name: "unscheduled", Status: "Pending", VirtualGroup: true})
		} else if node == nil {
			node = addNode(&model.NodeInfo{ID: "node:" + pod.NodeName, Name: pod.NodeName, Status: "NotReady"})
			snap.NodeCount++
		}
		if pod.CPURequestMilli != nil && pod.Absence == nil {
			node.ReqCPUMilli += *pod.CPURequestMilli
		}
		if pod.MemRequestBytes != nil && pod.Absence == nil {
			node.ReqMemBytes += *pod.MemRequestBytes
		}
		switch pod.Mode {
		case model.PodModeTerminating:
		case model.PodModeReady:
			node.PodsReady++
			node.PodsTotal++
		default:
			node.PodsTotal++
			snap.NotReadyCount++
		}
		node.Pods = append(node.Pods, pod)
	}

	snap.Nodes = make([]model.NodeInfo, 0, len(nodeList))
	for _, n := range nodeList {
		if n.Pods == nil {
			n.Pods = []model.PodInfo{}
		}
		snap.PodsReady += n.PodsReady
		snap.PodsTotal += n.PodsTotal
		snap.Nodes = append(snap.Nodes, *n)
	}
	snap.Sort()

	var records []podRecord
	for i := range snap.Nodes {
		pods := snap.Nodes[i].Pods
		for j := range pods {
			records = append(records, podRecord{pod: &pods[j], raw: rawByID[pods[j].ID]})
		}
	}
	attachTopology(snap, records, objs)
	return snap
}

func describeNode(kn kubeNode, used usage) *model.NodeInfo {
	ready := findCondition(kn.Status.Conditions, "Ready").Status == "True"
	status := "NotReady"
	if ready {
		status = "Ready"
	}
	if kn.Spec.Unschedulable {
		status += ",SchedulingDisabled"
	}

	var allocatable usage
	allocatable.add(kubeUsage{
		CPU:    resourceQuantity(kn.Status.Allocatable, kn.Status.Capacity, "cpu"),
		Memory: resourceQuantity(kn.Status.Allocatable, kn.Status.Capacity, "memory"),
	})

	return &model.NodeInfo{
		ID:             firstNonEmpty(kn.Metadata.UID, "node:"+kn.Metadata.Name),
		Name:           kn.Metadata.Name,
		Ready:          ready,
		Status:         status,
		Warnings:       nodeWarnings(kn),
		KubeletVersion: kn.Status.NodeInfo.KubeletVersion,
		Roles:          extractNodeRoles(kn.Metadata.Labels),
		CreatedAt:      parseTime(kn.Metadata.CreationTimestamp),
		CPUPercent:     model.Percent(used.cpuMilli, allocatable.cpuMilli),
		MemPercent:     model.Percent(used.memBytes, allocatable.memBytes),
		AllocCPUMilli:  allocatable.cpuMilli,
		AllocMemBytes:  allocatable.memBytes,
		UsedCPUMilli:   used.cpuMilli,
		UsedMemBytes:   used.memBytes,
	}
}

func describePod(kp kubePod, used usage, now time.Time) model.PodInfo {
	health := classifyPod(kp, now)
	containers, requests, limits := parseContainers(kp)
	vols, hasStorage := parseVolumes(kp)
	owner := kp.lineage
	name := firstNonEmpty(kp.Metadata.Name, owner.name)
	var missing *model.Absence
	if kp.absence != nil {
		missing = &kp.absence.Absence
	}
	readyCount, count := 0, 0
	for _, c := range containers {
		if c.Setup {
			continue
		}
		count++
		if c.Ready {
			readyCount++
		}
	}
	return model.PodInfo{
		ID:              podID(kp),
		Name:            name,
		ShortName:       deriveShortName(name, owner.kind, owner.name),
		NS:              kp.Metadata.Namespace,
		NodeName:        firstNonEmpty(kp.Spec.NodeName, "unscheduled"),
		Mode:            health.mode,
		Status:          health.status,
		LastExit:        health.lastExit,
		CPUMilli:        used.cpuMilli,
		MemBytes:        used.memBytes,
		CPURequestMilli: requests.cpuMilli,
		CPULimitMilli:   limits.cpuMilli,
		MemRequestBytes: requests.memBytes,
		MemLimitBytes:   limits.memBytes,
		Restarts:        health.restarts,
		LastRestartAt:   health.lastRestartAt,
		CreatedAt:       parseTime(kp.Metadata.CreationTimestamp),
		PodIP:           kp.Status.PodIP,
		OwnerKind:       owner.kind,
		OwnerName:       owner.name,
		Wanted:          owner.wanted,
		Revision:        firstNonEmpty(kp.Metadata.Labels["pod-template-hash"], kp.Metadata.Labels["controller-revision-hash"]),
		Outdated:        owner.isOutdated(kp),
		Absence:         missing,
		QoSClass:        kp.Status.QOSClass,
		ReadyContainers: readyCount,
		ContainerCount:  count,
		HasStorage:      hasStorage,
		Containers:      containers,
		Volumes:         vols,
	}
}

func podID(kp kubePod) string {
	return firstNonEmpty(kp.Metadata.UID, "pod:"+kp.Metadata.Namespace+"/"+kp.Metadata.Name)
}

// parseContainers lists the containers that stay running, and adds up what they request and may use.
// Setup containers are on the list only until they finish.
func parseContainers(kp kubePod) (containers []model.ContainerInfo, requests, limits usage) {
	statusByName := make(map[string]kubeContainerStatus)
	for _, cs := range slices.Concat(kp.Status.InitContainerStatuses, kp.Status.ContainerStatuses) {
		statusByName[cs.Name] = cs
	}

	listed := slices.Clone(kp.Spec.Containers)
	isSetup := make(map[string]bool)
	for _, c := range kp.Spec.InitContainers {
		isSetup[c.Name] = c.RestartPolicy != "Always"
		if !isSetup[c.Name] || isSettingUp(kp) {
			listed = append(listed, c)
		}
	}
	for _, c := range listed {
		cs := statusByName[c.Name]
		request := kubeUsage{CPU: c.Resources.Requests["cpu"], Memory: c.Resources.Requests["memory"]}
		limit := kubeUsage{CPU: c.Resources.Limits["cpu"], Memory: c.Resources.Limits["memory"]}
		if !isSetup[c.Name] {
			requests.add(request)
			limits.add(limit)
		}

		var own, ownLimit usage
		own.add(request)
		ownLimit.add(limit)
		var startedAt time.Time
		if cs.State.Running != nil {
			startedAt = parseTime(cs.State.Running.StartedAt)
		}
		lastRun, earlierRun := describeRuns(cs)
		state := containerState(cs)
		if kp.absence != nil {
			state = "Missing"
		}
		containers = append(containers, model.ContainerInfo{
			Name:            c.Name,
			Image:           c.Image,
			Setup:           isSetup[c.Name],
			Ready:           cs.Ready,
			State:           state,
			Restarts:        cs.RestartCount,
			StartedAt:       startedAt,
			LastRun:         lastRun,
			EarlierRun:      earlierRun,
			Ports:           containerPorts(c),
			CPURequestMilli: own.cpuMilli,
			CPULimitMilli:   ownLimit.cpuMilli,
			MemRequestBytes: own.memBytes,
			MemLimitBytes:   ownLimit.memBytes,
		})
	}
	return containers, requests, limits
}

func containerState(cs kubeContainerStatus) string {
	switch {
	case cs.State.Waiting != nil && cs.State.Waiting.Reason != "":
		return cs.State.Waiting.Reason
	case cs.State.Terminated != nil:
		return firstNonEmpty(formatTerminated(cs.State.Terminated), "Terminated")
	case cs.State.Running == nil && !cs.Ready:
		return "Pending"
	}
	return "Running"
}

func containerPorts(c kubeContainer) []int {
	var ports []int
	for _, p := range c.Ports {
		if p.ContainerPort > 0 && !slices.Contains(ports, p.ContainerPort) {
			ports = append(ports, p.ContainerPort)
		}
	}
	return ports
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
