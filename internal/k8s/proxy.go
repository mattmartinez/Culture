package k8s

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// readablePaths lists everything Culture may read. Secrets are not on the list.
var readablePaths = []string{
	`^/version$`,
	`^/api/v1/(nodes|pods|services|persistentvolumeclaims|events)$`,
	`^/api/v1/namespaces/[^/]+/events$`,
	`^/api/v1/namespaces/[^/]+/pods/[^/]+/log$`,
	`^/apis/apps/v1/(deployments|replicasets|statefulsets|daemonsets)$`,
	`^/apis/batch/v1/(jobs|cronjobs)$`,
	`^/apis/networking\.k8s\.io/v1/ingresses$`,
	`^/apis/cert-manager\.io/v1/certificates$`,
	`^/apis/metrics\.k8s\.io/v1beta1/(nodes|pods)$`,
}

const (
	proxyStart = 15 * time.Second
	// macOS allows the shortest socket paths, with 104 bytes.
	maxSocketPath = 100
)

// linkError reports that the cluster did not answer or refused the login.
// Every other error concerns only what one request asked for.
type linkError struct {
	reason     string
	needsLogin bool
}

func (e *linkError) Error() string { return e.reason }

// apiError is an answer from the Kubernetes API that is not the wanted one, such as a missing permission.
type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *apiError) Error() string { return e.Message }

func hasCode(err error, code int) bool {
	var refused *apiError
	return errors.As(err, &refused) && refused.Code == code
}

// proxy is one running "kubectl proxy". It signs in the way kubectl does, so cloud logins and client
// certificates work, and it lets nothing through except reads of the paths above.
type proxy struct {
	base   string
	client *http.Client
	notes  *lastNotes
	close  func()
}

func (c *Client) startProxy(ctx context.Context, contextID string) (*proxy, error) {
	dir, err := os.MkdirTemp("", "culture-")
	if err != nil {
		return nil, fmt.Errorf("make a folder for the kubectl socket: %w", err)
	}
	network, address, base := "unix", filepath.Join(dir, "kubectl.sock"), "http://localhost"
	listen := []string{"--unix-socket=" + address}
	if runtime.GOOS == "windows" || len(address) > maxSocketPath {
		// Other programs on this machine can reach a port, so the path has to be a secret.
		secret := "/" + rand.Text()
		network, base = "tcp", base+secret
		listen = []string{"--address=127.0.0.1", "--port=0", "--api-prefix=" + secret + "/"}
	}

	ctx, stop := context.WithCancel(ctx)
	args := append([]string{"proxy", "--append-server-path", "--reject-methods=^[^G]", "--accept-paths=" + strings.Join(readablePaths, ",")}, listen...)
	cmd := exec.CommandContext(ctx, c.KubectlBin, c.buildArgs(contextID, args...)...)
	stopWithCulture(cmd)
	notes := &lastNotes{}
	cmd.Stderr = notes
	stdout, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		stop()
		_ = os.RemoveAll(dir)
		return nil, c.explainStart(err)
	}
	closeAll := sync.OnceFunc(func() {
		stop()
		_ = cmd.Wait()
		_ = os.RemoveAll(dir)
		slog.Debug("kubectl proxy stopped", "context", contextID)
	})

	firstLine := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		firstLine <- strings.TrimSpace(line)
		_, _ = io.Copy(io.Discard, stdout)
	}()
	var greeting string
	select {
	case greeting = <-firstLine:
	case <-time.After(proxyStart):
		closeAll()
		return nil, &linkError{reason: fmt.Sprintf("kubectl proxy did not start within %s", proxyStart)}
	case <-ctx.Done():
		closeAll()
		return nil, ctx.Err()
	}
	served, ok := strings.CutPrefix(greeting, "Starting to serve on ")
	if !ok {
		closeAll()
		return nil, &linkError{reason: firstNonEmpty(notes.String(), greeting, "kubectl proxy stopped right away")}
	}
	if network == "tcp" {
		address = served
	}
	slog.Debug("kubectl proxy started", "context", contextID, "address", address)

	return &proxy{
		base:  base,
		notes: notes,
		close: closeAll,
		client: &http.Client{
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, network, address)
				},
				MaxIdleConnsPerHost: len(readablePaths),
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (c *Client) explainStart(err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%s is not installed or not on the PATH", c.KubectlBin)
	}
	return fmt.Errorf("start %s: %w", c.KubectlBin, err)
}

// open sends one read to the cluster. The caller closes the answer.
func (p *proxy) open(ctx context.Context, path string, query url.Values) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+path+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := p.client.Do(req)
	switch {
	case errors.Is(err, context.Canceled):
		return nil, err
	case errors.Is(err, context.DeadlineExceeded):
		return nil, &linkError{reason: "the cluster took too long to answer"}
	case err != nil:
		return nil, &linkError{reason: firstNonEmpty(p.notes.String(), "kubectl proxy stopped")}
	case res.StatusCode == http.StatusOK:
		return res.Body, nil
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 16<<10))
	return nil, p.explain(res, body)
}

// explain tells an answer of the Kubernetes API from one that never reached it. The API answers in JSON,
// except for a kind of object it does not serve.
func (p *proxy) explain(res *http.Response, body []byte) error {
	if res.StatusCode == http.StatusUnauthorized {
		return &linkError{reason: "the cluster refused the login", needsLogin: true}
	}
	var refused apiError
	if json.Unmarshal(body, &refused) == nil && refused.Message != "" {
		return &refused
	}
	if res.StatusCode == http.StatusNotFound {
		return &apiError{Code: http.StatusNotFound, Message: "the cluster does not serve this"}
	}
	text := strings.TrimSpace(string(body))
	if res.StatusCode != http.StatusInternalServerError || text == "" {
		return &linkError{reason: "the server answered " + res.Status}
	}
	// kubectl writes its own errors this way. A login helper prints the useful part to its error output.
	lost := &linkError{reason: text, needsLogin: strings.Contains(text, "getting credentials")}
	if note := p.notes.String(); note != "" {
		lost.reason = note + ". " + text
	}
	return lost
}

func (p *proxy) read(ctx context.Context, path string, query url.Values, into any) error {
	body, err := p.open(ctx, path, query)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	if err := json.NewDecoder(body).Decode(into); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return &linkError{reason: "the cluster took too long to answer"}
		}
		return fmt.Errorf("parse the answer: %w", err)
	}
	return nil
}

var kubectlLogLine = regexp.MustCompile(`^[IWEF]\d{4} `)

// lastNotes keeps the last lines that kubectl or a login helper printed, without kubectl's own log.
type lastNotes struct {
	mu    sync.Mutex
	lines []string
}

func (n *lastNotes) Write(p []byte) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for line := range strings.Lines(string(p)) {
		line = strings.TrimSpace(line)
		slog.Debug("kubectl printed", "line", line)
		if line != "" && !kubectlLogLine.MatchString(line) {
			n.lines = append(n.lines, line)
		}
	}
	n.lines = n.lines[max(0, len(n.lines)-3):]
	return len(p), nil
}

func (n *lastNotes) String() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return strings.TrimPrefix(strings.Join(n.lines, " "), "error: ")
}
