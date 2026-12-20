// Package quota holds per-org storage limits and checks usage against them.
package quota

import "fmt"

type Limits struct {
	StorageBytes int64 `json:"storageBytes"`
}

var BuiltinDefaults = Limits{StorageBytes: 1 << 30} // 1 GiB

type Overrides struct {
	StorageBytes *int64 `json:"storageBytes"`
}

func Effective(o Overrides, d Limits) Limits {
	if o.StorageBytes != nil {
		return Limits{StorageBytes: *o.StorageBytes}
	}
	return d
}

func (o Overrides) Validate() error {
	if o.StorageBytes != nil && *o.StorageBytes < 0 {
		return fmt.Errorf("storageBytes must not be negative")
	}
	return nil
}

type Usage struct {
	StorageBytes int64 `json:"storageBytes"`
}

type ExceededError struct {
	Limit, Used, Adding int64
}

func (e *ExceededError) Error() string {
	return fmt.Sprintf("quota exceeded: storage limit %d, used %d, adding %d", e.Limit, e.Used, e.Adding)
}

func CheckStorage(used, limit, adding int64) error {
	if adding < 0 {
		return fmt.Errorf("cannot add a negative amount")
	}
	if used+adding > limit || used+adding < used {
		return &ExceededError{Limit: limit, Used: used, Adding: adding}
	}
	return nil
}
