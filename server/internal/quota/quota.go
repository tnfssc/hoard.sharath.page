// Package quota holds per-org storage limits and checks usage against them.
package quota

import "fmt"

// Limits are the effective per-org limits. Zero means "nothing allowed".
type Limits struct {
	StorageBytes int64 `json:"storageBytes"`
}

// BuiltinDefaults are used when neither env nor an org override sets a limit.
var BuiltinDefaults = Limits{
	StorageBytes: 1 << 30, // 1 GiB
}

// Overrides are an admin's per-org settings. Nil means "use the default".
type Overrides struct {
	StorageBytes *int64 `json:"storageBytes"`
}

// Effective resolves overrides against defaults.
func Effective(o Overrides, d Limits) Limits {
	if o.StorageBytes != nil {
		return Limits{StorageBytes: *o.StorageBytes}
	}
	return d
}

// Validate rejects negative overrides.
func (o Overrides) Validate() error {
	if o.StorageBytes != nil && *o.StorageBytes < 0 {
		return fmt.Errorf("storageBytes must not be negative")
	}
	return nil
}

// Usage is what an org currently consumes.
type Usage struct {
	StorageBytes int64 `json:"storageBytes"`
}

// Resource names a countable limit for CheckAdd.
type Resource string

const Storage Resource = "storage"

// ExceededError says which limit an operation would cross.
type ExceededError struct {
	Resource Resource
	Limit    int64
	Used     int64
	Adding   int64
}

func (e *ExceededError) Error() string {
	return fmt.Sprintf("quota exceeded: %s limit %d, used %d, adding %d", e.Resource, e.Limit, e.Used, e.Adding)
}

// CheckAdd reports whether adding n units of r stays within limits.
func CheckAdd(u Usage, l Limits, r Resource, n int64) error {
	if r != Storage {
		return fmt.Errorf("unknown quota resource %q", r)
	}
	if n < 0 {
		return fmt.Errorf("cannot add a negative amount")
	}
	if u.StorageBytes+n > l.StorageBytes || u.StorageBytes+n < u.StorageBytes {
		return &ExceededError{Resource: r, Limit: l.StorageBytes, Used: u.StorageBytes, Adding: n}
	}
	return nil
}
