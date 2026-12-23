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

// PodInfo represents one active pod rendered inside a node membrane.
type PodInfo struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	NS       string  `json:"ns"`
	NodeName string  `json:"nodeName"`
	Mode     PodMode `json:"mode"`
	Status   string  `json:"status"`
	LastExit string  `json:"lastExit,omitempty"`
	CPUMilli *int64  `json:"cpuMilli"`
	MemBytes *int64  `json:"memBytes"`
	Restarts int     `json:"restarts"`
}

// NodeInfo represents one Kubernetes node rendered as a membrane.
type NodeInfo struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Ready        bool      `json:"ready"`
	Status       string    `json:"status"`
	CPUPercent   *int      `json:"cpuPercent"`
	MemPercent   *int      `json:"memPercent"`
	PodsReady    int       `json:"podsReady"`
	PodsTotal    int       `json:"podsTotal"`
	VirtualGroup bool      `json:"virtualGroup,omitempty"`
	Pods         []PodInfo `json:"pods"`
}

// ClusterSnapshot is the complete state of one cluster at a point in time.
type ClusterSnapshot struct {
	Source         string     `json:"source"` // "live" or "simulation"
	ContextID      string     `json:"contextId"`
	ClusterName    string     `json:"clusterName"`
	Distro         string     `json:"distro,omitempty"`
	NodeCount      int        `json:"nodeCount"`
	PodsReady      int        `json:"podsReady"`
	PodsTotal      int        `json:"podsTotal"`
	NotReadyCount  int        `json:"notReadyCount"`
	MetricsReady   bool       `json:"metricsReady"`
	Error          string     `json:"error,omitempty"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	Nodes          []NodeInfo `json:"nodes"`
}

// BootstrapPayload is returned by /api/contexts on startup.
type BootstrapPayload struct {
	DefaultMode string        `json:"defaultMode"` // "live" or "simulation"
	Live        []ContextInfo `json:"live"`
	Simulation  []ContextInfo `json:"simulation"`
	LiveError   string        `json:"liveError,omitempty"`
}
