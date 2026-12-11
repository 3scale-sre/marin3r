package e2e

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestStableCSV(t *testing.T) {
	tests := []struct {
		name     string
		entries  string
		excluded map[string]bool
		want     string
		wantErr  bool
	}{
		{
			name:    "semantic ordering ignores input order and skip-only historical nodes",
			entries: `[{"name":"marin3r.v0.13.6","replaces":"marin3r.v0.13.5"},{"name":"marin3r.v0.9.9"},{"name":"marin3r.v0.12.0"},{"name":"marin3r.v0.13.5","skips":["marin3r.v0.12.0"]}]`,
			want:    "marin3r.v0.13.6",
		},
		{
			name:    "numeric ordering rather than lexical ordering",
			entries: `[{"name":"marin3r.v0.10.0"},{"name":"marin3r.v0.9.9"}]`,
			want:    "marin3r.v0.10.0",
		},
		{
			name:     "unfinished publication is not a baseline",
			entries:  `[{"name":"marin3r.v0.13.7"},{"name":"marin3r.v0.13.6"}]`,
			excluded: map[string]bool{"marin3r.v0.13.7": true},
			want:     "marin3r.v0.13.6",
		},
		{
			name:    "stable channel prerelease is an error",
			entries: `[{"name":"marin3r.v0.14.0-alpha.1"}]`,
			wantErr: true,
		},
		{
			name:    "malformed version is an error",
			entries: `[{"name":"marin3r.v0.13"}]`,
			wantErr: true,
		},
		{
			name:     "empty published stable set is an error",
			entries:  `[{"name":"marin3r.v0.13.7"}]`,
			excluded: map[string]bool{"marin3r.v0.13.7": true},
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objects, err := decodeCatalog([]byte(`{"schema":"olm.channel","package":"marin3r","name":"stable","entries":` + tt.entries + `}`))
			if err != nil {
				t.Fatal(err)
			}

			got, err := stableCSV(objects, tt.excluded)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("stableCSV() = %q, %v; want %q, error=%t", got, err, tt.want, tt.wantErr)
			}

			entries := objects[0]["entries"].([]any)
			slices.Reverse(entries)

			reordered, reorderErr := stableCSV(objects, tt.excluded)
			if (reorderErr != nil) != tt.wantErr || reordered != got {
				t.Fatalf("reordered stableCSV() = %q, %v; want %q, error=%t", reordered, reorderErr, got, tt.wantErr)
			}
		})
	}
}

func TestUnpublishedVersions(t *testing.T) {
	data := []byte(`{"schema":2,"releases":[{"version":"0.13.7","phase":"catalog-ready"},{"version":"0.13.6","phase":"published"},{"version":"0.13.5","phase":"abandoned"}]}`)

	excluded, err := unpublishedVersions(data)
	if err != nil {
		t.Fatal(err)
	}

	if !excluded["marin3r.v0.13.7"] || !excluded["marin3r.v0.13.5"] || excluded["marin3r.v0.13.6"] || excluded["marin3r.v0.12.3"] {
		t.Fatalf("incorrect published/unfinished/legacy classification: %v", excluded)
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

func TestDecodeCatalogRejectsTruncatedDocuments(t *testing.T) {
	if _, err := decodeCatalog([]byte(`{"schema":"olm.package"}{"schema":`)); err == nil {
		t.Fatal("accepted a truncated second catalog document")
	}
}
