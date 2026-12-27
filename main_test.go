package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/mattmartinez/Culture/internal/model"
)

type kubeconfig struct {
	contexts []model.ContextInfo
	err      error
}

func (k kubeconfig) ListContexts(context.Context) ([]model.ContextInfo, error) {
	return k.contexts, k.err
}

func TestStartContext(t *testing.T) {
	staging := model.ContextInfo{ID: "staging", Label: "staging", Server: "https://10.0.0.1:6443"}
	prod := model.ContextInfo{ID: "prod", Label: "prod", Server: "https://10.0.0.2:6443", Current: true}
	two := kubeconfig{contexts: []model.ContextInfo{staging, prod}}
	none := kubeconfig{err: errors.New("no clusters found in ~/.kube/config")}
	cases := []struct {
		name    string
		live    kubeconfig
		wanted  string
		demo    bool
		want    model.ContextInfo
		wantErr string
	}{
		{"current context by default", two, "", false, prod, ""},
		{"named context", two, "staging", false, staging, ""},
		{"typo", two, "stagng", false, model.ContextInfo{}, `context "stagng" is not in your kubeconfig, which has staging, prod`},
		{"typo in demo mode", two, "stagng", true, model.ContextInfo{}, "stagng"},
		{"no kubeconfig", none, "", false, model.ContextInfo{}, "no clusters found in ~/.kube/config. Start with --demo"},
		{"no kubeconfig in demo mode", none, "", true, model.ContextInfo{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := startContext(context.Background(), tc.live, tc.wanted, tc.demo)
			if got != tc.want {
				t.Errorf("context = %+v, want %+v", got, tc.want)
			}
			if (err != nil) != (tc.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) {
				t.Errorf("error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestOpenRecordings(t *testing.T) {
	if store, err := openRecordings("", 0); store != nil || err != nil {
		t.Errorf("days=0 gave %v, %v, want nil, nil", store, err)
	}
	if _, err := openRecordings("", -1); err == nil {
		t.Error("days=-1 succeeded")
	}
	store, err := openRecordings(t.TempDir(), 7)
	if store == nil || err != nil {
		t.Errorf("openRecordings gave %v, %v", store, err)
	}
}

func TestOwnNames(t *testing.T) {
	names := ownNames("Box.lan:7314", "culture.lan, Culture.example")
	for _, want := range []string{"box.lan", "culture.lan", "culture.example"} {
		if !slices.Contains(names, want) {
			t.Errorf("names = %v, want %q in it", names, want)
		}
	}
	if slices.Contains(ownNames(":7314", ""), "") {
		t.Error("an empty name would let any request without a host through")
	}
}
