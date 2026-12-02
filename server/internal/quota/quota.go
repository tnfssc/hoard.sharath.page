// Package quota holds per-org limits and the pure helpers that combine admin
// overrides with platform defaults and check usage against them.
package quota

import "fmt"

// Limits are the effective per-org limits. Zero means "nothing allowed".
type Limits struct {
	StorageBytes     int64 `json:"storageBytes"`
	MaxApps          int64 `json:"maxApps"`
	FnRequestsPerDay int64 `json:"fnRequestsPerDay"`
	CPUMsPerRequest  int64 `json:"cpuMsPerRequest"`
}

// BuiltinDefaults mirror Cloudflare's free plan where it has an equivalent
// (100k requests/day) and are small elsewhere. CPU is 50 ms per request, not
// Cloudflare's 10 ms: startup shares that budget under edge-runtime
// (.agents/notes/platform/decision-cpu-50ms.md). Orgs can still set 10 ms.
var BuiltinDefaults = Limits{
	StorageBytes:     1 << 30, // 1 GiB
	MaxApps:          10,
	FnRequestsPerDay: 100_000,
	CPUMsPerRequest:  50,
}

// Overrides are an admin's per-org settings. Nil means "use the default", so
// changing a platform default reaches every org that never had an override.
type Overrides struct {
	StorageBytes     *int64 `json:"storageBytes"`
	MaxApps          *int64 `json:"maxApps"`
	FnRequestsPerDay *int64 `json:"fnRequestsPerDay"`
	CPUMsPerRequest  *int64 `json:"cpuMsPerRequest"`
}

// Effective resolves overrides against defaults.
func Effective(o Overrides, d Limits) Limits {
	pick := func(v *int64, def int64) int64 {
		if v != nil {
			return *v
		}
		return def
	}
	return Limits{
		StorageBytes:     pick(o.StorageBytes, d.StorageBytes),
		MaxApps:          pick(o.MaxApps, d.MaxApps),
		FnRequestsPerDay: pick(o.FnRequestsPerDay, d.FnRequestsPerDay),
		CPUMsPerRequest:  pick(o.CPUMsPerRequest, d.CPUMsPerRequest),
	}
}

// Validate rejects negative overrides.
func (o Overrides) Validate() error {
	for name, v := range map[string]*int64{
		"storageBytes":     o.StorageBytes,
		"maxApps":          o.MaxApps,
		"fnRequestsPerDay": o.FnRequestsPerDay,
		"cpuMsPerRequest":  o.CPUMsPerRequest,
	} {
		if v != nil && *v < 0 {
			return fmt.Errorf("%s must not be negative", name)
		}
	}
	return nil
}

// Usage is what an org currently consumes. Counters are filled by the data
// plane once apps and storage exist; until then they stay zero.
type Usage struct {
	StorageBytes  int64 `json:"storageBytes"`
	Apps          int64 `json:"apps"`
	FnRequestsDay int64 `json:"fnRequestsToday"`
}

// Resource names a countable limit for CheckAdd.
type Resource string

const (
	Storage    Resource = "storage"
	Apps       Resource = "apps"
	FnRequests Resource = "fn_requests"
)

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

// CheckAdd reports whether adding n units of r stays within limits. Callers
// on the data plane run it before writes; it never mutates usage itself.
func CheckAdd(u Usage, l Limits, r Resource, n int64) error {
	var used, limit int64
	switch r {
	case Storage:
		used, limit = u.StorageBytes, l.StorageBytes
	case Apps:
		used, limit = u.Apps, l.MaxApps
	case FnRequests:
		used, limit = u.FnRequestsDay, l.FnRequestsPerDay
	default:
		return fmt.Errorf("unknown quota resource %q", r)
	}
	if n < 0 {
		return fmt.Errorf("cannot add a negative amount")
	}
	if used+n > limit || used+n < used {
		return &ExceededError{Resource: r, Limit: limit, Used: used, Adding: n}
	}
	return nil
}
