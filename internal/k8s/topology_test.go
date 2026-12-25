package k8s

import "testing"

func TestOnlyTheGatewayServesIngresses(t *testing.T) {
	pods := decode[kubePod](t, `{"items":[
		{"metadata":{"name":"traefik-7f9c8d6b5-x2x4z","namespace":"kube-system","uid":"gateway"},"spec":{"nodeName":"n1","containers":[{"name":"traefik","image":"rancher/mirrored-library-traefik:3.8.1"}]}},
		{"metadata":{"name":"svclb-traefik-0a1b2c3d-9m2kq","namespace":"kube-system","uid":"helper","labels":{"app":"svclb-traefik-0a1b2c3d"}},"spec":{"nodeName":"n1","containers":[{"name":"lb-tcp-80","image":"rancher/klipper-lb:v0.4.18"}]}},
		{"metadata":{"name":"helm-install-traefik-5hv7c","namespace":"kube-system","uid":"installer","ownerReferences":[{"kind":"Job","name":"helm-install-traefik"}]},"spec":{"nodeName":"n1","containers":[{"name":"helm","image":"rancher/klipper-helm:v0.14.2"}]}},
		{"metadata":{"name":"traefik-forward-auth-7c9d-x2x4z","namespace":"d","uid":"auth"},"spec":{"nodeName":"n1","containers":[{"name":"auth","image":"thomseddon/traefik-forward-auth:2"}]}},
		{"metadata":{"name":"shop-1","namespace":"d","uid":"shop","labels":{"app":"shop"}},"spec":{"nodeName":"n1","containers":[{"name":"shop","image":"shop:1"}]}}
	]}`)
	snap := buildSnapshot("c", "c", clusterObjects{
		pods:     pods,
		services: decode[kubeService](t, `{"items":[{"metadata":{"name":"shop","namespace":"d"},"spec":{"type":"ClusterIP","selector":{"app":"shop"}}}]}`),
		ingresses: decode[kubeIngress](t, `{"items":[{"metadata":{"name":"shop","namespace":"d"},"spec":{"rules":[{"host":"shop.example.com","http":{"paths":[
			{"backend":{"service":{"name":"shop"}}},{"backend":{"service":{"name":"shop"}}}]}}]}}]}`),
	}, testNow)

	if len(snap.Edges) != 1 || snap.Edges[0].FromPodID != "gateway" || snap.Edges[0].ToPodID != "shop" {
		t.Fatalf("veins = %+v, want one from the gateway to shop", snap.Edges)
	}
	if got := podNamed(t, snap, "shop-1").Ingresses; len(got) != 1 {
		t.Fatalf("ingress is listed %d times, want once", len(got))
	}
}

func TestImageRepository(t *testing.T) {
	for image, want := range map[string]string{
		"traefik":                 "traefik",
		"traefik:3.8":             "traefik",
		"localhost:5000/team/app": "localhost:5000/team/app",
		"localhost:5000/team/app:v1@sha256:0a1b2c3": "localhost:5000/team/app",
	} {
		if got := imageRepository(image); got != want {
			t.Errorf("imageRepository(%q) = %q, want %q", image, got, want)
		}
	}
}
