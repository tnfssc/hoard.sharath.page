package quota

import (
	"errors"
	"testing"
)

func ptr(v int64) *int64 { return &v }

func TestEffectiveAndValidate(t *testing.T) {
	d := Limits{StorageBytes: 100}
	if got := Effective(Overrides{}, d); got != d {
		t.Fatalf("default = %+v, want %+v", got, d)
	}
	if got := Effective(Overrides{StorageBytes: ptr(0)}, d); got.StorageBytes != 0 {
		t.Fatalf("zero override = %+v", got)
	}
	if err := (Overrides{StorageBytes: ptr(-1)}).Validate(); err == nil {
		t.Fatal("negative accepted")
	}
	if err := (Overrides{StorageBytes: ptr(0)}).Validate(); err != nil {
		t.Fatalf("zero rejected: %v", err)
	}
}

func TestCheckStorage(t *testing.T) {
	if err := CheckStorage(60, 100, 40); err != nil {
		t.Fatalf("exact fit: %v", err)
	}
	var ex *ExceededError
	if err := CheckStorage(60, 100, 41); !errors.As(err, &ex) {
		t.Fatalf("one over = %v, want ExceededError", err)
	}
	if err := CheckStorage(1, 100, 1<<63-1); !errors.As(err, &ex) {
		t.Fatalf("overflow = %v, want ExceededError", err)
	}
	if err := CheckStorage(0, 100, -1); err == nil {
		t.Fatal("negative accepted")
	}
}
