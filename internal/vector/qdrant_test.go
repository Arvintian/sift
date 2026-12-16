package vector

import (
	"regexp"
	"testing"
)

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestPointIDDeterministicUUID(t *testing.T) {
	a := pointID("chk_abc123")
	b := pointID("chk_abc123")
	c := pointID("chk_other")

	if a.GetUuid() != b.GetUuid() {
		t.Error("same input must map to the same UUID (idempotent upserts)")
	}
	if a.GetUuid() == c.GetUuid() {
		t.Error("different inputs collided")
	}
	if !uuidRe.MatchString(a.GetUuid()) {
		t.Errorf("not a v5 UUID: %q", a.GetUuid())
	}
}

func TestOptionsDefaults(t *testing.T) {
	// New validates the endpoint; an invalid one must error before any
	// network activity.
	if _, err := New(Options{Driver: "qdrant", Endpoint: "not-a-hostport"}); err == nil {
		t.Error("expected error for invalid endpoint")
	}
	if _, err := New(Options{Driver: "milvus"}); err == nil {
		t.Error("expected error for unsupported driver")
	}
}

var _ VectorStore = (*QdrantStore)(nil)
