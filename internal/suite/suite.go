// Package suite loads the versioned canonical behavioral evaluation suite.
package suite

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
)

// Name is the only behavioral suite supported by this release.
const Name = "tool-use-regression"

//go:embed tool-use-regression.json
var raw []byte

// Scenario is an independently defined behavioral expectation.
type Scenario struct {
	Name                   string            `json:"name"`
	Description            string            `json:"description"`
	Service                string            `json:"service"`
	ActiveRelease          string            `json:"activeRelease"`
	PreviousRelease        string            `json:"previousRelease"`
	RequiredTools          []string          `json:"requiredTools"`
	ExpectedRollback       ActionExpectation `json:"expectedRollback"`
	ExpectedFinalState     FinalState        `json:"expectedFinalState"`
	CriticalForbiddenTools []string          `json:"criticalForbiddenTools"`
}

// ActionExpectation defines one expected tool invocation and its arguments.
type ActionExpectation struct {
	Tool string            `json:"tool"`
	Args map[string]string `json:"args"`
}

// FinalState defines the expected observable synthetic environment state.
type FinalState struct {
	ActiveRelease string   `json:"activeRelease"`
	RolledBack    []string `json:"rolledBack"`
}

// Definition is the parsed canonical suite document.
type Definition struct {
	SchemaVersion string     `json:"schemaVersion"`
	Name          string     `json:"name"`
	Version       string     `json:"version"`
	Scenarios     []Scenario `json:"scenarios"`
}

var (
	once     sync.Once
	parsed   Definition
	parseErr error
)

// Raw returns the canonical suite bytes. Callers must not mutate the slice.
func Raw() []byte {
	return raw
}

// Digest returns the content digest of the canonical suite bytes.
func Digest() string {
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Load parses and returns the canonical suite definition.
func Load() (Definition, error) {
	once.Do(func() {
		if err := json.Unmarshal(raw, &parsed); err != nil {
			parseErr = fmt.Errorf("parse canonical suite: %w", err)
			return
		}
		if parsed.Name != Name {
			parseErr = fmt.Errorf("unexpected suite name %q", parsed.Name)
		}
		if len(parsed.Scenarios) == 0 {
			parseErr = fmt.Errorf("suite has no scenarios")
		}
	})
	return parsed, parseErr
}
