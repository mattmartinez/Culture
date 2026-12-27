package k8s

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

const (
	settleTime = 250 * time.Millisecond
	settleMax  = time.Second
	idlePoll   = time.Minute

	answerTime = 5 * time.Second
	usageTime  = 4 * time.Second
	// A first request may have to wait for a login in the browser. kubectl itself gives up on a silent
	// address after 30 seconds and then says why.
	loginTime = 35 * time.Second

	retryFirst   = time.Second
	retryWatched = 10 * time.Second
	retryIdle    = 5 * time.Minute
)

// follower keeps one cluster's objects current over a kubectl proxy and starts a new proxy when that fails.
type follower struct {
	client   *Client
	cluster  model.ContextInfo
	poll     time.Duration
	onUpdate func(*model.ClusterSnapshot, error)

	watched   <-chan bool
	isWatched bool

	nodes        mirror[kubeNode]
	pods         mirror[kubePod]
	services     mirror[kubeService]
	ingresses    mirror[kubeIngress]
	volumeClaims mirror[kubePVC]
	certificates mirror[kubeCert]
	deployments  mirror[kubeWorkload]
	replicaSets  mirror[kubeWorkload]
	statefulSets mirror[kubeWorkload]
	daemonSets   mirror[kubeWorkload]
	jobs         mirror[kubeWorkload]
	cronJobs     mirror[kubeCronJob]
	nodeUsage    mirror[kubeNodeMetrics]
	podUsage     mirror[kubePodMetrics]

	absences absences
	failures openFailures

	mu      sync.Mutex
	problem error

	changed chan struct{}
	due     chan struct{}
}

type followable interface {
	follow(ctx context.Context, p *proxy, onChange func()) error
	reset()
	status() (isDone bool, missing *model.MissingSource)
}

// Follow reads one cluster until ctx ends. It calls onUpdate, one call at a time, with a snapshot after
// each change and at every poll, or with an error while the cluster does not answer. While watched says
// that nobody is looking, it polls once a minute, retries less often, and never asks for a new login.
func (c *Client) Follow(ctx context.Context, cluster model.ContextInfo, poll time.Duration, watched <-chan bool, onUpdate func(*model.ClusterSnapshot, error)) {
	named := func(name string) source { return source{name: name, context: cluster.ID} }
	f := &follower{
		client:       c,
		cluster:      cluster,
		poll:         poll,
		onUpdate:     onUpdate,
		watched:      watched,
		nodes:        mirror[kubeNode]{source: named("nodes"), path: "/api/v1/nodes", required: true},
		pods:         mirror[kubePod]{source: named("pods"), path: "/api/v1/pods", required: true},
		services:     mirror[kubeService]{source: named("services"), path: "/api/v1/services"},
		ingresses:    mirror[kubeIngress]{source: named("ingresses"), path: "/apis/networking.k8s.io/v1/ingresses"},
		volumeClaims: mirror[kubePVC]{source: named("volume claims"), path: "/api/v1/persistentvolumeclaims"},
		certificates: mirror[kubeCert]{source: named("certificates"), path: "/apis/cert-manager.io/v1/certificates"},
		deployments:  mirror[kubeWorkload]{source: named("deployments"), path: "/apis/apps/v1/deployments"},
		replicaSets:  mirror[kubeWorkload]{source: named("replica sets"), path: "/apis/apps/v1/replicasets"},
		statefulSets: mirror[kubeWorkload]{source: named("stateful sets"), path: "/apis/apps/v1/statefulsets"},
		daemonSets:   mirror[kubeWorkload]{source: named("daemon sets"), path: "/apis/apps/v1/daemonsets"},
		jobs:         mirror[kubeWorkload]{source: named("jobs"), path: "/apis/batch/v1/jobs"},
		cronJobs:     mirror[kubeCronJob]{source: named("scheduled jobs"), path: "/apis/batch/v1/cronjobs"},
		nodeUsage:    mirror[kubeNodeMetrics]{source: named("node metrics"), path: "/apis/metrics.k8s.io/v1beta1/nodes"},
		podUsage:     mirror[kubePodMetrics]{source: named("pod metrics"), path: "/apis/metrics.k8s.io/v1beta1/pods"},
		absences:     absences{context: cluster.ID},
		failures:     openFailures{},
		changed:      make(chan struct{}, 1),
		due:          make(chan struct{}, 1),
	}
	slog.Info("following a cluster", "context", cluster.ID)
	f.run(ctx)
	slog.Info("stopped following a cluster", "context", cluster.ID)
}

