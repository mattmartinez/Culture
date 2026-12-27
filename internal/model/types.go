package model

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// PodMode matches Culture's five visual health states.
type PodMode int

const (
	PodModeReady       PodMode = 0
	PodModeStarting    PodMode = 1
	PodModeFailing     PodMode = 2
	PodModeTerminating PodMode = 3
	PodModeMissing     PodMode = 4 // Its workload wants this pod, and it does not exist.
)

// ContextInfo describes a selectable cluster context.
type ContextInfo struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Cluster string `json:"cluster"`
	Server  string `json:"-"` // Tells apart two clusters that share a context name.
	Current bool   `json:"current,omitempty"`
}

// ContainerInfo summarizes one container inside a pod spec and status.
type ContainerInfo struct {
	Name            string    `json:"name"`
	Image           string    `json:"image"`
	Setup           bool      `json:"setup,omitempty"` // Must finish before the other containers start.
	Ready           bool      `json:"ready"`
	State           string    `json:"state"`
	Restarts        int       `json:"restarts"`
	StartedAt       time.Time `json:"startedAt,omitzero"`   // Set while the container runs.
	LastRun         *RunEnd   `json:"lastRun,omitempty"`    // How the newest run ended, when none is in progress.
	EarlierRun      *RunEnd   `json:"earlierRun,omitempty"` // How the run before the newest one ended.
	Ports           []int     `json:"ports,omitempty"`
	CPURequestMilli *int64    `json:"cpuRequestMilli,omitempty"`
	CPULimitMilli   *int64    `json:"cpuLimitMilli,omitempty"`
	MemRequestBytes *int64    `json:"memRequestBytes,omitempty"`
	MemLimitBytes   *int64    `json:"memLimitBytes,omitempty"`
}

