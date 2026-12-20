// Package candidate defines the tightly controlled allowlist of deterministic
// candidate fixtures baked into the evaluator worker image.
package candidate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// FixtureVersion identifies the implementation generation of the deterministic
// fixture harness. Changing fixture behavior requires advancing this version.
const FixtureVersion = "1"

var fixtures = map[string]string{
	"known-good":            FixtureVersion,
	"behavioral-regression": FixtureVersion,
	"policy-violation":      FixtureVersion,
	"excessive-budget":      FixtureVersion,
	"slow-known-good":       FixtureVersion,
	"worker-crash":          FixtureVersion,
	"missing-evidence":      FixtureVersion,
	"malformed-evidence":    FixtureVersion,
	"oversized-evidence":    FixtureVersion,
	"timeout":               FixtureVersion,
}

// Versions returns a copy of the allowlisted candidate fixture versions.
func Versions() map[string]string {
	out := make(map[string]string, len(fixtures))
	for id, version := range fixtures {
		out[id] = version
	}
	return out
}

// Lookup returns the allowlisted fixture version for an identifier.
func Lookup(id string) (string, bool) {
	version, ok := fixtures[id]
	return version, ok
}

type identityDocument struct {
	FixtureVersion string `json:"fixtureVersion"`
	ID             string `json:"id"`
}

// Digest computes the canonical configuration digest for an allowlisted candidate.
func Digest(id string) (string, bool) {
	version, ok := Lookup(id)
	if !ok {
		return "", false
	}
	doc := identityDocument{FixtureVersion: version, ID: id}
	b, err := json.Marshal(doc)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(b)
	return fmt.Sprintf("sha256:%s", hex.EncodeToString(sum[:])), true
}
