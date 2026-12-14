package e2e

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestPackageStableHead(t *testing.T) {
	tests := []struct {
		name     string
		response string
		want     string
		wantErr  bool
	}{
		{
			name:     "stable head rather than highest version or default channel",
			response: `{"name":"marin3r","defaultChannelName":"fast","channels":[{"name":"fast","csvName":"marin3r.v0.99.0"},{"name":"stable","csvName":"marin3r.v0.13.6"}]}`,
			want:     "marin3r.v0.13.6",
		},
		{
			name:     "stable first and unrelated channel without head",
			response: `{"name":"marin3r","channels":[{"name":"stable","csvName":"marin3r.v0.13.6"},{"name":"preview"}]}`,
			want:     "marin3r.v0.13.6",
		},
		{
			name:     "stable missing",
			response: `{"name":"marin3r","channels":[{"name":"fast","csvName":"marin3r.v0.13.6"}]}`,
			wantErr:  true,
		},
		{
			name:     "stable head missing",
			response: `{"name":"marin3r","channels":[{"name":"stable"}]}`,
			wantErr:  true,
		},
		{
			name:     "duplicate stable channels",
			response: `{"name":"marin3r","channels":[{"name":"stable","csvName":"marin3r.v0.13.6"},{"name":"stable","csvName":"marin3r.v0.13.7"}]}`,
			wantErr:  true,
		},
		{
			name:     "wrong package",
			response: `{"name":"other","channels":[{"name":"stable","csvName":"marin3r.v0.13.6"}]}`,
			wantErr:  true,
		},
		{name: "missing package", response: `{}`, wantErr: true},
		{name: "invalid JSON", response: `{"name":`, wantErr: true},
		{name: "multiple responses", response: `{"name":"marin3r"}{"name":"marin3r"}`, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := packageStableHead([]byte(tt.response))
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("packageStableHead() = %q, %v; want %q, error=%t", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestBaselineIdentity(t *testing.T) {
	bundle := "quay.io/3scale-sre/marin3r-bundle@sha256:" + strings.Repeat("a", 64)
	operator := "quay.io/3scale-sre/marin3r@sha256:" + strings.Repeat("b", 64)

	data, err := json.Marshal(catalogObject{
		"schema": "olm.bundle", "name": "marin3r.v0.13.6", "image": bundle,
		"relatedImages": []any{map[string]any{"image": bundle}, map[string]any{"image": operator}},
	})
	if err != nil {
		t.Fatal(err)
	}

	objects, err := decodeCatalog(data)
	if err != nil {
		t.Fatal(err)
	}

	baseline, err := baselineIdentity(objects, "marin3r.v0.13.6", "run-1")
	if err != nil {
		t.Fatal(err)
	}

	if baseline.CandidateVersion != "0.13.7-alpha.e2e-run-1" || baseline.Bundle != bundle || !slices.Equal(baseline.Images, []string{operator}) {
		t.Fatalf("incorrect baseline provenance or candidate version: %+v", baseline)
	}

	objects = append(objects, catalogObject{"schema": "olm.bundle", "name": "marin3r.v" + baseline.CandidateVersion})
	if _, err := baselineIdentity(objects, "marin3r.v0.13.6", "run-1"); err == nil {
		t.Fatal("accepted a candidate version already present in the frozen catalog")
	}
}

func TestBaselineIdentityRejectsInvalidRelease(t *testing.T) {
	bundle := "quay.io/3scale-sre/marin3r-bundle@sha256:" + strings.Repeat("a", 64)
	tests := []struct {
		name  string
		csv   string
		image string
	}{
		{name: "prerelease", csv: "marin3r.v0.14.0-alpha.1", image: bundle},
		{name: "malformed version", csv: "marin3r.v0.13", image: bundle},
		{name: "missing CSV prefix", csv: "0.13.6", image: bundle},
		{name: "other CSV prefix", csv: "other.v0.13.6", image: bundle},
		{name: "mutable bundle", csv: "marin3r.v0.13.6", image: "quay.io/3scale-sre/marin3r-bundle:v0.13.6"},
		{name: "missing bundle", csv: "marin3r.v0.13.6"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objects := []catalogObject{{"schema": "olm.bundle", "name": tt.csv, "image": tt.image}}
			if _, err := baselineIdentity(objects, tt.csv, "run-1"); err == nil {
				t.Fatal("accepted invalid stable baseline provenance")
			}
		})
	}
}

func TestDecodeCatalogRejectsTruncatedDocuments(t *testing.T) {
	if _, err := decodeCatalog([]byte(`{"schema":"olm.package"}{"schema":`)); err == nil {
		t.Fatal("accepted a truncated second catalog document")
	}
}