// RunEnd describes how one run of a container ended.
type RunEnd struct {
	Reason    string    `json:"reason,omitempty"` // OOMKilled, Error, Completed, or Unknown after a node failure.
	ExitCode  int       `json:"exitCode"`
	StartedAt time.Time `json:"startedAt,omitzero"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
}

// VolumeRef describes a mounted volume attached to a pod.
type VolumeRef struct {
	Kind         string `json:"kind"` // pvc, configMap, secret, hostPath
	Name         string `json:"name"`
	Capacity     string `json:"capacity,omitempty"`
	StorageClass string `json:"storageClass,omitempty"`
}

// ServiceRef describes a Kubernetes Service routing to a pod.
type ServiceRef struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	ClusterIP  string   `json:"clusterIp,omitempty"`
	ExternalIP string   `json:"externalIp,omitempty"`
	Ports      []string `json:"ports,omitempty"`
}

// IngressRef describes an Ingress route pointing to a pod.
type IngressRef struct {
	Name       string `json:"name"`
	Host       string `json:"host"`
	TLS        bool   `json:"tls"`
	SecretName string `json:"secretName,omitempty"`
}

// CertRef describes a cert-manager Certificate associated with a pod.
type CertRef struct {
	Name       string `json:"name"`
	SecretName string `json:"secretName"`
	Ready      bool   `json:"ready"`
}

// TopologyEdge connects two related pods with a verified cluster relationship.
// A run edge starts at a scheduled job and ends at its pod.
type TopologyEdge struct {
	FromPodID string `json:"fromPodId"`
	ToPodID   string `json:"toPodId"`
	Kind      string `json:"kind"` // ingress, loadbalancer, tls, storage, service, sibling, run
	Label     string `json:"label"`
}

// Absence tells why a pod that should exist does not.
type Absence struct {
	Reason      string    `json:"reason,omitempty"` // Only a ReplicaSet and a Job state it. The others tell it in events.
	Since       time.Time `json:"since,omitzero"`   // Known only together with a reason.
	CreatorKind string    `json:"creatorKind"`      // The object that should create the pod.
	CreatorName string    `json:"creatorName"`
}

// PodInfo represents one active or missing pod rendered inside a node membrane.
type PodInfo struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	ShortName       string          `json:"shortName"`
	NS              string          `json:"ns"`
	NodeName        string          `json:"nodeName"`
	Mode            PodMode         `json:"mode"`
	Status          string          `json:"status"`
	LastExit        string          `json:"lastExit,omitempty"`
	CPUMilli        *int64          `json:"cpuMilli"`
	MemBytes        *int64          `json:"memBytes"`
	CPURequestMilli *int64          `json:"cpuRequestMilli,omitempty"`
	CPULimitMilli   *int64          `json:"cpuLimitMilli,omitempty"`
	MemRequestBytes *int64          `json:"memRequestBytes,omitempty"`
	MemLimitBytes   *int64          `json:"memLimitBytes,omitempty"`
	Restarts        int             `json:"restarts"`
	LastRestartAt   time.Time       `json:"lastRestartAt,omitzero"`
	CreatedAt       time.Time       `json:"createdAt,omitzero"`
	PodIP           string          `json:"podIp,omitempty"`
	OwnerKind       string          `json:"ownerKind,omitempty"`
	OwnerName       string          `json:"ownerName,omitempty"`
	Wanted          int             `json:"wanted,omitempty"`   // How many copies the owner should have.
	Revision        string          `json:"revision,omitempty"` // Changes when the owner gets a new version.
	Outdated        bool            `json:"outdated,omitempty"` // The owner has a newer version than this pod.
	Absence         *Absence        `json:"absence,omitempty"`  // Set for a missing pod.
	QoSClass        string          `json:"qosClass,omitempty"`
	ReadyContainers int             `json:"readyContainers"`
	ContainerCount  int             `json:"containerCount"`
	HasIngress      bool            `json:"hasIngress,omitempty"`
	HasLoadBalancer bool            `json:"hasLoadBalancer,omitempty"`
	HasStorage      bool            `json:"hasStorage,omitempty"`
	Containers      []ContainerInfo `json:"containers,omitempty"`
	Volumes         []VolumeRef     `json:"volumes,omitempty"`
	Services        []ServiceRef    `json:"services,omitempty"`
	Ingresses       []IngressRef    `json:"ingresses,omitempty"`
	Certificates    []CertRef       `json:"certificates,omitempty"`
	CPUHistory      []int64         `json:"cpuHistory,omitempty"`
	MemHistory      []int64         `json:"memHistory,omitempty"`
}

// NodeInfo represents one Kubernetes node rendered as a membrane.
type NodeInfo struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Ready          bool      `json:"ready"`
	Status         string    `json:"status"`
	Warnings       []string  `json:"warnings,omitempty"` // DiskPressure, MemoryPressure, PIDPressure, NetworkUnavailable
	KubeletVersion string    `json:"kubeletVersion,omitempty"`
	Roles          []string  `json:"roles,omitempty"`
	CreatedAt      time.Time `json:"createdAt,omitzero"`
	CPUPercent     *int      `json:"cpuPercent"`
	MemPercent     *int      `json:"memPercent"`
	AllocCPUMilli  *int64    `json:"allocCpuMilli,omitempty"`
	AllocMemBytes  *int64    `json:"allocMemBytes,omitempty"`
	UsedCPUMilli   *int64    `json:"usedCpuMilli,omitempty"`
	UsedMemBytes   *int64    `json:"usedMemBytes,omitempty"`
	ReqCPUMilli    int64     `json:"reqCpuMilli,omitempty"`
	ReqMemBytes    int64     `json:"reqMemBytes,omitempty"`
	PodsReady      int       `json:"podsReady"`
	PodsTotal      int       `json:"podsTotal"`
	VirtualGroup   bool      `json:"virtualGroup,omitempty"`
	CPUHistory     []int64   `json:"cpuHistory,omitempty"`
	MemHistory     []int64   `json:"memHistory,omitempty"`
	Pods           []PodInfo `json:"pods"`
}

// CronJobInfo describes a scheduled job. The pod of a run appears on its node like any other.
type CronJobInfo struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	NS            string    `json:"ns"`
	Schedule      string    `json:"schedule"`
	TimeZone      string    `json:"timeZone,omitempty"` // Empty for the time zone of the cluster.
	Status        string    `json:"status"`
	Failing       bool      `json:"failing,omitempty"` // The newest finished run failed, or a run can't start.
	Running       bool      `json:"running,omitempty"`
	Suspended     bool      `json:"suspended,omitempty"`
	CreatedAt     time.Time `json:"createdAt,omitzero"`
	LastRunAt     time.Time `json:"lastRunAt,omitzero"`
	LastSuccessAt time.Time `json:"lastSuccessAt,omitzero"`
	Runs          []JobRun  `json:"runs,omitempty"` // The newest ones that Kubernetes still knows, newest first.
}

// JobRun is one run of a scheduled job.
type JobRun struct {
	Name      string    `json:"name"`
	Status    string    `json:"status"` // Running, Succeeded, or why it failed
	Failed    bool      `json:"failed,omitempty"`
	StartedAt time.Time `json:"startedAt,omitzero"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
}

// MissingSource names a resource that Culture could not read, and why.
type MissingSource struct {
	Source string `json:"source"`
	Reason string `json:"reason"`
}

