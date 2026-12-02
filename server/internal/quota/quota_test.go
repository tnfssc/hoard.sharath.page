package quota

import (
	"errors"
	"testing"
)

func ptr(v int64) *int64 { return &v }

func TestCPUDefaultAndOverride(t *testing.T) {
	if got := Effective(Overrides{}, BuiltinDefaults).CPUMsPerRequest; got != 50 {
		t.Fatalf("default CPU = %d, want 50", got)
	}
	if got := Effective(Overrides{CPUMsPerRequest: ptr(10)}, BuiltinDefaults).CPUMsPerRequest; got != 10 {
		t.Fatalf("override to 10 ms = %d, want 10", got)
	}
}

func TestEffectiveFallsBackPerField(t *testing.T) {
	d := Limits{StorageBytes: 100, MaxApps: 2, FnRequestsPerDay: 10, CPUMsPerRequest: 5}
	got := Effective(Overrides{MaxApps: ptr(0), CPUMsPerRequest: ptr(50)}, d)
	want := Limits{StorageBytes: 100, MaxApps: 0, FnRequestsPerDay: 10, CPUMsPerRequest: 50}
	if got != want {
		t.Fatalf("Effective = %+v, want %+v", got, want)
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
	l := Limits{StorageBytes: 100, MaxApps: 1, FnRequestsPerDay: 3}
	cases := []struct {
		name string
		u    Usage
		r    Resource
		n    int64
		ok   bool
	}{
		{"fits exactly", Usage{StorageBytes: 60}, Storage, 40, true},
		{"one over", Usage{StorageBytes: 60}, Storage, 41, false},
		{"app at limit", Usage{Apps: 1}, Apps, 1, false},
		{"first app", Usage{}, Apps, 1, true},
		{"requests", Usage{FnRequestsDay: 2}, FnRequests, 1, true},
		{"overflow", Usage{StorageBytes: 1}, Storage, 1<<63 - 1, false},
	}
	for _, c := range cases {
		err := CheckAdd(c.u, l, c.r, c.n)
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
