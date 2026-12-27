package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

// TestMain lets the test binary stand in for kubectl, so these tests run a real child process.
func TestMain(m *testing.M) {
	if server := os.Getenv("FAKE_KUBECTL_SERVER"); server != "" {
		fakeKubectl(server)
		return
	}
	os.Exit(m.Run())
}

func fakeKubectl(server string) {
	flags := map[string]string{}
	for _, arg := range os.Args[1:] {
		name, value, _ := strings.Cut(arg, "=")
		flags[name] = value
	}
	if note := os.Getenv("FAKE_KUBECTL_FAILS"); note != "" {
		fmt.Fprintln(os.Stderr, "error: "+note)
		os.Exit(1)
	}
	if os.Args[1] == "config" {
		fmt.Printf(`{"contexts":[{"name":"test","context":{"cluster":"farm"}}],"clusters":[{"name":"farm","cluster":{"server":%q}}]}`, server)
		return
	}
	network, address := "unix", flags["--unix-socket"]
	if address == "" {
		network, address = "tcp", "127.0.0.1:0"
	}
	ln, err := net.Listen(network, address)
	if err != nil {
		panic(err)
	}
	target, _ := url.Parse(server)
	forward := httputil.NewSingleHostReverseProxy(target)
	forward.FlushInterval = -1
	forward.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, err error) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
	fmt.Printf("Starting to serve on %s\n", ln.Addr())
	prefix := strings.TrimSuffix(flags["--api-prefix"], "/")
	_ = http.Serve(ln, http.StripPrefix(prefix, forward))
}

// fakeCluster answers like a Kubernetes API server.
type fakeCluster struct {
	*httptest.Server
	mu      sync.Mutex
	objects map[string][]string // path to objects
	refused map[string]int      // path to status code
	watches map[string]chan string
	asked   []string
}

func newFakeCluster(t *testing.T) *fakeCluster {
	c := &fakeCluster{
		objects: map[string][]string{
			"/api/v1/nodes": {`{"metadata":{"name":"n1","resourceVersion":"1"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}`},
			"/api/v1/pods":  {podJSON("shop", "1")},
		},
		refused: map[string]int{},
		watches: map[string]chan string{},
	}
	for _, path := range []string{"/api/v1/nodes", "/api/v1/pods", "/api/v1/services", "/api/v1/persistentvolumeclaims", "/apis/networking.k8s.io/v1/ingresses"} {
		c.watches[path] = make(chan string)
	}
	c.Server = httptest.NewServer(c)
	t.Cleanup(c.Server.Close)
	t.Cleanup(c.Server.CloseClientConnections)
	return c
}

func podJSON(name, version string) string {
	return fmt.Sprintf(`{"metadata":{"name":%q,"namespace":"d","resourceVersion":%q},"spec":{"nodeName":"n1","containers":[{"name":"app"}]},
		"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}}`, name, version)
}

func (c *fakeCluster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	c.mu.Lock()
	code, objects, watch := c.refused[r.URL.Path], c.objects[r.URL.Path], c.watches[r.URL.Path]
	c.asked = append(c.asked, r.URL.Path+"?"+r.URL.RawQuery)
	c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case code != 0:
		w.WriteHeader(code)
		_, _ = fmt.Fprintf(w, `{"kind":"Status","code":%d,"message":"refused with %d"}`, code, code)
	case r.URL.Path == "/version":
		_, _ = fmt.Fprint(w, `{"gitVersion":"v1.37.4"}`)
	case watch == nil:
		http.NotFound(w, r)
	case query.Get("watch") == "1":
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case event := <-watch:
				if event == "end" {
					return
				}
				_, _ = fmt.Fprintln(w, event)
				w.(http.Flusher).Flush()
			}
		}
	default:
		// One object a page shows whether the reader follows the continue token.
		at := 0
		_, _ = fmt.Sscan(query.Get("continue"), &at)
		next := ""
		if at+1 < len(objects) {
			next = fmt.Sprint(at + 1)
		}
		page := objects[min(at, len(objects)):min(at+1, len(objects))]
		_, _ = fmt.Fprintf(w, `{"metadata":{"resourceVersion":"100","continue":%q},"items":[%s]}`, next, strings.Join(page, ","))
	}
}