// ClusterSnapshot is the complete state of one cluster at a point in time.
// Its pod counts leave out terminating pods and include missing ones.
type ClusterSnapshot struct {
	Source        string          `json:"source"` // "live" or "simulation"
	ContextID     string          `json:"contextId"`
	ClusterName   string          `json:"clusterName"`
	Distro        string          `json:"distro,omitempty"`
	NodeCount     int             `json:"nodeCount"`
	PodsReady     int             `json:"podsReady"`
	PodsTotal     int             `json:"podsTotal"`
	NotReadyCount int             `json:"notReadyCount"`
	MetricsReady  bool            `json:"metricsReady"`
	Missing       []MissingSource `json:"missing,omitempty"`
	UpdatedAt     time.Time       `json:"updatedAt"`
	MarkCount     int             `json:"markCount,omitempty"` // Grows with every new mark in the recording.
	Nodes         []NodeInfo      `json:"nodes"`
	CronJobs      []CronJobInfo   `json:"cronJobs,omitempty"`
	Edges         []TopologyEdge  `json:"edges,omitempty"`
}

// Sort puts the nodes with the most pods first, and the pods that wait for a node last.
func (s *ClusterSnapshot) Sort() {
	for _, n := range s.Nodes {
		slices.SortFunc(n.Pods, func(a, b PodInfo) int { return cmp.Or(cmp.Compare(a.NS, b.NS), cmp.Compare(a.Name, b.Name)) })
	}
	slices.SortFunc(s.Nodes, func(a, b NodeInfo) int {
		if a.VirtualGroup != b.VirtualGroup {
			if a.VirtualGroup {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(b.PodsTotal, a.PodsTotal), cmp.Compare(a.Name, b.Name))
	})
	slices.SortFunc(s.CronJobs, func(a, b CronJobInfo) int { return cmp.Or(cmp.Compare(a.NS, b.NS), cmp.Compare(a.Name, b.Name)) })
}

// Percent returns nil when either number is unknown.
func Percent(used, total *int64) *int {
	if used == nil || total == nil || *total <= 0 {
		return nil
	}
	pct := min(100, int(math.Round(float64(*used)/float64(*total)*100)))
	return &pct
}

// EventInfo describes a recent Kubernetes Event for a pod or node.
type EventInfo struct {
	Type    string `json:"type"` // Normal or Warning
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Count   int    `json:"count"`
	AgeSec  int64  `json:"ageSec"`
}

// EventsPayload wraps fetched events for an object.
type EventsPayload struct {
	Events []EventInfo `json:"events"`
}

// LogQuery selects one part of a container's log.
type LogQuery struct {
	Namespace string
	Pod       string
	Container string
	Earlier   bool // Read the run before the newest one.
	FromStart bool // Read the first lines instead of the last ones.
}

// LogLine is one line of a container log. At is when the container printed it.
type LogLine struct {
	At   time.Time `json:"at,omitzero"`
	Text string    `json:"text"`
}

// LogPart holds up to a fixed number of log lines.
type LogPart struct {
	Lines []LogLine `json:"lines"`
	Cut   bool      `json:"cut"` // The log has more lines than these.
}

// BootstrapPayload is returned by /api/contexts on startup.
type BootstrapPayload struct {
	DefaultMode string        `json:"defaultMode"` // "live" or "simulation"
	Live        []ContextInfo `json:"live"`
	Simulation  []ContextInfo `json:"simulation"`
	LiveError   string        `json:"liveError,omitempty"`
	RefreshSec  float64       `json:"refreshSec"` // A live update arrives at least this often.
	Records     bool          `json:"records"`    // Live clusters have a timeline.
}

// Mark is one notable moment in the recording of a cluster.
type Mark struct {
	At     time.Time `json:"at"`
	SeenAt time.Time `json:"seenAt,omitzero"` // When the recording first shows it, if that is later.
	Kind   string    `json:"kind"`            // One of the Mark constants.
	ID     string    `json:"id,omitempty"`    // The pod, node, or scheduled job to select.
	Name   string    `json:"name,omitempty"`
	Text   string    `json:"text"`
}

const (
	MarkRestart = "restart" // A container started again.
	MarkFailure = "failure" // A pod began to fail.
	MarkNode    = "node"    // A node is in trouble.
	MarkContact = "contact" // The cluster stopped answering.
	MarkRollout = "rollout" // A workload got a new version.
	MarkOther   = "other"   // Something recovered, appeared, or left.
)

// Span is a stretch of time without gaps.
type Span struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// Timeline tells what the recording of a cluster holds.
type Timeline struct {
	Spans []Span `json:"spans"`
	Marks []Mark `json:"marks"`
}

// Problem tells why there is no new snapshot, and how old the last one is.
type Problem struct {
	Error  string   `json:"error"`
	AgeSec *float64 `json:"ageSec,omitempty"`
}
