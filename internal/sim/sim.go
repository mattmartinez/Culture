package sim

import (
	"fmt"
	"math"
	"strconv"
	"strings"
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
	aux := &lcg{seed: uint32(9001 + index*277)}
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

		var reqCPU, reqMem int64
		for j := 0; j < count; j++ {
			bad := containsInt(spec.fail, i) && j == 0
			boot := containsInt(spec.start, i) && j == 1
			pair := apps[(i*3+j+index*5)%len(apps)]
			appName, ns := pair[0], pair[1]

			// Consume primary PRNG in the exact reference order.
			_ = rng.next() // phase
			suffixVal := int64(math.Floor(rng.next()*float64(0xfffff) + float64(0x10000)))
			suffix := strconv.FormatInt(suffixVal, 36)
			for len(suffix) < 5 {
				suffix = "b" + suffix
			}
			_ = rng.next() // rot
			rCPU := rng.next()
			cpuVal := int64(math.Floor(12 + rCPU*rCPU*618))
			_ = rng.next() // initial mem draw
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

			cpuReq := int64(100)
			cpuLim := int64(1000)
			memReq := int64(128 * 1024 * 1024)
			memLim := int64(512 * 1024 * 1024)
			if bad && lastExit == "OOMKilled" {
				memLim = 256 * 1024 * 1024
			}
			reqCPU += cpuReq
			reqMem += memReq

			hasStorage := appName == "redis" || appName == "loki" || appName == "queue" || appName == "grafana"
			hasLB := appName == "ingress" || appName == "proxy"
			hasIng := appName == "checkout" || appName == "catalog" || appName == "orders" || appName == "grafana" || appName == "auth"

			var vols []model.VolumeRef
			if hasStorage {
				vols = append(vols, model.VolumeRef{
					Kind:         "pvc",
					Name:         appName + "-data",
					Capacity:     "10Gi",
					StorageClass: "gp3",
				})
			}
			vols = append(vols, model.VolumeRef{Kind: "configMap", Name: appName + "-config"})

			var svcs []model.ServiceRef
			svcType := "ClusterIP"
			extIP := ""
			if hasLB {
				svcType = "LoadBalancer"
				extIP = fmt.Sprintf("198.51.100.%d", 10+i)
			}
			svcs = append(svcs, model.ServiceRef{
				Name:       appName,
				Type:       svcType,
				ClusterIP:  fmt.Sprintf("10.100.%d.%d", i+1, j+10),
				ExternalIP: extIP,
				Ports:      []string{"80/TCP"},
			})

			var ings []model.IngressRef
			if hasIng {
				ings = append(ings, model.IngressRef{
					Name:       appName,
					Host:       fmt.Sprintf("%s.%s.example", appName, spec.id),
					TLS:        true,
					SecretName: appName + "-tls",
				})
			}

			ageSec := int64(3600 * (6 + int(aux.next()*240)))
			if boot {
				ageSec = 42
			}

			var cpuHist, memHist []int64
			if cpuPtr != nil && memPtr != nil {
				cpuHist = makeSpark(*cpuPtr, 24, 0.18, aux)
				memHist = makeSpark(*memPtr, 24, 0.08, aux)
			}

			readyC := 0
			if mode == model.PodModeReady {
				readyC = 1
			}

			nodePods = append(nodePods, model.PodInfo{
				ID:              fmt.Sprintf("sim:%s:%d:%d", spec.id, i, j),
				Name:            appName + "-" + suffix,
				ShortName:       appName,
				NS:              ns,
				NodeName:        nodeName,
				Mode:            mode,
				Status:          status,
				LastExit:        lastExit,
				CPUMilli:        cpuPtr,
				MemBytes:        memPtr,
				CPURequestMilli: &cpuReq,
				CPULimitMilli:   &cpuLim,
				MemRequestBytes: &memReq,
				MemLimitBytes:   &memLim,
				Restarts:        restarts,
				AgeSec:          ageSec,
				PodIP:           fmt.Sprintf("10.42.%d.%d", i+1, j+2),
				OwnerKind:       "Deployment",
				OwnerName:       appName,
				QoSClass:        "Burstable",
				ReadyContainers: readyC,
				ContainerCount:  1,
				HasIngress:      hasIng,
				HasLoadBalancer: hasLB,
				HasStorage:      hasStorage,
				Containers: []model.ContainerInfo{
					{
						Name:            appName,
						Image:           fmt.Sprintf("registry.internal/%s:v2.%d.0", appName, 4+(j%5)),
						Ready:           readyC == 1,
						State:           status,
						Restarts:        restarts,
						Ports:           []int{8080},
						CPURequestMilli: &cpuReq,
						CPULimitMilli:   &cpuLim,
						MemRequestBytes: &memReq,
						MemLimitBytes:   &memLim,
					},
				},
				Volumes:    vols,
				Services:   svcs,
				Ingresses:  ings,
				CPUHistory: cpuHist,
				MemHistory: memHist,
			})
		}

		totalPods += len(nodePods)
		totalReady += readyOnNode

		l := load
		m := mem
		allocCPU := int64(8000)
		allocMem := int64(32 * 1024 * 1024 * 1024)
		usedCPU := allocCPU * int64(load) / 100
		usedMem := allocMem * int64(mem) / 100
		nodes = append(nodes, model.NodeInfo{
			ID:             fmt.Sprintf("sim:%s:node:%d", spec.id, i),
			Name:           nodeName,
			Ready:          true,
			Status:         "Ready",
			KubeletVersion: "v1.32.2+" + spec.id,
			Roles:          []string{"worker"},
			AgeSec:         int64(86400 * (35 + i*7)),
			CPUPercent:     &l,
			MemPercent:     &m,
			AllocCPUMilli:  &allocCPU,
			AllocMemBytes:  &allocMem,
			UsedCPUMilli:   &usedCPU,
			UsedMemBytes:   &usedMem,
			ReqCPUMilli:    reqCPU,
			ReqMemBytes:    reqMem,
			PodsReady:      readyOnNode,
			PodsTotal:      len(nodePods),
			CPUHistory:     makeSpark(int64(load), 24, 0.1, aux),
			MemHistory:     makeSpark(int64(mem), 24, 0.05, aux),
			Pods:           nodePods,
		})
	}

	edges := buildSimEdges(nodes)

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
		Edges:         edges,
	}, nil
}

