package sim

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

type sceneSpec struct {
	id      string
	label   string
	cluster string
	prefix  string
	counts  []int
	fail    []int
	start   []int
}

var scenes = []sceneSpec{
	{
		id:      "eks",
		label:   "EKS",
		cluster: "prod-us-east-1",
		prefix:  "ip-10-42-",
		counts:  []int{24, 15, 17, 10, 9, 6, 7},
		fail:    []int{0, 2},
		start:   []int{5},
	},
	{
		id:      "k3s",
		label:   "K3s",
		cluster: "edge-lab",
		prefix:  "edge-",
		counts:  []int{14, 10, 9},
		fail:    []int{},
		start:   []int{1},
	},
	{
		id:      "rke2",
		label:   "RKE2",
		cluster: "dc-west-02",
		prefix:  "rke2-",
		counts:  []int{22, 14, 15, 9, 10},
		fail:    []int{1, 4},
		start:   []int{},
	},
	{
		id:      "k8s",
		label:   "K8s",
		cluster: "staging-eu",
		prefix:  "worker-",
		counts:  []int{23, 16, 15, 10, 9, 7},
		fail:    []int{3},
		start:   []int{1, 0},
	},
}

var apps = [][2]string{
	{"checkout", "payments"},
	{"ingress", "gateway"},
	{"loki", "monitoring"},
	{"billing", "payments"},
	{"catalog", "store"},
	{"otel", "monitoring"},
	{"queue", "jobs"},
	{"auth", "identity"},
	{"metrics", "system"},
	{"orders", "store"},
	{"redis", "cache"},
	{"dns", "system"},
	{"proxy", "gateway"},
	{"search", "store"},
	{"worker", "jobs"},
	{"grafana", "monitoring"},
}

type lcg struct {
	seed uint32
}

func (r *lcg) next() float64 {
	r.seed = r.seed*1664525 + 1013904223
	return float64(r.seed) / 4294967296.0
}

// Contexts returns the four reference simulation contexts.
func Contexts() []model.ContextInfo {
	out := make([]model.ContextInfo, len(scenes))
	for i, s := range scenes {
		out[i] = model.ContextInfo{
			ID:      s.id,
			Label:   s.label,
			Cluster: s.cluster,
			Current: i == 0,
		}
	}
	return out
}

// Snapshot generates a deterministic simulated cluster matching Culture's visual reference.
func Snapshot(id string) (*model.ClusterSnapshot, error) {
	index := -1
	for i, s := range scenes {
		if s.id == id || s.label == id {
			index = i
			break
		}
	}
	if index < 0 {
		if id == "" {
			index = 0
		} else {
			return nil, fmt.Errorf("unknown simulation cluster %q", id)
		}
	}

	spec := scenes[index]
	rng := &lcg{seed: uint32(312 + index*123)}
	eksSuffixes := []int{17, 26, 54, 32, 71, 48, 83}

	nodes := make([]model.NodeInfo, 0, len(spec.counts))
	totalPods := 0
	totalReady := 0
	issue := 0

	for i, count := range spec.counts {
		var nodeName string
		if index == 0 {
			nodeName = fmt.Sprintf("%s%d", spec.prefix, eksSuffixes[i])
		} else {
			nodeName = fmt.Sprintf("%s%02d", spec.prefix, i+1)
		}

		load := int(math.Floor(28 + rng.next()*60))
		mem := int(math.Floor(30 + rng.next()*57))
		nodePods := make([]model.PodInfo, 0, count)
		readyOnNode := 0

		for j := 0; j < count; j++ {
			bad := containsInt(spec.fail, i) && j == 0
			boot := containsInt(spec.start, i) && j == 1
			pair := apps[(i*3+j+index*5)%len(apps)]

			// Consume PRNG in the exact order of the reference prototype so names and metrics match.
			_ = rng.next() // phase
			suffixVal := int64(math.Floor(rng.next()*float64(0xfffff) + float64(0x10000)))
			suffix := strconv.FormatInt(suffixVal, 36)
			for len(suffix) < 5 {
				suffix = "b" + suffix
			}
			_ = rng.next() // rot
			rCPU := rng.next()
			cpuVal := int64(math.Floor(12 + rCPU*rCPU*618))
			_ = rng.next() // initial mem draw (overwritten by vr below in prototype)
			_ = rng.next() // rate
			vr := rng.next()
			_ = rng.next() // tilt
			_ = rng.next() // tone

			restarts := 0
			if bad {
				restarts = int(math.Floor(5 + rng.next()*12))
			}

			memMiB := int64(math.Round(32 + vr*208))
			memBytes := memMiB * 1024 * 1024

			mode := model.PodModeReady
			status := "Ready"
			lastExit := ""
			var cpuPtr, memPtr *int64

			if bad {
				mode = model.PodModeFailing
				status = "CrashLoopBackOff"
				if issue%2 == 0 {
					lastExit = "OOMKilled"
				} else {
					lastExit = "Error"
				}
				issue++
			} else if boot {
				mode = model.PodModeStarting
				status = "ContainerCreating"
			} else {
				readyOnNode++
				c := cpuVal
				m := memBytes
				cpuPtr = &c
				memPtr = &m
			}

			nodePods = append(nodePods, model.PodInfo{
				ID:       fmt.Sprintf("sim:%s:%d:%d", spec.id, i, j),
				Name:     pair[0] + "-" + suffix,
				NS:       pair[1],
				NodeName: nodeName,
				Mode:     mode,
				Status:   status,
				LastExit: lastExit,
				CPUMilli: cpuPtr,
				MemBytes: memPtr,
				Restarts: restarts,
			})
		}

		totalPods += len(nodePods)
		totalReady += readyOnNode

		l := load
		m := mem
		nodes = append(nodes, model.NodeInfo{
			ID:         fmt.Sprintf("sim:%s:node:%d", spec.id, i),
			Name:       nodeName,
			Ready:      true,
			Status:     "Ready",
			CPUPercent: &l,
			MemPercent: &m,
			PodsReady:  readyOnNode,
			PodsTotal:  len(nodePods),
			Pods:       nodePods,
		})
	}

	return &model.ClusterSnapshot{
		Source:        "simulation",
		ContextID:     spec.id,
		ClusterName:   spec.cluster,
		Distro:        spec.label,
		NodeCount:     len(nodes),
		PodsReady:     totalReady,
		PodsTotal:     totalPods,
		NotReadyCount: totalPods - totalReady,
		MetricsReady:  true,
		UpdatedAt:     time.Now().UTC(),
		Nodes:         nodes,
	}, nil
}

func containsInt(list []int, target int) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}
