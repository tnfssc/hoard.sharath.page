package quota

import (
	"errors"
	"testing"
)

func ptr(v int64) *int64 { return &v }

func TestEffective(t *testing.T) {
	d := Limits{StorageBytes: 100}
	if got := Effective(Overrides{}, d); got != d {
		t.Fatalf("Effective default = %+v, want %+v", got, d)
	}
	if got := Effective(Overrides{StorageBytes: ptr(0)}, d); got.StorageBytes != 0 {
		t.Fatalf("Effective zero override = %+v", got)
	}
}

func TestValidateRejectsNegative(t *testing.T) {
	if err := (Overrides{StorageBytes: ptr(-1)}).Validate(); err == nil {
		t.Fatal("negative storage accepted")
	}
	if err := (Overrides{StorageBytes: ptr(0)}).Validate(); err != nil {
		t.Fatalf("zero rejected: %v", err)
	}
}

func TestCheckAdd(t *testing.T) {
	l := Limits{StorageBytes: 100}
	cases := []struct {
		name string
		u    Usage
		n    int64
		ok   bool
	}{
		{"fits exactly", Usage{StorageBytes: 60}, 40, true},
		{"one over", Usage{StorageBytes: 60}, 41, false},
		{"overflow", Usage{StorageBytes: 1}, 1<<63 - 1, false},
	}
	for _, c := range cases {
		err := CheckAdd(c.u, l, Storage, c.n)
		if (err == nil) != c.ok {
			t.Errorf("%s: err=%v, want ok=%v", c.name, err, c.ok)
		}
		var ex *ExceededError
		if !c.ok && !errors.As(err, &ex) {
			t.Errorf("%s: want ExceededError, got %T", c.name, err)
		}
	}
	if err := CheckAdd(Usage{}, l, "bogus", 1); err == nil {
		t.Error("unknown resource accepted")
	}
	if err := CheckAdd(Usage{}, l, Storage, -1); err == nil {
		t.Error("negative add accepted")
	}
}
