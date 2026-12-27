package sim

import (
	"context"
	"strings"
	"testing"

	"github.com/mattmartinez/Culture/internal/model"
)

func TestLogsFitHowTheContainerEnded(t *testing.T) {
	for _, scene := range Contexts() {
		snap, err := Snapshot(scene.ID)
		if err != nil {
			t.Fatal(err)
		}
		withEarlierRun := 0
		for _, n := range snap.Nodes {
			for _, p := range n.Pods {
				c := p.Containers[0]
				query := model.LogQuery{Namespace: p.NS, Pod: p.Name, Container: c.Name, Earlier: c.EarlierRun != nil}
				part, err := Logs(context.Background(), scene.ID, query)
				if p.Mode == model.PodModeStarting || p.Mode == model.PodModeMissing {
					if err == nil {
						t.Errorf("%s: a container that has not started has a log", p.Name)
					}
					continue
				}
				if err != nil {
					t.Errorf("%s: %v", p.Name, err)
					continue
				}
				if c.EarlierRun != nil {
					withEarlierRun++
				}
				crashed := c.LastRun != nil || c.EarlierRun != nil
				last := part.Lines[len(part.Lines)-1].Text
				if ended := strings.HasPrefix(last, "error") || strings.HasPrefix(last, "fatal"); ended != crashed {
					t.Errorf("%s: crashed is %v, but its last line is %q", p.Name, crashed, last)
				}
			}
		}
		if withEarlierRun != 1 {
			t.Errorf("%s: %d containers run again after a crash, want 1", scene.ID, withEarlierRun)
		}
	}
}