func (c *fakeCluster) set(change func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change()
}

func (c *fakeCluster) countAsked(part string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, asked := range c.asked {
		if strings.Contains(asked, part) {
			n++
		}
	}
	return n
}

type update struct {
	snap *model.ClusterSnapshot
	err  error
}

type following struct {
	updates chan update
	watched chan bool
}

func follow(t *testing.T, server string, isWatched bool) following {
	t.Helper()
	t.Setenv("FAKE_KUBECTL_SERVER", server)
	return followAs(t, model.ContextInfo{ID: "test", Cluster: "farm", Server: server}, isWatched)
}

func followAs(t *testing.T, cluster model.ContextInfo, isWatched bool) following {
	t.Helper()
	client := NewClient("")
	client.KubectlBin = os.Args[0]
	f := following{updates: make(chan update, 100), watched: make(chan bool, 1)}
	f.watched <- isWatched
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		client.Follow(ctx, cluster, 100*time.Millisecond, f.watched, func(snap *model.ClusterSnapshot, err error) { f.updates <- update{snap, err} })
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the follower did not stop")
		}
	})
	return f
}

// waitFor returns the first update that fits, and fails after a while.
func (f following) waitFor(t *testing.T, what string, fits func(update) bool) update {
	t.Helper()
	deadline := time.After(5 * time.Second)
	var last update
	for {
		select {
		case last = <-f.updates:
			if fits(last) {
				return last
			}
		case <-deadline:
			t.Fatalf("no update with %s; the last one was %+v", what, last)
		}
	}
}

func podNames(u update) string {
	var names []string
	if u.snap != nil {
		for _, n := range u.snap.Nodes {
			for _, p := range n.Pods {
				names = append(names, p.Name)
			}
		}
	}
	return strings.Join(names, ",")
}

func hasPods(names string) func(update) bool {
	return func(u update) bool { return podNames(u) == names }
}

func TestFollowKeepsUpWithChanges(t *testing.T) {
	cluster := newFakeCluster(t)
	cluster.set(func() {
		cluster.objects["/api/v1/pods"] = []string{podJSON("bank", "1"), podJSON("shop", "2"), podJSON("wiki", "3")}
		cluster.refused["/api/v1/persistentvolumeclaims"] = http.StatusForbidden
	})
	f := follow(t, cluster.URL, true)
	first := f.waitFor(t, "every page of pods", hasPods("bank,shop,wiki"))
	if first.snap.ContextID != "test" || first.snap.ClusterName != "farm" {
		t.Errorf("the snapshot is of %s in %s", first.snap.ClusterName, first.snap.ContextID)
	}
	want := []model.MissingSource{{Source: "volume claims", Reason: "refused with 403"}}
	if !slices.Equal(first.snap.Missing, want) {
		t.Errorf("missing = %v, want %v and nothing about what is not installed", first.snap.Missing, want)
	}

	pods := cluster.watches["/api/v1/pods"]
	pods <- `{"type":"ADDED","object":` + podJSON("cart", "101") + `}`
	f.waitFor(t, "the new pod", hasPods("bank,cart,shop,wiki"))
	pods <- `{"type":"DELETED","object":` + podJSON("bank", "102") + `}`
	f.waitFor(t, "one pod less", hasPods("cart,shop,wiki"))

	pods <- `{"type":"BOOKMARK","object":{"metadata":{"resourceVersion":"250"}}}`
	pods <- "end"
	pods <- `{"type":"MODIFIED","object":` + strings.Replace(podJSON("cart", "251"), `"Ready","status":"True"`, `"Ready","status":"False"`, 1) + `}`
	f.waitFor(t, "a pod that is no longer ready", func(u update) bool { return u.snap != nil && u.snap.NotReadyCount == 1 })
	if cluster.countAsked("/api/v1/pods?allowWatchBookmarks=true&resourceVersion=250") != 1 {
		t.Error("the next watch did not continue from the bookmark")
	}

	cluster.set(func() { cluster.objects["/api/v1/pods"] = []string{podJSON("shop", "300")} })
	pods <- `{"type":"ERROR","object":{"kind":"Status","code":410,"message":"too old resource version"}}`
	f.waitFor(t, "the pods from a new list", hasPods("shop"))
}

