package k8s

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/mattmartinez/Culture/internal/model"
)

// SnapshotExtras holds optional cluster resources used to extract real pod relationships.
type SnapshotExtras struct {
	ServicesRaw     []byte
	IngressesRaw    []byte
	PVCsRaw         []byte
	CertificatesRaw []byte
}

type kubeServiceList struct {
	Items []kubeService `json:"items"`
}

type kubeService struct {
	Metadata struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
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

type kubeIngressList struct {
	Items []kubeIngress `json:"items"`
}

type kubeIngress struct {
	Metadata struct {
		Name        string            `json:"name"`
		Namespace   string            `json:"namespace"`
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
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

type kubePVCList struct {
	Items []kubePVC `json:"items"`
}

type kubePVC struct {
	Metadata struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
	Spec struct {
		StorageClassName string `json:"storageClassName"`
	} `json:"spec"`
	Status struct {
		Capacity map[string]string `json:"capacity"`
	} `json:"status"`
}

type kubeCertList struct {
	Items []kubeCert `json:"items"`
}

type kubeCert struct {
	Metadata struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
	Spec struct {
		SecretName string `json:"secretName"`
	} `json:"spec"`
	Status struct {
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"conditions"`
	} `json:"status"`
}

type podRecord struct {
	pod    *model.PodInfo
	labels map[string]string
	raw    kubePod
}

// attachTopology enriches pods with real Services, Ingresses, PVCs, Certificates, and TopologyEdges.
func attachTopology(snap *model.ClusterSnapshot, podRecords map[string]*podRecord, extras SnapshotExtras) {
	if len(podRecords) == 0 {
		return
	}

	// 1. Parse PVCs and enrich pod volume capacities + storage classes.
	pvcByKey := make(map[string]kubePVC)
	if len(extras.PVCsRaw) > 0 {
		var pvcs kubePVCList
		if err := json.Unmarshal(extras.PVCsRaw, &pvcs); err == nil {
			for _, pvc := range pvcs.Items {
				pvcByKey[pvc.Metadata.Namespace+"/"+pvc.Metadata.Name] = pvc
			}
		}
	}

	for _, rec := range podRecords {
		for i := range rec.pod.Volumes {
			v := &rec.pod.Volumes[i]
			if v.Kind == "pvc" {
				if pvc, ok := pvcByKey[rec.pod.NS+"/"+v.Name]; ok {
					v.Capacity = pvc.Status.Capacity["storage"]
					v.StorageClass = pvc.Spec.StorageClassName
				}
			}
		}
	}

	// 2. Parse Services and match pods by selector labels.
	svcPods := make(map[string][]*model.PodInfo)
	lbServicePods := make(map[string]struct {
		ip   string
		pods []*model.PodInfo
	})

	if len(extras.ServicesRaw) > 0 {
		var svcs kubeServiceList
		if err := json.Unmarshal(extras.ServicesRaw, &svcs); err == nil {
			for _, svc := range svcs.Items {
				if len(svc.Spec.Selector) == 0 {
					continue
				}
				svcKey := svc.Metadata.Namespace + "/" + svc.Metadata.Name
				extIP := ""
				if len(svc.Status.LoadBalancer.Ingress) > 0 {
					extIP = svc.Status.LoadBalancer.Ingress[0].IP
					if extIP == "" {
						extIP = svc.Status.LoadBalancer.Ingress[0].Hostname
					}
				}
				ports := make([]string, 0, len(svc.Spec.Ports))
				for _, pt := range svc.Spec.Ports {
					proto := pt.Protocol
					if proto == "" {
						proto = "TCP"
					}
					ports = append(ports, fmt.Sprintf("%d/%s", pt.Port, proto))
				}

				ref := model.ServiceRef{
					Name:       svc.Metadata.Name,
					Type:       svc.Spec.Type,
					ClusterIP:  svc.Spec.ClusterIP,
					ExternalIP: extIP,
					Ports:      ports,
				}

				for _, rec := range podRecords {
					if rec.pod.NS != svc.Metadata.Namespace {
						continue
					}
					if !selectorMatches(svc.Spec.Selector, rec.labels) {
						continue
					}
					rec.pod.Services = append(rec.pod.Services, ref)
					if svc.Spec.Type == "LoadBalancer" {
						rec.pod.HasLoadBalancer = true
					}
					svcPods[svcKey] = append(svcPods[svcKey], rec.pod)
				}

				if svc.Spec.Type == "LoadBalancer" && len(svcPods[svcKey]) > 0 {
					lbServicePods[svcKey] = struct {
						ip   string
						pods []*model.PodInfo
					}{ip: extIP, pods: svcPods[svcKey]}
				}
			}
		}
	}

	edgeSeen := make(map[string]struct{})
	addEdge := func(fromID, toID, kind, label string) {
		if fromID == "" || toID == "" || fromID == toID {
			return
		}
		key := fromID + "|" + toID + "|" + kind + "|" + label
		if _, ok := edgeSeen[key]; ok {
			return
		}
		edgeSeen[key] = struct{}{}
		snap.Edges = append(snap.Edges, model.TopologyEdge{
			ID:        fmt.Sprintf("e:%d", len(snap.Edges)),
			FromPodID: fromID,
			ToPodID:   toID,
			Kind:      kind,
			Label:     label,
		})
	}

	// Identify well-known infrastructure pods in the cluster.
	var (
		ingressControllers []*model.PodInfo
		metallbSpeakers    []*model.PodInfo
		metallbControllers []*model.PodInfo
		certControllers    []*model.PodInfo
		certHelpers        []*model.PodInfo
		localPathPods      []*model.PodInfo
	)

	for _, rec := range podRecords {
		p := rec.pod
		lower := strings.ToLower(p.Name)
		switch {
		case strings.Contains(lower, "traefik") || strings.Contains(lower, "ingress-nginx") || strings.Contains(lower, "nginx-ingress") || strings.Contains(lower, "envoy-gateway"):
			ingressControllers = append(ingressControllers, p)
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

	// 3. Parse Ingresses -> link ingress controller pods to backend pods.
	ingressSecretToPods := make(map[string][]*model.PodInfo)
	if len(extras.IngressesRaw) > 0 {
		var ings kubeIngressList
		if err := json.Unmarshal(extras.IngressesRaw, &ings); err == nil {
			for _, ing := range ings.Items {
				tlsByHost := make(map[string]string)
				defaultTLSSecret := ""
				for _, t := range ing.Spec.TLS {
					if defaultTLSSecret == "" {
						defaultTLSSecret = t.SecretName
					}
					for _, h := range t.Hosts {
						tlsByHost[h] = t.SecretName
					}
				}

				controllers := pickIngressControllers(ingressControllers, ing.Spec.IngressClassName)
				for _, rule := range ing.Spec.Rules {
					if rule.HTTP == nil {
						continue
					}
					host := rule.Host
					secret := tlsByHost[host]
					if secret == "" && len(ing.Spec.TLS) > 0 {
						secret = defaultTLSSecret
					}
					hasTLS := secret != ""

					for _, path := range rule.HTTP.Paths {
						if path.Backend.Service == nil {
							continue
						}
						svcKey := ing.Metadata.Namespace + "/" + path.Backend.Service.Name
						targets := svcPods[svcKey]
						for _, target := range targets {
							target.HasIngress = true
							target.Ingresses = append(target.Ingresses, model.IngressRef{
								Name:       ing.Metadata.Name,
								Host:       host,
								TLS:        hasTLS,
								SecretName: secret,
							})
							if secret != "" {
								ingressSecretToPods[ing.Metadata.Namespace+"/"+secret] = append(
									ingressSecretToPods[ing.Metadata.Namespace+"/"+secret], target,
								)
							}
							label := host
							if label == "" {
								label = ing.Metadata.Name
							}
							for _, ctrl := range controllers {
								addEdge(ctrl.ID, target.ID, "ingress", label)
							}
						}
					}
				}
			}
		}
	}

	// 4. MetalLB -> LoadBalancer pods.
	for _, ctrl := range metallbControllers {
		for _, spk := range metallbSpeakers {
			addEdge(ctrl.ID, spk.ID, "sibling", "metallb")
		}
	}
	lbSources := metallbSpeakers
	if len(lbSources) == 0 {
		lbSources = metallbControllers
	}
	for _, lb := range lbServicePods {
		label := lb.ip
		if label == "" {
			label = "LoadBalancer"
		}
		for _, src := range lbSources {
			for _, target := range lb.pods {
				addEdge(src.ID, target.ID, "loadbalancer", label)
			}
		}
	}

	// 5. cert-manager -> Certificate-backed pods + internal control plane links.
	for _, ctrl := range certControllers {
		for _, helper := range certHelpers {
			addEdge(ctrl.ID, helper.ID, "sibling", "cert-manager")
		}
	}
	if len(extras.CertificatesRaw) > 0 {
		var certs kubeCertList
		if err := json.Unmarshal(extras.CertificatesRaw, &certs); err == nil {
			for _, cert := range certs.Items {
				ready := false
				for _, cond := range cert.Status.Conditions {
					if cond.Type == "Ready" && cond.Status == "True" {
						ready = true
						break
					}
				}
				secretName := cert.Spec.SecretName
				if secretName == "" {
					secretName = cert.Metadata.Name
				}
				certRef := model.CertRef{
					Name:       cert.Metadata.Name,
					SecretName: secretName,
					Ready:      ready,
				}
				secretKey := cert.Metadata.Namespace + "/" + secretName

				matched := make(map[string]*model.PodInfo)
				for _, p := range ingressSecretToPods[secretKey] {
					matched[p.ID] = p
				}
				for _, rec := range podRecords {
					if rec.pod.NS != cert.Metadata.Namespace {
						continue
					}
					for _, vol := range rec.pod.Volumes {
						if vol.Kind == "secret" && vol.Name == secretName {
							matched[rec.pod.ID] = rec.pod
						}
					}
				}
				for _, target := range matched {
					target.Certificates = append(target.Certificates, certRef)
					for _, ctrl := range certControllers {
						addEdge(ctrl.ID, target.ID, "tls", cert.Metadata.Name)
					}
				}
			}
		}
	}

	// 6. Storage provisioner -> PVC-backed pods.
	if len(localPathPods) > 0 {
		for _, rec := range podRecords {
			for _, vol := range rec.pod.Volumes {
				if vol.Kind != "pvc" {
					continue
				}
				if vol.StorageClass != "" && !strings.Contains(strings.ToLower(vol.StorageClass), "local-path") {
					continue
				}
				label := vol.Name
				if vol.Capacity != "" {
					label = vol.Name + " · " + vol.Capacity
				}
				for _, prov := range localPathPods {
					addEdge(prov.ID, rec.pod.ID, "storage", label)
				}
			}
		}
	}

	// 7. Container env var service references (e.g. foo.bar.svc or http://svcname).
	for _, rec := range podRecords {
		for _, c := range rec.raw.Spec.Containers {
			for _, env := range c.Env {
				val := strings.ToLower(env.Value)
				if val == "" || (!strings.Contains(val, ".svc") && !strings.Contains(val, "://")) {
					continue
				}
				for svcKey, targets := range svcPods {
					parts := strings.SplitN(svcKey, "/", 2)
					if len(parts) != 2 {
						continue
					}
					ns, name := parts[0], parts[1]
					if name == "kubernetes" || len(name) < 3 {
						continue
					}
					if strings.Contains(val, name+"."+ns+".svc") ||
						(ns == rec.pod.NS && (strings.Contains(val, "://"+name+":") || strings.HasSuffix(val, "://"+name))) {
						for _, target := range targets {
							if target.ID != rec.pod.ID {
								addEdge(rec.pod.ID, target.ID, "service", name)
							}
						}
					}
				}
			}
		}
	}

	// Keep deterministic edge ordering.
	sort.SliceStable(snap.Edges, func(i, j int) bool {
		if snap.Edges[i].Kind != snap.Edges[j].Kind {
			return snap.Edges[i].Kind < snap.Edges[j].Kind
		}
		if snap.Edges[i].FromPodID != snap.Edges[j].FromPodID {
			return snap.Edges[i].FromPodID < snap.Edges[j].FromPodID
		}
		return snap.Edges[i].ToPodID < snap.Edges[j].ToPodID
	})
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
	if len(controllers) == 0 {
		return nil
	}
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