func (f *follower) run(ctx context.Context) {
	var publishing sync.WaitGroup
	publishing.Add(1)
	go func() {
		defer publishing.Done()
		f.publish(ctx)
	}()
	defer publishing.Wait()

	delay := retryFirst
	for {
		started := time.Now()
		err := f.session(ctx)
		if ctx.Err() != nil {
			return
		}
		f.setProblem(err)
		if time.Since(started) > idlePoll {
			delay = retryFirst
		}
		longest := retryIdle
		if f.isWatched {
			longest = retryWatched
		}
		wait := min(delay, longest)
		var lost *linkError
		if errors.As(err, &lost) && lost.needsLogin && !f.isWatched {
			// A login helper may open a browser window, which helps nobody at night.
			slog.Info("waiting for somebody to look before the next login", "context", f.cluster.ID)
			wait = 0
		}
		delay = min(2*delay, longest)
		if f.rest(ctx, wait) {
			delay = retryFirst
		}
	}
}

// session follows the cluster over one kubectl proxy. It returns when the link fails or ctx ends.
func (f *follower) session(ctx context.Context) error {
	if err := f.checkAddress(ctx); err != nil {
		return err
	}
	p, err := f.client.startProxy(ctx, f.cluster.ID)
	if err != nil {
		return err
	}
	defer p.close()

	slow := time.AfterFunc(answerTime, func() { f.setProblem(&linkError{reason: "it has not answered yet"}) })
	err = p.ping(ctx, loginTime)
	slow.Stop()
	if err != nil {
		return err
	}
	f.client.lend(f.cluster.ID, p)
	defer f.client.lend(f.cluster.ID, nil)

	ctx, fail := context.WithCancelCause(ctx)
	var running sync.WaitGroup
	defer running.Wait()
	defer fail(nil)
	for _, kind := range f.kinds() {
		kind.reset()
	}
	for _, kind := range f.watchedKinds() {
		running.Add(1)
		go func() {
			defer running.Done()
			if err := kind.follow(ctx, p, func() { signal(f.changed) }); err != nil {
				fail(err)
			}
		}()
	}

	for {
		interval := idlePoll
		if f.isWatched {
			interval = f.poll
		}
		next := time.Now().Add(interval)
		if err := f.check(ctx, p); err != nil {
			fail(err)
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		f.setProblem(nil)
		f.rest(ctx, max(time.Until(next), time.Millisecond))
	}
}

// checkAddress refuses to go on when the kubeconfig sends the context to another cluster by now.
// A new proxy would follow it there, and one cluster would continue the history of the other.
func (f *follower) checkAddress(ctx context.Context) error {
	contexts, err := f.client.ListContexts(ctx)
	if err != nil {
		return err
	}
	for _, c := range contexts {
		if c.ID == f.cluster.ID && c.Server != f.cluster.Server {
			return fmt.Errorf("context %s now leads to %s. Restart Culture to follow it", c.ID, c.Server)
		}
	}
	return nil
}

// check proves that the cluster still answers, and reads the usage on the way.
func (f *follower) check(ctx context.Context, p *proxy) error {
	var reading sync.WaitGroup
	reading.Add(2)
	go func() {
		defer reading.Done()
		f.nodeUsage.refresh(ctx, p)
	}()
	go func() {
		defer reading.Done()
		f.podUsage.refresh(ctx, p)
	}()
	err := p.ping(ctx, answerTime)
	reading.Wait()
	return err
}

// rest waits for the given time, or without a limit for zero. A new viewer ends the wait early.
func (f *follower) rest(ctx context.Context, d time.Duration) (isWoken bool) {
	var over <-chan time.Time
	if d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		over = timer.C
	}
	for {
		select {
		case <-ctx.Done():
			return false
		case <-over:
			return false
		case f.isWatched = <-f.watched:
			if f.isWatched {
				return true
			}
		}
	}
}

