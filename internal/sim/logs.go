package sim

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

const (
	steadyRun   = 3 * time.Hour
	crashingRun = 70 * time.Second
)

func crash(reason string, startedAt, endedAt time.Time) *model.RunEnd {
	end := &model.RunEnd{Reason: "Error", ExitCode: 1, StartedAt: startedAt, EndedAt: endedAt}
	if reason == "OOMKilled" {
		end.Reason, end.ExitCode = reason, 137
	}
	return end
}

// Logs returns synthetic log lines that fit how the simulated container runs and how it ended.
func Logs(_ context.Context, contextID string, q model.LogQuery) (*model.LogPart, error) {
	snap, err := Snapshot(contextID)
	if err != nil {
		return nil, err
	}
	for _, n := range snap.Nodes {
		for _, p := range n.Pods {
			if p.Name == q.Pod && p.NS == q.Namespace {
				return containerLog(p.Containers[0], q.Earlier, snap.UpdatedAt)
			}
		}
	}
	return nil, fmt.Errorf("pod %q not found", q.Pod)
}

func containerLog(c model.ContainerInfo, earlier bool, now time.Time) (*model.LogPart, error) {
	end := c.LastRun
	if earlier {
		end = c.EarlierRun
		if end == nil {
			return nil, fmt.Errorf("container %q has no earlier run", c.Name)
		}
	}
	if end == nil {
		if c.StartedAt.IsZero() {
			return nil, fmt.Errorf("container %q is waiting to start: %s", c.Name, c.State)
		}
		return &model.LogPart{Lines: steadyLines(c.StartedAt, now)}, nil
	}
	lines := append(steadyLines(end.StartedAt, end.EndedAt), lastWords(end)...)
	slices.SortStableFunc(lines, func(a, b model.LogLine) int { return cmp.Compare(a.At.UnixNano(), b.At.UnixNano()) })
	return &model.LogPart{Lines: lines}, nil
}

// steadyLines is what every healthy run prints. It covers the start and at most the last half hour.
func steadyLines(startedAt, until time.Time) []model.LogLine {
	var lines []model.LogLine
	say := func(at time.Time, format string, args ...any) {
		lines = append(lines, model.LogLine{At: at, Text: fmt.Sprintf(format, args...)})
	}
	say(startedAt, "info starting version=2.4.0")
	say(startedAt.Add(400*time.Millisecond), "info listening on :8080")
	first := until.Add(-30 * time.Minute)
	if startedAt.After(first) {
		first = startedAt
	}
	for i, at := 1, first.Add(8*time.Second); at.Before(until); i, at = i+1, at.Add(8*time.Second) {
		say(at, "info handled %d requests errors=0 p95=%d.%dms", 180+(i*37)%240, 11+i%9, i%10)
		if i%4 == 0 {
			say(at.Add(time.Second), "info health check ok latency=%d.%dms", 1+i%3, (i*3)%10)
		}
	}
	return lines
}

func lastWords(end *model.RunEnd) []model.LogLine {
	before := func(d time.Duration, format string, args ...any) model.LogLine {
		return model.LogLine{At: end.EndedAt.Add(-d), Text: fmt.Sprintf(format, args...)}
	}
	if end.Reason != "OOMKilled" {
		return []model.LogLine{
			before(9*time.Second, "warn connection to queue-db.jobs.svc:5432 refused, attempt 1 of 3"),
			before(6*time.Second, "warn connection to queue-db.jobs.svc:5432 refused, attempt 2 of 3"),
			before(2*time.Second, "warn connection to queue-db.jobs.svc:5432 refused, attempt 3 of 3"),
			before(100*time.Millisecond, "fatal giving up, no database"),
		}
	}
	lines := []model.LogLine{before(26*time.Second, "info invoice export started rows=1840221")}
	for i := range 6 {
		lines = append(lines, before(time.Duration(21-3*i)*time.Second, "warn invoice buffer grew to %d MiB", 96+i*28))
	}
	return append(lines, before(300*time.Millisecond, "error cannot allocate a 16 MiB page, the limit is 256 MiB"))
}
