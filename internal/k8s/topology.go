package k8s

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/mattmartinez/Culture/internal/model"
)

type kubeService struct {
	kubeObject
	Spec struct {
		Type      string            `json:"type"`
		ClusterIP string            `json:"clusterIP"`
		Selector  map[string]string `json:"selector"`
		Ports     []struct {
			Name     string `json:"name"`
			Port     int    `json:"port"`
			Protocol string `json:"protocol"`
		} `json:"ports"`
	} `json:"spec"`
	Status struct {
		LoadBalancer struct {
			Ingress []struct {
				IP       string `json:"ip"`
				Hostname string `json:"hostname"`
			} `json:"ingress"`
		} `json:"loadBalancer"`
	} `json:"status"`
}

type kubeIngress struct {
	kubeObject
	Spec struct {
		IngressClassName string `json:"ingressClassName"`
		TLS              []struct {
			Hosts      []string `json:"hosts"`
			SecretName string   `json:"secretName"`
		} `json:"tls"`
		Rules []struct {
			Host string `json:"host"`
			HTTP *struct {
				Paths []struct {
					Backend struct {
						Service *struct {
							Name string `json:"name"`
						} `json:"service"`
					} `json:"backend"`
				} `json:"paths"`
			} `json:"http"`
		} `json:"rules"`
	} `json:"spec"`
}

type kubePVC struct {
	kubeObject
	Spec struct {
		StorageClassName string `json:"storageClassName"`
	} `json:"spec"`
	Status struct {
		Capacity map[string]string `json:"capacity"`
	} `json:"status"`
}

type kubeCert struct {
	kubeObject
	Spec struct {
		SecretName string `json:"secretName"`
	} `json:"spec"`
	Status struct {
		Conditions []kubeCondition `json:"conditions"`
	} `json:"status"`
}

type podRecord struct {
	pod *model.PodInfo
	raw kubePod
}