func TestFollowReportsALostClusterAndRecovers(t *testing.T) {
	cluster := newFakeCluster(t)
	f := follow(t, cluster.URL, true)
	f.waitFor(t, "a pod", hasPods("shop"))

	cluster.set(func() { cluster.refused["/version"] = http.StatusUnauthorized })
	lost := f.waitFor(t, "a reason", func(u update) bool { return u.err != nil })
	if lost.err.Error() != "the cluster refused the login" {
		t.Errorf("reason = %q", lost.err)
	}
	cluster.set(func() {
		delete(cluster.refused, "/version")
		cluster.objects["/api/v1/pods"] = []string{podJSON("wiki", "9")}
	})
	back := f.waitFor(t, "a snapshot", func(u update) bool { return u.snap != nil })
	if podNames(back) != "wiki" {
		t.Errorf("the first snapshot after the outage shows %q, which is from before it", podNames(back))
	}
}

func TestFollowNeedsNodesAndPods(t *testing.T) {
	cluster := newFakeCluster(t)
	cluster.set(func() { cluster.refused["/api/v1/nodes"] = http.StatusForbidden })
	f := follow(t, cluster.URL, true)
	lost := f.waitFor(t, "a reason", func(u update) bool { return u.err != nil })
	if lost.err.Error() != "read nodes: refused with 403" {
		t.Errorf("reason = %q", lost.err)
	}
}

func TestFollowStopsAtAnotherClusterWithTheSameName(t *testing.T) {
	cluster := newFakeCluster(t)
	t.Setenv("FAKE_KUBECTL_SERVER", cluster.URL)
	f := followAs(t, model.ContextInfo{ID: "test", Server: "https://10.0.0.1:6443"}, true)
	lost := f.waitFor(t, "a reason", func(u update) bool { return u.err != nil })
	if want := "context test now leads to " + cluster.URL + ". Restart Culture to follow it"; lost.err.Error() != want {
		t.Errorf("reason = %q, want %q", lost.err, want)
	}
	if n := cluster.countAsked(""); n != 0 {
		t.Errorf("Culture asked the other cluster %d times", n)
	}
}

func TestFollowAsksForNoLoginWhileNobodyLooks(t *testing.T) {
	cluster := newFakeCluster(t)
	cluster.set(func() { cluster.refused["/version"] = http.StatusUnauthorized })
	f := follow(t, cluster.URL, false)
	f.waitFor(t, "a reason", func(u update) bool { return u.err != nil })
	time.Sleep(3 * retryFirst / 2)
	if n := cluster.countAsked("/version"); n != 1 {
		t.Errorf("asked for a login %d times, want 1", n)
	}
	cluster.set(func() { delete(cluster.refused, "/version") })
	f.watched <- true
	f.waitFor(t, "a pod once somebody looks", hasPods("shop"))
}

func TestProxyFailuresAreExplained(t *testing.T) {
	t.Setenv("FAKE_KUBECTL_SERVER", "http://127.0.0.1:1")
	client := NewClient("")
	client.KubectlBin = os.Args[0]
	p, err := client.startProxy(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.ping(context.Background(), time.Second); err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("a cluster that is off gives %v", err)
	}
	p.close()
	if err := p.ping(context.Background(), time.Second); err == nil || err.Error() != "kubectl proxy stopped" {
		t.Errorf("a proxy that stopped gives %v", err)
	}

	t.Setenv("FAKE_KUBECTL_FAILS", `context "tset" does not exist`)
	if _, err := client.startProxy(context.Background(), "tset"); err == nil || err.Error() != `context "tset" does not exist` {
		t.Errorf("a wrong context gives %v", err)
	}
	client.KubectlBin = "kubectl-that-is-not-there"
	if _, err := client.startProxy(context.Background(), "test"); err == nil || !strings.Contains(err.Error(), "is not installed") {
		t.Errorf("a missing kubectl gives %v", err)
	}
}

