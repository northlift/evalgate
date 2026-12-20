package release

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeManifest(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "release-manifest.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadWorkerTarget(t *testing.T) {
	id := "sha256:" + strings.Repeat("a", 64)
	path := writeManifest(t, releaseEnvelope(`"images":[{"reference":"evalgate-manager:0.1.1","imageId":"sha256:`+strings.Repeat("b", 64)+`"},{"reference":"evalgate-worker:0.1.1","imageId":"`+id+`","configDigest":"sha256:`+strings.Repeat("7", 64)+`","manifestDigest":"sha256:`+strings.Repeat("c", 64)+`","indexDigest":"sha256:`+strings.Repeat("d", 64)+`","ociIndexDigests":["sha256:`+strings.Repeat("f", 64)+`"]}]`))
	manifest, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	target, err := manifest.WorkerTarget()
	if err != nil {
		t.Fatal(err)
	}
	if target.Version != "0.1.1" || target.WorkerImage != "evalgate-worker:0.1.1" || target.WorkerID != id || len(target.WorkerIDs) != 5 {
		t.Fatalf("unexpected target %+v", target)
	}
	if !target.MatchesWorkerID(id) || !target.MatchesWorkerID("sha256:"+strings.Repeat("c", 64)) || !target.MatchesWorkerID("sha256:"+strings.Repeat("d", 64)) || !target.MatchesWorkerID("sha256:"+strings.Repeat("f", 64)) || !target.MatchesWorkerID("sha256:"+strings.Repeat("7", 64)) {
		t.Fatal("all immutable manifest/index/config identities must match")
	}
	if target.MatchesWorkerID("sha256:" + strings.Repeat("e", 64)) {
		t.Fatal("unrelated image digest must not match")
	}
}

func TestManifestRejectsMissingDuplicateOrMutableWorkerIdentity(t *testing.T) {
	goodID := "sha256:" + strings.Repeat("a", 64)
	manager := `{"reference":"evalgate-manager:0.1.1","imageId":"sha256:` + strings.Repeat("b", 64) + `"}`
	cases := map[string]string{
		"bad schema":        `{"schema":"other","version":"0.1.1","sourceRevision":"` + strings.Repeat("1", 40) + `","chart":{"name":"evalgate","version":"0.1.1","file":"evalgate-0.1.1.tgz","sha256":"` + goodID + `"},"images":[]}`,
		"bad version":       releaseEnvelope(`"images":[]`),
		"bad source":        `{"schema":"evalgate.release-manifest/v1","version":"0.1.1","sourceRevision":"main","chart":{"name":"evalgate","version":"0.1.1","file":"evalgate-0.1.1.tgz","sha256":"` + goodID + `"},"images":[]}`,
		"bad chart":         `{"schema":"evalgate.release-manifest/v1","version":"0.1.1","sourceRevision":"` + strings.Repeat("1", 40) + `","chart":{"name":"evalgate","version":"0.1.0","file":"evalgate-0.1.0.tgz","sha256":"` + goodID + `"},"images":[]}`,
		"missing":           releaseEnvelope(`"images":[` + manager + `]`),
		"duplicate":         releaseEnvelope(`"images":[` + manager + `,{"reference":"evalgate-worker:a","imageId":"` + goodID + `"},{"reference":"evalgate-worker:b","imageId":"` + goodID + `"}]`),
		"mutable image":     releaseEnvelope(`"images":[` + manager + `,{"reference":"evalgate-worker:0.1.1","imageId":"latest"}]`),
		"mutable oci index": releaseEnvelope(`"images":[` + manager + `,{"reference":"evalgate-worker:0.1.1","imageId":"` + goodID + `","ociIndexDigests":["latest"]}]`),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			manifest, err := Load(writeManifest(t, body))
			if err == nil {
				_, err = manifest.WorkerTarget()
			}
			if err == nil {
				t.Fatal("expected manifest validation failure")
			}
		})
	}
}

func releaseEnvelope(images string) string {
	return `{"schema":"evalgate.release-manifest/v1","version":"0.1.1","sourceRevision":"` + strings.Repeat("1", 40) + `","chart":{"name":"evalgate","version":"0.1.1","file":"evalgate-0.1.1.tgz","sha256":"sha256:` + strings.Repeat("9", 64) + `"},"images":[` + strings.TrimPrefix(strings.TrimSuffix(images, "]"), `"images":[`) + `]}`
}