func (f *follower) setProblem(err error) {
	f.mu.Lock()
	before := f.problem
	f.problem = err
	f.mu.Unlock()
	switch {
	case err == nil && before != nil:
		slog.Info("the cluster answers again", "context", f.cluster.ID)
	case err != nil && (before == nil || before.Error() != err.Error()):
		slog.Warn("can't read the cluster", "context", f.cluster.ID, "reason", err)
	}
	signal(f.due)
}

func (f *follower) publish(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.due:
		case <-f.changed:
			f.settle(ctx)
		}
		if snap, err := f.look(); snap != nil || err != nil {
			f.onUpdate(snap, err)
		}
	}
}

// settle waits until the changes stop for a moment, so one step of a rollout makes one update.
func (f *follower) settle(ctx context.Context) {
	limit := time.After(settleMax)
	for {
		select {
		case <-ctx.Done():
			return
		case <-limit:
			return
		case <-time.After(settleTime):
			return
		case <-f.changed:
		}
	}
}

// look builds a snapshot from the copies. It returns nothing until every kind of object has been read.
func (f *follower) look() (*model.ClusterSnapshot, error) {
	f.mu.Lock()
	problem := f.problem
	f.mu.Unlock()
	if problem != nil {
		return nil, problem
	}
	var missing []model.MissingSource
	for _, kind := range f.kinds() {
		isDone, reason := kind.status()
		if !isDone {
			return nil, nil
		}
		if reason != nil {
			missing = append(missing, *reason)
		}
	}
	objs := clusterObjects{
		nodes:        f.nodes.all(),
		pods:         f.pods.all(),
		services:     f.services.all(),
		ingresses:    f.ingresses.all(),
		volumeClaims: f.volumeClaims.all(),
		certificates: f.certificates.all(),
		deployments:  f.deployments.all(),
		replicaSets:  f.replicaSets.all(),
		statefulSets: f.statefulSets.all(),
		daemonSets:   f.daemonSets.all(),
		jobs:         f.jobs.all(),
		cronJobs:     f.cronJobs.all(),
		nodeMetrics:  f.nodeUsage.all(),
		podMetrics:   f.podUsage.all(),
		missing:      missing,
	}
	objs.metricsReady = len(objs.nodeMetrics) > 0 || len(objs.podMetrics) > 0
	now := time.Now().UTC()
	objs.pods = append(objs.pods, f.absences.find(objs, now)...)
	snap := buildSnapshot(f.cluster.ID, f.cluster.Cluster, objs, now)
	f.failures.keep(snap.CronJobs)
	return snap, nil
}

func (f *follower) watchedKinds() []followable {
	return []followable{
		&f.nodes, &f.pods, &f.services, &f.ingresses, &f.volumeClaims, &f.certificates,
		&f.deployments, &f.replicaSets, &f.statefulSets, &f.daemonSets, &f.jobs, &f.cronJobs,
	}
}

func (f *follower) kinds() []followable {
	return append([]followable{&f.nodeUsage, &f.podUsage}, f.watchedKinds()...)
}

// ping asks for the version of the cluster. Any answer from the Kubernetes API will do.
func (p *proxy) ping(ctx context.Context, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := p.read(ctx, "/version", nil, &struct{}{})
	var refused *apiError
	if errors.As(err, &refused) && refused.Code != http.StatusNotFound {
		return nil
	}
	return err
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