func TestProxyUsesASecretPathWithoutASocket(t *testing.T) {
	cluster := newFakeCluster(t)
	t.Setenv("FAKE_KUBECTL_SERVER", cluster.URL)
	deep := t.TempDir() + "/" + strings.Repeat("d", maxSocketPath)
	if err := os.Mkdir(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", deep)
	client := NewClient("")
	client.KubectlBin = os.Args[0]
	p, err := client.startProxy(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	if len(strings.TrimPrefix(p.base, "http://localhost/")) < 20 {
		t.Errorf("base = %q, want a secret in it", p.base)
	}
	if err := p.ping(context.Background(), time.Second); err != nil {
		t.Error(err)
	}
}

func TestLogsAndEventsGoThroughTheProxy(t *testing.T) {
	cluster := newFakeCluster(t)
	cluster.set(func() {
		events, _ := json.Marshal(map[string]string{"type": "Warning", "reason": "BackOff", "lastTimestamp": time.Now().Format(time.RFC3339)})
		cluster.watches["/api/v1/namespaces/d/events"] = make(chan string)
		cluster.objects["/api/v1/namespaces/d/events"] = []string{string(events)}
	})
	t.Setenv("FAKE_KUBECTL_SERVER", cluster.URL)
	client := NewClient("")
	client.KubectlBin = os.Args[0]
	found, err := client.FetchEvents(context.Background(), "test", "d", "Pod", "shop-1")
	if err != nil || len(found) != 1 || found[0].Reason != "BackOff" {
		t.Errorf("events = %+v, %v", found, err)
	}
	if cluster.countAsked("fieldSelector=involvedObject.name%3Dshop-1%2CinvolvedObject.kind%3DPod") != 1 {
		t.Errorf("asked %q", cluster.asked)
	}
	_, err = client.FetchLogs(context.Background(), "test", model.LogQuery{Namespace: "d", Pod: "shop-1", Container: "app", Earlier: true})
	if err == nil || cluster.countAsked("/api/v1/namespaces/d/pods/shop-1/log?container=app&previous=true&tailLines=2000&timestamps=true") != 1 {
		t.Errorf("asked %q, %v", cluster.asked, err)
	}
}

func TestFollowReadsWorkloads(t *testing.T) {
	const (
		replicaSets = "/apis/apps/v1/replicasets"
		cronJobs    = "/apis/batch/v1/cronjobs"
	)
	cron := func(version, status string) string {
		return `{"metadata":{"name":"backup","namespace":"d","uid":"c1","resourceVersion":"` + version + `"},"status":{"lastScheduleTime":"2026-12-24T08:00:00Z"` + status + `}}`
	}
	copyOf := func(name, version string) string {
		return strings.Replace(podJSON(name, version), `"namespace":"d"`, `"namespace":"d","ownerReferences":[{"kind":"ReplicaSet","name":"web-1"}]`, 1)
	}
	cluster := newFakeCluster(t)
	cluster.set(func() {
		cluster.watches[replicaSets], cluster.watches[cronJobs] = make(chan string), make(chan string)
		cluster.objects[replicaSets] = []string{`{"metadata":{"name":"web-1","namespace":"d","resourceVersion":"3"},"spec":{"replicas":2}}`}
		cluster.objects[cronJobs] = []string{cron("4", "")}
		cluster.objects["/api/v1/pods"] = []string{copyOf("web-1-a", "1")}
	})
	f := follow(t, cluster.URL, true)
	first := f.waitFor(t, "a missing copy", hasPods("web-1,web-1-a"))
	if first.snap.NotReadyCount != 1 || !first.snap.CronJobs[0].Failing {
		t.Errorf("%d not ready, scheduled jobs %+v", first.snap.NotReadyCount, first.snap.CronJobs)
	}

	cluster.watches["/api/v1/pods"] <- `{"type":"ADDED","object":` + copyOf("web-1-b", "101") + `}`
	f.waitFor(t, "both copies", hasPods("web-1-a,web-1-b"))

	cluster.watches[cronJobs] <- `{"type":"MODIFIED","object":` + cron("102", `,"active":[{"name":"backup-2"}]`) + `}`
	f.waitFor(t, "a run that does not hide the failure", func(u update) bool {
		return u.snap != nil && u.snap.CronJobs[0].Running && u.snap.CronJobs[0].Failing
	})
	cluster.watches[cronJobs] <- `{"type":"MODIFIED","object":` + cron("103", `,"lastSuccessfulTime":"2026-12-24T08:00:09Z"`) + `}`
	f.waitFor(t, "a success", func(u update) bool { return u.snap != nil && !u.snap.CronJobs[0].Failing })
}
