package vector

import (
	"regexp"
	"strings"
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

func TestCheckDimensions(t *testing.T) {
	s := &QdrantStore{collection: "sift_chunks", dimension: 4}

	ok := []Point{{ID: "c1", Vectors: []float32{0.1, 0.2, 0.3, 0.4}}}
	if err := s.checkDimensions(ok); err != nil {
		t.Errorf("matching dimension must pass: %v", err)
	}

	bad := []Point{{ID: "c2", Vectors: []float32{0.1, 0.2}}}
	err := s.checkDimensions(bad)
	if err == nil {
		t.Fatal("mismatched dimension must fail")
	}
	if !strings.Contains(err.Error(), "dimension mismatch") ||
		!strings.Contains(err.Error(), "c2") ||
		!strings.Contains(err.Error(), "sift_chunks") {
		t.Errorf("unhelpful error: %v", err)
	}

	// Unknown collection dimension (info unavailable) disables the check.
	unknown := &QdrantStore{collection: "c", dimension: 0}
	if err := unknown.checkDimensions(bad); err != nil {
		t.Errorf("unknown dimension must not block upserts: %v", err)
	}
}

var _ VectorStore = (*QdrantStore)(nil)
