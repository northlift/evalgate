package candidate

import "testing"

func TestAllowlistDigestsAreDeterministicAndDistinct(t *testing.T) {
	known, ok := Digest("known-good")
	if !ok {
		t.Fatal("known-good must be allowlisted")
	}
	if len(known) != len("sha256:")+64 {
		t.Fatalf("unexpected digest format: %q", known)
	}
	again, _ := Digest("known-good")
	if known != again {
		t.Fatal("candidate digest must be deterministic")
	}
	regressed, ok := Digest("behavioral-regression")
	if !ok || regressed == known {
		t.Fatal("distinct candidates must have distinct configuration digests")
	}
	if _, ok := Digest("arbitrary-user-image"); ok {
		t.Fatal("unknown candidates must not be allowlisted")
	}
}