// attachTopology enriches pods with real Services, Ingresses, PVCs, Certificates, and TopologyEdges.
func attachTopology(snap *model.ClusterSnapshot, records []podRecord, objs clusterObjects) {
	claims := make(map[string]kubePVC, len(objs.volumeClaims))
	for _, pvc := range objs.volumeClaims {
		claims[pvc.Metadata.Namespace+"/"+pvc.Metadata.Name] = pvc
	}
	for _, rec := range records {
		for i := range rec.pod.Volumes {
			v := &rec.pod.Volumes[i]
			if pvc, ok := claims[rec.pod.NS+"/"+v.Name]; ok && v.Kind == "pvc" {
				v.Capacity = pvc.Status.Capacity["storage"]
				v.StorageClass = pvc.Spec.StorageClassName
			}
		}
	}

	type loadBalancer struct {
		address string
		pods    []*model.PodInfo
	}
	var loadBalancers []loadBalancer
	servicePods := make(map[string][]*model.PodInfo)
	for _, svc := range objs.services {
		ref := model.ServiceRef{
			Name:       svc.Metadata.Name,
			Type:       svc.Spec.Type,
			ClusterIP:  svc.Spec.ClusterIP,
			ExternalIP: externalAddress(svc),
			Ports:      servicePorts(svc),
		}
		var matched []*model.PodInfo
		for _, rec := range records {
			if rec.pod.NS != svc.Metadata.Namespace || !selectorMatches(svc.Spec.Selector, rec.raw.Metadata.Labels) {
				continue
			}
			rec.pod.Services = append(rec.pod.Services, ref)
			rec.pod.HasLoadBalancer = rec.pod.HasLoadBalancer || svc.Spec.Type == "LoadBalancer"
			matched = append(matched, rec.pod)
		}
		servicePods[serviceKey(svc)] = matched
		if svc.Spec.Type == "LoadBalancer" {
			loadBalancers = append(loadBalancers, loadBalancer{address: ref.ExternalIP, pods: matched})
		}
	}

	edgeSeen := make(map[model.TopologyEdge]bool)
	addEdge := func(fromID, toID, kind, label string) {
		edge := model.TopologyEdge{FromPodID: fromID, ToPodID: toID, Kind: kind, Label: label}
		if fromID == toID || edgeSeen[edge] {
			return
		}
		edgeSeen[edge] = true
		snap.Edges = append(snap.Edges, edge)
	}

	var (
		gateways           []*model.PodInfo
		metallbSpeakers    []*model.PodInfo
		metallbControllers []*model.PodInfo
		certControllers    []*model.PodInfo
		certHelpers        []*model.PodInfo
		localPathPods      []*model.PodInfo
	)
	for _, rec := range records {
		p := rec.pod
		lower := strings.ToLower(p.Name)
		switch {
		case p.Mode == model.PodModeMissing:
		case isGateway(rec.raw):
			gateways = append(gateways, p)
		case p.NS == "metallb-system" && strings.Contains(lower, "speaker"):
			metallbSpeakers = append(metallbSpeakers, p)
		case p.NS == "metallb-system" && strings.Contains(lower, "controller"):
			metallbControllers = append(metallbControllers, p)
		case p.NS == "cert-manager" && !strings.Contains(lower, "webhook") && !strings.Contains(lower, "cainjector"):
			certControllers = append(certControllers, p)
		case p.NS == "cert-manager":
			certHelpers = append(certHelpers, p)
		case strings.Contains(lower, "local-path-provisioner"):
			localPathPods = append(localPathPods, p)
		}
	}

	podsBySecret := make(map[string][]*model.PodInfo)
	for _, ing := range objs.ingresses {
		tlsByHost := make(map[string]string)
		defaultSecret := ""
		for _, t := range ing.Spec.TLS {
			defaultSecret = firstNonEmpty(defaultSecret, t.SecretName)
			for _, h := range t.Hosts {
				tlsByHost[h] = t.SecretName
			}
		}
		controllers := pickIngressControllers(gateways, ing.Spec.IngressClassName)
		for _, rule := range ing.Spec.Rules {
			if rule.HTTP == nil {
				continue
			}
			secret := firstNonEmpty(tlsByHost[rule.Host], defaultSecret)
			ref := model.IngressRef{Name: ing.Metadata.Name, Host: rule.Host, TLS: secret != "", SecretName: secret}
			for _, path := range rule.HTTP.Paths {
				if path.Backend.Service == nil {
					continue
				}
				for _, target := range servicePods[ing.Metadata.Namespace+"/"+path.Backend.Service.Name] {
					target.HasIngress = true
					if !slices.Contains(target.Ingresses, ref) {
						target.Ingresses = append(target.Ingresses, ref)
					}
					if secret != "" {
						secretKey := ing.Metadata.Namespace + "/" + secret
						podsBySecret[secretKey] = append(podsBySecret[secretKey], target)
					}
					for _, ctrl := range controllers {
						addEdge(ctrl.ID, target.ID, "ingress", firstNonEmpty(rule.Host, ing.Metadata.Name))
					}
				}
			}
		}
	}

	for _, ctrl := range metallbControllers {
		for _, spk := range metallbSpeakers {
			addEdge(ctrl.ID, spk.ID, "sibling", "metallb")
		}
	}
	announcers := metallbSpeakers
	if len(announcers) == 0 {
		announcers = metallbControllers
	}
	for _, lb := range loadBalancers {
		for _, src := range announcers {
			for _, target := range lb.pods {
				addEdge(src.ID, target.ID, "loadbalancer", firstNonEmpty(lb.address, "LoadBalancer"))
			}
		}
	}

	for _, ctrl := range certControllers {
		for _, helper := range certHelpers {
			addEdge(ctrl.ID, helper.ID, "sibling", "cert-manager")
		}
	}
	for _, cert := range objs.certificates {
		secretName := firstNonEmpty(cert.Spec.SecretName, cert.Metadata.Name)
		ref := model.CertRef{
			Name:       cert.Metadata.Name,
			SecretName: secretName,
			Ready:      findCondition(cert.Status.Conditions, "Ready").Status == "True",
		}
		users := podsBySecret[cert.Metadata.Namespace+"/"+secretName]
		for _, rec := range records {
			mountsSecret := slices.ContainsFunc(rec.pod.Volumes, func(v model.VolumeRef) bool {
				return v.Kind == "secret" && v.Name == secretName
			})
			if rec.pod.NS != cert.Metadata.Namespace || !(mountsSecret || slices.Contains(users, rec.pod)) {
				continue
			}
			rec.pod.Certificates = append(rec.pod.Certificates, ref)
			for _, ctrl := range certControllers {
				addEdge(ctrl.ID, rec.pod.ID, "tls", cert.Metadata.Name)
			}
		}
	}

	for _, prov := range localPathPods {
		for _, rec := range records {
			for _, vol := range rec.pod.Volumes {
				isLocalPath := vol.StorageClass == "" || strings.Contains(strings.ToLower(vol.StorageClass), "local-path")
				if vol.Kind != "pvc" || !isLocalPath {
					continue
				}
				label := vol.Name
				if vol.Capacity != "" {
					label += " · " + vol.Capacity
				}
				addEdge(prov.ID, rec.pod.ID, "storage", label)
			}
		}
	}

	for _, rec := range records {
		if rec.pod.Mode == model.PodModeMissing {
			continue
		}
		for _, c := range rec.raw.Spec.Containers {
			for _, env := range c.Env {
				for _, ref := range servicesIn(env.Value, rec.pod.NS) {
					for _, target := range servicePods[ref.namespace+"/"+ref.name] {
						addEdge(rec.pod.ID, target.ID, "service", ref.name)
					}
				}
			}
		}
	}

	for _, cj := range objs.cronJobs {
		for _, rec := range records {
			if rec.pod.OwnerKind == "CronJob" && rec.pod.NS == cj.Metadata.Namespace && rec.pod.OwnerName == cj.Metadata.Name {
				addEdge(cronJobID(cj), rec.pod.ID, "run", cj.Spec.Schedule)
			}
		}
	}

	sort.Slice(snap.Edges, func(i, j int) bool {
		a, b := snap.Edges[i], snap.Edges[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.FromPodID != b.FromPodID {
			return a.FromPodID < b.FromPodID
		}
		if a.ToPodID != b.ToPodID {
			return a.ToPodID < b.ToPodID
		}
		return a.Label < b.Label
	})
}

func serviceKey(svc kubeService) string {
	return svc.Metadata.Namespace + "/" + svc.Metadata.Name
}

func externalAddress(svc kubeService) string {
	for _, in := range svc.Status.LoadBalancer.Ingress {
		return firstNonEmpty(in.IP, in.Hostname)
	}
	return ""
}

func servicePorts(svc kubeService) []string {
	ports := make([]string, 0, len(svc.Spec.Ports))
	for _, pt := range svc.Spec.Ports {
		ports = append(ports, fmt.Sprintf("%d/%s", pt.Port, firstNonEmpty(pt.Protocol, "TCP")))
	}
	return ports
}

type serviceName struct{ namespace, name string }

var serviceAddress = regexp.MustCompile(`([a-z0-9-]+)\.([a-z0-9-]+)\.svc\b|://(?:[^/@\s]*@)?([a-z0-9-]+)(?:[:/]|$)`)

// servicesIn finds service addresses in an environment value, such as foo.bar.svc or http://foo:8080.
func servicesIn(value, namespace string) []serviceName {
	value = strings.ToLower(value)
	if !strings.Contains(value, "://") && !strings.Contains(value, ".svc") {
		return nil
	}
	var found []serviceName
	for _, match := range serviceAddress.FindAllStringSubmatch(value, -1) {
		if match[3] != "" {
			found = append(found, serviceName{namespace, match[3]})
		} else {
			found = append(found, serviceName{match[2], match[1]})
		}
	}
	return found
}

func addressedServices(services []kubeService) map[string]bool {
	addressed := make(map[string]bool)
	for _, svc := range services {
		addressed[serviceKey(svc)] = externalAddress(svc) != ""
	}
	return addressed
}

// isIdleLoadBalancerHelper reports a K3s svclb pod that waits for a port its service does not need.
// K3s starts one on each node, and it stays Pending when another load balancer already holds the port.
func isIdleLoadBalancerHelper(p kubePod, addressed map[string]bool) bool {
	labels := p.Metadata.Labels
	service := labels["svccontroller.k3s.cattle.io/svcnamespace"] + "/" + labels["svccontroller.k3s.cattle.io/svcname"]
	return p.Spec.NodeName == "" && addressed[service]
}

var (
	gatewayNames  = []string{"traefik", "ingress-nginx", "nginx-ingress", "envoy-gateway"}
	gatewayImages = []string{"/traefik", "-traefik", "/ingress-nginx/controller", "/nginx-ingress", "/nginx-ingress-controller"}
)

// isGateway reports a pod that serves Ingresses. A name match is not enough,
// because K3s names its svclb and helm-install pods after Traefik too.
func isGateway(p kubePod) bool {
	if p.lineage.kind == "Job" || p.lineage.kind == "CronJob" {
		return false
	}
	for _, key := range []string{"app.kubernetes.io/name", "app", "k8s-app"} {
		if slices.Contains(gatewayNames, p.Metadata.Labels[key]) {
			return true
		}
	}
	return slices.ContainsFunc(p.Spec.Containers, func(c kubeContainer) bool {
		repository := "/" + imageRepository(c.Image)
		return slices.ContainsFunc(gatewayImages, func(suffix string) bool {
			return strings.HasSuffix(repository, suffix)
		})
	})
}

func imageRepository(image string) string {
	image, _, _ = strings.Cut(image, "@")
	if colon := strings.LastIndex(image, ":"); colon > strings.LastIndex(image, "/") {
		image = image[:colon]
	}
	return image
}

func selectorMatches(selector, labels map[string]string) bool {
	if len(selector) == 0 || len(labels) == 0 {
		return false
	}
	for k, v := range selector {
		if labels[k] != v {
			return false
		}
	}
	return true
}

func pickIngressControllers(controllers []*model.PodInfo, className string) []*model.PodInfo {
	if className == "" {
		return controllers
	}
	lower := strings.ToLower(className)
	var matched []*model.PodInfo
	for _, c := range controllers {
		if strings.Contains(strings.ToLower(c.Name), lower) {
			matched = append(matched, c)
		}
	}
	if len(matched) > 0 {
		return matched
	}
	return controllers
}
