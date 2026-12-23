package model

import "time"

// PodMode matches Culture's three visual health states.
type PodMode int

const (
	PodModeReady    PodMode = 0
	PodModeStarting PodMode = 1
	PodModeFailing  PodMode = 2
)

// ContextInfo describes a selectable cluster context.
type ContextInfo struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Cluster string `json:"cluster"`
	Current bool   `json:"current,omitempty"`
}

// ContainerInfo summarizes one container inside a pod spec and status.
type ContainerInfo struct {
	Name            string  `json:"name"`
	Image           string  `json:"image"`
	Ready           bool    `json:"ready"`
	State           string  `json:"state"`
	Restarts        int     `json:"restarts"`
	Ports           []int   `json:"ports,omitempty"`
	CPURequestMilli *int64  `json:"cpuRequestMilli,omitempty"`
	CPULimitMilli   *int64  `json:"cpuLimitMilli,omitempty"`
	MemRequestBytes *int64  `json:"memRequestBytes,omitempty"`
	MemLimitBytes   *int64  `json:"memLimitBytes,omitempty"`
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
type TopologyEdge struct {
	ID        string `json:"id"`
	FromPodID string `json:"fromPodId"`
	ToPodID   string `json:"toPodId"`
	Kind      string `json:"kind"` // ingress, loadbalancer, tls, storage, service, sibling
	Label     string `json:"label"`
}

// PodInfo represents one active pod rendered inside a node membrane.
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
	AgeSec          int64           `json:"ageSec"`
	PodIP           string          `json:"podIp,omitempty"`
	OwnerKind       string          `json:"ownerKind,omitempty"`
	OwnerName       string          `json:"ownerName,omitempty"`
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
	KubeletVersion string    `json:"kubeletVersion,omitempty"`
	Roles          []string  `json:"roles,omitempty"`
	AgeSec         int64     `json:"ageSec,omitempty"`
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

// ClusterSnapshot is the complete state of one cluster at a point in time.
type ClusterSnapshot struct {
	Source        string         `json:"source"` // "live" or "simulation"
	ContextID     string         `json:"contextId"`
	ClusterName   string         `json:"clusterName"`
	Distro        string         `json:"distro,omitempty"`
	NodeCount     int            `json:"nodeCount"`
	PodsReady     int            `json:"podsReady"`
	PodsTotal     int            `json:"podsTotal"`
	NotReadyCount int            `json:"notReadyCount"`
	MetricsReady  bool           `json:"metricsReady"`
	Error         string         `json:"error,omitempty"`
	UpdatedAt     time.Time      `json:"updatedAt"`
	Nodes         []NodeInfo     `json:"nodes"`
	Edges         []TopologyEdge `json:"edges,omitempty"`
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

// LogsPayload wraps fetched container log lines.
type LogsPayload struct {
	Container string   `json:"container"`
	Lines     []string `json:"lines"`
}

// BootstrapPayload is returned by /api/contexts on startup.
type BootstrapPayload struct {
	DefaultMode string        `json:"defaultMode"` // "live" or "simulation"
	Live        []ContextInfo `json:"live"`
	Simulation  []ContextInfo `json:"simulation"`
	LiveError   string        `json:"liveError,omitempty"`
}
