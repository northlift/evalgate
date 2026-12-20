// Package release parses the distributed release manifest that independently
// identifies the expected execution image of a release.
package release

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// ManifestSchemaVersion identifies the release manifest schema.
const ManifestSchemaVersion = "evalgate.release-manifest/v1"

var (
	imageIDPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
)

// Manifest is the subset of the release manifest required for promotion.
type Manifest struct {
	Schema  string  `json:"schema"`
	Version string  `json:"version"`
	Images  []Image `json:"images"`
}

// Image binds a distributed image reference to immutable content identities
// recorded from its saved archive. Runtimes may report either the config
// image ID, the OCI manifest digest or the archive index digest.
type Image struct {
	Reference       string   `json:"reference"`
	ImageID         string   `json:"imageId"`
	ConfigDigest    string   `json:"configDigest,omitempty"`
	ManifestDigest  string   `json:"manifestDigest,omitempty"`
	IndexDigest     string   `json:"indexDigest,omitempty"`
	OCIIndexDigests []string `json:"ociIndexDigests,omitempty"`
}

// Target is the independently supplied execution identity for a release.
type Target struct {
	Version     string
	WorkerImage string
	WorkerID    string
	WorkerIDs   []string
}

// MatchesWorkerID reports whether an observed immutable digest belongs to the
// release worker image's saved archive.
func (t Target) MatchesWorkerID(observed string) bool {
	for _, id := range t.WorkerIDs {
		if observed == id {
			return true
		}
	}
	return false
}

// Load reads and validates a release manifest.
func Load(path string) (Manifest, error) {
	if strings.TrimSpace(path) == "" {
		return Manifest{}, fmt.Errorf("release manifest path is required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("parse release manifest: %w", err)
	}
	if manifest.Schema != ManifestSchemaVersion {
		return Manifest{}, fmt.Errorf("unsupported release manifest schema %q", manifest.Schema)
	}
	if !versionPattern.MatchString(manifest.Version) {
		return Manifest{}, fmt.Errorf("release manifest version %q is not semver", manifest.Version)
	}
	return manifest, nil
}

// WorkerTarget returns the unique worker image identity declared by the manifest.
func (m Manifest) WorkerTarget() (Target, error) {
	var found []Image
	for _, image := range m.Images {
		if strings.HasPrefix(image.Reference, "evalgate-worker:") {
			found = append(found, image)
		}
	}
	if len(found) != 1 {
		return Target{}, fmt.Errorf("release manifest must declare exactly one evalgate-worker image, found %d", len(found))
	}
	worker := found[0]
	if !imageIDPattern.MatchString(worker.ImageID) {
		return Target{}, fmt.Errorf("release manifest worker imageId %q is not an immutable sha256 digest", worker.ImageID)
	}
	ids := []string{worker.ImageID}
	add := func(name, id string) error {
		if id == "" {
			return nil
		}
		if !imageIDPattern.MatchString(id) {
			return fmt.Errorf("release manifest worker %s %q is not an immutable sha256 digest", name, id)
		}
		for _, existing := range ids {
			if existing == id {
				return nil
			}
		}
		ids = append(ids, id)
		return nil
	}
	if err := add("configDigest", worker.ConfigDigest); err != nil {
		return Target{}, err
	}
	if err := add("manifestDigest", worker.ManifestDigest); err != nil {
		return Target{}, err
	}
	if err := add("indexDigest", worker.IndexDigest); err != nil {
		return Target{}, err
	}
	for i, id := range worker.OCIIndexDigests {
		if err := add(fmt.Sprintf("ociIndexDigests[%d]", i), id); err != nil {
			return Target{}, err
		}
	}
	return Target{Version: m.Version, WorkerImage: worker.Reference, WorkerID: worker.ImageID, WorkerIDs: ids}, nil
}