// Events returns realistic synthetic events for a simulated pod or node.
func Events(kind, name string) []model.EventInfo {
	lower := strings.ToLower(name)
	if kind == "Node" {
		return []model.EventInfo{
			{Type: "Normal", Reason: "NodeReady", Message: "kubelet is posting ready status", Count: 1, AgeSec: 7200},
		}
	}
	if strings.HasPrefix(lower, "checkout-b6a48") || strings.Contains(lower, "b6a") {
		return []model.EventInfo{
			{Type: "Warning", Reason: "BackOff", Message: "Back-off restarting failed container checkout in pod " + name, Count: 9, AgeSec: 38},
			{Type: "Warning", Reason: "OOMKilled", Message: "Container checkout exceeded memory limit 256Mi", Count: 9, AgeSec: 94},
			{Type: "Normal", Reason: "Pulled", Message: "Container image already present on machine", Count: 10, AgeSec: 120},
		}
	}
	return []model.EventInfo{
		{Type: "Normal", Reason: "Started", Message: "Started container in pod " + name, Count: 1, AgeSec: 1840},
		{Type: "Normal", Reason: "Created", Message: "Created container for " + name, Count: 1, AgeSec: 1845},
	}
}

// Logs returns realistic synthetic container log lines for simulation mode.
func Logs(pod, container string) []string {
	c := container
	if c == "" {
		c = pod
	}
	if strings.Contains(pod, "b6a48") {
		return []string{
			"2026-12-23T23:08:11Z info  checkout: listening on :8080",
			"2026-12-23T23:08:14Z info  checkout: connected to redis.cache.svc:6379",
			"2026-12-23T23:08:19Z warn  checkout: batch invoice buffer grew to 214 MiB",
			"2026-12-23T23:08:21Z error checkout: memory pressure near cgroup limit (256 MiB)",
			"2026-12-23T23:08:22Z fatal runtime: out of memory (exit 137 OOMKilled)",
		}
	}
	return []string{
		fmt.Sprintf("2026-12-23T23:05:01Z info  %s: server ready on :8080", c),
		fmt.Sprintf("2026-12-23T23:06:30Z info  %s: health check ok latency=1.4ms", c),
		fmt.Sprintf("2026-12-23T23:08:00Z info  %s: handled 412 requests err=0", c),
	}
}

func buildSimEdges(nodes []model.NodeInfo) []model.TopologyEdge {
	byApp := make(map[string][]*model.PodInfo)
	for i := range nodes {
		for j := range nodes[i].Pods {
			p := &nodes[i].Pods[j]
			byApp[p.ShortName] = append(byApp[p.ShortName], p)
		}
	}

	var edges []model.TopologyEdge
	add := func(fromApp, toApp, kind, label string, limit int) {
		froms := byApp[fromApp]
		tos := byApp[toApp]
		if len(froms) == 0 || len(tos) == 0 {
			return
		}
		src := froms[0]
		for k := 0; k < len(tos) && k < limit; k++ {
			dst := tos[k]
			if src.ID == dst.ID {
				continue
			}
			edges = append(edges, model.TopologyEdge{
				ID:        fmt.Sprintf("sim-e:%d", len(edges)),
				FromPodID: src.ID,
				ToPodID:   dst.ID,
				Kind:      kind,
				Label:     label,
			})
		}
	}

	add("ingress", "checkout", "ingress", "checkout.eks.example", 2)
	add("ingress", "catalog", "ingress", "catalog.eks.example", 1)
	add("ingress", "orders", "ingress", "orders.eks.example", 1)
	add("ingress", "grafana", "ingress", "grafana.eks.example", 1)
	add("checkout", "billing", "service", "billing", 1)
	add("checkout", "redis", "storage", "redis-cache", 1)
	add("checkout", "queue", "service", "queue", 1)
	add("orders", "catalog", "service", "catalog", 1)
	add("otel", "loki", "service", "loki", 1)
	add("grafana", "loki", "service", "loki", 1)
	return edges
}

func makeSpark(base int64, n int, variance float64, rng *lcg) []int64 {
	out := make([]int64, n)
	cur := float64(base)
	for i := 0; i < n-1; i++ {
		delta := (rng.next() - 0.5) * 2 * variance * math.Max(1, float64(base))
		val := cur + delta
		if val < 0 {
			val = 0
		}
		out[i] = int64(math.Round(val))
	}
	out[n-1] = base
	return out
}

func containsInt(list []int, target int) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}
