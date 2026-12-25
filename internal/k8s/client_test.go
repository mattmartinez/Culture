package k8s

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestContextLabelsStayWholeAndDifferent(t *testing.T) {
	const raw = `{
		"current-context": "gke_shop-prod_us-central1_web",
		"contexts": [
			{"name": "homelab", "context": {"cluster": "homelab"}},
			{"name": "gke_shop-prod_us-central1_web", "context": {"cluster": "gke_shop-prod_us-central1_web"}},
			{"name": "arn:aws:eks:us-east-1:111122223333:cluster/payments-production-east", "context": {"cluster": "arn:aws:eks:us-east-1:111122223333:cluster/payments-production-east"}},
			{"name": "arn:aws:eks:us-east-1:111122223333:cluster/store", "context": {"cluster": "arn:aws:eks:us-east-1:111122223333:cluster/store"}},
			{"name": "arn:aws:eks:eu-west-1:111122223333:cluster/store", "context": {"cluster": "arn:aws:eks:eu-west-1:111122223333:cluster/store"}},
			{"name": "bare", "context": {}}
		]
	}`
	var view kubeConfigView
	if err := json.Unmarshal([]byte(raw), &view); err != nil {
		t.Fatal(err)
	}
	want := []struct{ label, cluster string }{
		{"homelab", "homelab"},
		{"web", "web"},
		{"payments-production-east", "payments-production-east"},
		{"arn:aws:eks:us-east-1:111122223333:cluster/store", "store"},
		{"arn:aws:eks:eu-west-1:111122223333:cluster/store", "store"},
		{"bare", "bare"},
	}
	got := view.contexts()
	for i, w := range want {
		if got[i].Label != w.label || got[i].Cluster != w.cluster {
			t.Errorf("context %q has label %q and cluster %q, want %q and %q", got[i].ID, got[i].Label, got[i].Cluster, w.label, w.cluster)
		}
		if isCurrent := i == 1; got[i].Current != isCurrent {
			t.Errorf("context %q: current is %v", got[i].ID, got[i].Current)
		}
	}
}

func TestParseLogPart(t *testing.T) {
	part := parseLogPart("2026-12-24T09:00:00.25Z \x1b[31merror\x1b[0m disk full\r\n2026-12-24T09:00:01Z \nunable to retrieve container logs\n", false)
	if len(part.Lines) != 3 || part.Cut {
		t.Fatalf("got %d lines, cut %v; want 3 whole lines", len(part.Lines), part.Cut)
	}
	if want := time.Date(2026, 12, 24, 9, 0, 0, 250e6, time.UTC); !part.Lines[0].At.Equal(want) || part.Lines[0].Text != "error disk full" {
		t.Errorf("first line = %+v", part.Lines[0])
	}
	if part.Lines[1].Text != "" || part.Lines[1].At.IsZero() {
		t.Errorf("an empty line with a time = %+v", part.Lines[1])
	}
	if !part.Lines[2].At.IsZero() || part.Lines[2].Text != "unable to retrieve container logs" {
		t.Errorf("a line without a time = %+v", part.Lines[2])
	}
	if empty := parseLogPart("", false); empty.Lines == nil || len(empty.Lines) != 0 {
		t.Errorf("an empty log = %+v, want an empty list", empty)
	}
}

func TestLogPartsStayWithinTheirLimit(t *testing.T) {
	const line = "2026-12-24T09:00:00Z request handled\n"
	if part := parseLogPart(strings.Repeat(line, logLines), false); len(part.Lines) != logLines || !part.Cut {
		t.Errorf("a full end part has %d lines, cut %v", len(part.Lines), part.Cut)
	}
	if part := parseLogPart(strings.Repeat(line, logLines+5), true); len(part.Lines) != logLines || !part.Cut {
		t.Errorf("a long start part has %d lines, cut %v", len(part.Lines), part.Cut)
	}
	wide := strings.Repeat("2026-12-24T09:00:00Z "+strings.Repeat("x", 9000)+"\n", 50)[:logStartBytes]
	part := parseLogPart(wide, true)
	if last := part.Lines[len(part.Lines)-1]; len(last.Text) != 9000 || !part.Cut {
		t.Errorf("the last line of a start part has %d letters, cut %v; want whole lines only", len(last.Text), part.Cut)
	}
}
