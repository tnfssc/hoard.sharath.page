// Package apps is the data plane's app and deployment model: the SQL index,
// the immutable on-disk deployment trees, bundle extraction, quota checks and
// the core-API routes under /apps.
package apps

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"hoard.sharath.page/server/internal/access"
	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/quota"
	"hoard.sharath.page/server/internal/slug"
	"hoard.sharath.page/server/internal/store"
)

// KeepDeployments is how many ready deployments (besides the active one) an
// app keeps for rollback; older ones are pruned from disk.
const KeepDeployments = 10

// Service owns app mutations. All writes for one app are serialized by a
// per-app lock so single-file edits never lose each other's changes.
type Service struct {
	st       *store.Store
	layout   Layout
	defaults quota.Limits
	// hostProblem says why an app's host is unusable (config.AppHostProblem:
	// the control plane's name, too long), or "".
	hostProblem func(label, org string) string

	locksMu sync.Mutex
	locks   map[string]*sync.Mutex

	cache *cache
	now   func() time.Time
	hooks []DeployHook
}

// DeployCheck is what a deploy hook sees: the app, the new deployment's id,
// the deploying member and the deployment's final file tree.
type DeployCheck struct {
	App          *App
	DeploymentID string
	UserID       string
	Dir          string
}

// DeployHook runs inside the transaction that records a new deployment
// (bundle, file edit or file delete; not rollbacks, which reactivate an
// already-checked deployment). An error aborts the deploy; a *UserError is
// shown to the deployer.
type DeployHook func(ctx context.Context, tx store.Tx, d DeployCheck) error

// OnDeploy registers a hook. Call before serving.
func (s *Service) OnDeploy(h DeployHook) { s.hooks = append(s.hooks, h) }

// NewService creates the service; root is DATA_DIR/apps.
func NewService(st *store.Store, root string, defaults quota.Limits, hostProblem func(label, org string) string) (*Service, error) {
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, err
	}
	if hostProblem == nil {
		hostProblem = func(string, string) string { return "" }
	}
	return &Service{st: st, layout: Layout{Root: root}, defaults: defaults, hostProblem: hostProblem,
		locks: map[string]*sync.Mutex{}, cache: newCache(), now: time.Now}, nil
}

func (s *Service) Layout() Layout { return s.layout }

func (s *Service) lock(appID string) func() {
	s.locksMu.Lock()
	m, ok := s.locks[appID]
	if !ok {
		m = &sync.Mutex{}
		s.locks[appID] = m
	}
	s.locksMu.Unlock()
	m.Lock()
	return m.Unlock
}

// Limits returns the org's effective quota and current usage.
func (s *Service) Limits(ctx context.Context, q store.Q, orgID string) (quota.Limits, quota.Usage, error) {
	o, err := store.GetOverrides(ctx, q, orgID)
	if err != nil {
		return quota.Limits{}, quota.Usage{}, err
	}
	u, err := store.GetUsage(ctx, q, orgID)
	if err != nil {
		return quota.Limits{}, quota.Usage{}, err
	}
	return quota.Effective(o, s.defaults), u, nil
}

// UserError is a validation failure with a user-safe message.
type UserError struct {
	Code string
	Msg  string
}

func (e *UserError) Error() string { return e.Msg }

func userErr(code, format string, args ...any) error {
	return &UserError{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// ValidateLabel checks a requested app label, the first label of the app's
// host (config.AppHost: <label>.<org>.<APPS_DOMAIN> or <label>--<org>...).
func (s *Service) ValidateLabel(label, org string) error {
	if err := slug.ValidateLabel(label); err != nil {
		return userErr("invalid_label", "Label: %s.", err.Error())
	}
	if p := s.hostProblem(label, org); p != "" {
		return userErr("invalid_label", "Label: %s.", p)
	}
	return nil
}

const labelAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// RandomLabel returns a 10-character label starting with a letter.
func RandomLabel() string {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	out := make([]byte, len(b))
	out[0] = labelAlphabet[int(b[0])%26]
	for i := 1; i < len(b); i++ {
		out[i] = labelAlphabet[int(b[i])%len(labelAlphabet)]
	}
	return string(out)
}

// Create inserts a new app without a deployment. Empty label picks a random
// one. Labels are unique within the org.
func (s *Service) Create(ctx context.Context, orgID, userID, label, name string) (*App, int64, error) {
	org, err := store.OrgByID(ctx, s.st.DB(), orgID)
	if err != nil {
		return nil, 0, err
	}
	random := label == ""
	if !random {
		if err := s.ValidateLabel(label, org.Slug); err != nil {
			return nil, 0, err
		}
	}
	now := s.now().UnixMilli()
	for attempt := 0; ; attempt++ {
		if random {
			label = RandomLabel()
		}
		a := &App{ID: auth.NewID("app"), OrgID: orgID, OrgSlug: org.Slug, Label: label, Name: name,
			CreatedBy: userID, CreatedAt: now, UpdatedAt: now}
		if a.Name == "" {
			a.Name = label
		}
		txid, err := s.st.Write(ctx, func(tx store.Tx) error {
			limits, _, err := s.Limits(ctx, tx, orgID)
			if err != nil {
				return err
			}
			n, err := countApps(ctx, tx, orgID)
			if err != nil {
				return err
			}
			if err := quota.CheckAdd(quota.Usage{Apps: n}, limits, quota.Apps, 1); err != nil {
				return err
			}
			// New apps start with the org's default access policy.
			if a.AccessPolicy, err = access.OrgDefaultPolicy(ctx, tx, orgID); err != nil {
				return err
			}
			if err := insertApp(ctx, tx, a); err != nil {
				return err
			}
			return recomputeOrgUsage(ctx, tx, orgID, now)
		})
		if errors.Is(err, store.ErrConflict) {
			if random && attempt < 5 {
				continue
			}
			return nil, 0, userErr("label_taken", "Your organization already has an app with that label. Pick another.")
		}
		if err != nil {
			return nil, 0, err
		}
		s.cache.invalidate()
		return a, txid, nil
	}
}

func (s *Service) Get(ctx context.Context, orgID, id string) (*App, error) {
	return appInOrg(ctx, s.st.DB(), orgID, id)
}

func (s *Service) List(ctx context.Context, orgID string) ([]*App, error) {
	return listApps(ctx, s.st.DB(), orgID)
}

func (s *Service) Deployments(ctx context.Context, orgID, appID string) ([]*Deployment, error) {
	a, err := s.Get(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	ds, err := listDeployments(ctx, s.st.DB(), appID)
	if err != nil {
		return nil, err
	}
	for _, d := range ds {
		d.Active = a.ActiveDeploymentID != nil && *a.ActiveDeploymentID == d.ID
	}
	return ds, nil
}

// Rename changes the display name.
func (s *Service) Rename(ctx context.Context, orgID, appID, name string) (int64, error) {
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		if _, err := appInOrg(ctx, tx, orgID, appID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE apps SET name = ?, updated_at = ? WHERE id = ?`, name, s.now().UnixMilli(), appID)
		return err
	})
	s.cache.invalidate()
	return txid, err
}

// SetAccessPolicy stores the policy; enforcement lives in the access gateway.
func (s *Service) SetAccessPolicy(ctx context.Context, orgID, appID string, policy json.RawMessage) (int64, error) {
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		if _, err := appInOrg(ctx, tx, orgID, appID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE apps SET access_policy = ?, updated_at = ? WHERE id = ?`, string(policy), s.now().UnixMilli(), appID)
		return err
	})
	s.cache.invalidate()
	return txid, err
}

// SetLogsEnabled turns function logs on or off. Turning them off keeps the
// stored lines until retention (or DELETE /apps/{id}/logs) removes them.
func (s *Service) SetLogsEnabled(ctx context.Context, orgID, appID string, on bool) (int64, error) {
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		if _, err := appInOrg(ctx, tx, orgID, appID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE apps SET logs_enabled = ?, updated_at = ? WHERE id = ?`, on, s.now().UnixMilli(), appID)
		return err
	})
	s.cache.invalidate()
	return txid, err
}

// Delete removes the app, its deployments, KV, logs and files. Usage history stays.
func (s *Service) Delete(ctx context.Context, orgID, appID string) (int64, error) {
	unlock := s.lock(appID)
	defer unlock()
	now := s.now().UnixMilli()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		if _, err := appInOrg(ctx, tx, orgID, appID); err != nil {
			return err
		}
		for _, q := range []string{`DELETE FROM deployments WHERE app_id = ?`, `DELETE FROM kv WHERE app_id = ?`, `DELETE FROM fn_logs WHERE app_id = ?`, `DELETE FROM apps WHERE id = ?`} {
			if _, err := tx.ExecContext(ctx, q, appID); err != nil {
				return err
			}
		}
		return recomputeOrgUsage(ctx, tx, orgID, now)
	})
	if err != nil {
		return 0, err
	}
	s.cache.invalidate()
	if err := os.RemoveAll(s.layout.AppDir(appID)); err != nil {
		slog.Warn("delete app files", "app", appID, "err", err)
	}
	return txid, nil
}

// DeployResult is what a deploy, file edit or rollback returns.
type DeployResult struct {
	App        *App        `json:"app"`
	Deployment *Deployment `json:"deployment"`
	Txid       int64       `json:"txid"`
}

// DeployBundle extracts a zip/tar.gz body into a new deployment and activates it.
func (s *Service) DeployBundle(ctx context.Context, orgID, userID, appID string, body io.Reader) (*DeployResult, error) {
	if _, err := s.Get(ctx, orgID, appID); err != nil {
		return nil, err
	}
	unlock := s.lock(appID)
	defer unlock()
	tmp := s.layout.tmpDir(appID)
	spoolPath, _, err := spool(tmp, body, MaxUploadBytes, "upload-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(spoolPath)
	depID := auth.NewID("dep")
	staging := s.layout.stagingDir(appID, depID)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return nil, err
	}
	count, size, err := extractArchive(spoolPath, staging, MaxExtractBytes, MaxFiles)
	if err != nil {
		os.RemoveAll(staging)
		return nil, err
	}
	return s.commit(ctx, orgID, userID, appID, depID, staging, count, size, "bundle", "")
}

// PutFile creates a deployment equal to the active one plus one file.
func (s *Service) PutFile(ctx context.Context, orgID, userID, appID, filePath string, body io.Reader) (*DeployResult, error) {
	segs, err := PathSegments(filePath)
	if err != nil || len(segs) == 0 || Hidden(segs) {
		return nil, userErr("invalid_path", "Invalid file path.")
	}
	a, err := s.Get(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	unlock := s.lock(appID)
	defer unlock()
	if a, err = s.Get(ctx, orgID, appID); err != nil { // re-read under the lock
		return nil, err
	}
	spoolPath, _, err := spool(s.layout.tmpDir(appID), body, MaxUploadBytes, "put-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(spoolPath)
	depID := auth.NewID("dep")
	staging, err := s.cloneActive(a, depID)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*DeployResult, error) {
		os.RemoveAll(staging)
		return nil, err
	}
	// Every parent must be a directory (or absent) and the target not a dir.
	cur := staging
	for i, seg := range segs {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return fail(err)
		}
		last := i == len(segs)-1
		if last && info.IsDir() {
			return fail(userErr("invalid_path", "That path is a directory."))
		}
		if !last && !info.IsDir() {
			return fail(userErr("invalid_path", "A parent of that path is a file."))
		}
	}
	target := filepath.Join(append([]string{staging}, segs...)...)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fail(err)
	}
	if err := os.Chmod(spoolPath, 0o644); err != nil {
		return fail(err)
	}
	if err := os.Rename(spoolPath, target); err != nil {
		return fail(err)
	}
	count, size, err := scanFiles(staging)
	if err != nil {
		return fail(err)
	}
	if count > MaxFiles {
		return fail(userErr("too_many_files", "An app can have at most %d files.", MaxFiles))
	}
	return s.commit(ctx, orgID, userID, appID, depID, staging, count, size, "file", strings.Join(segs, "/"))
}

// DeleteFile creates a deployment equal to the active one minus one file.
func (s *Service) DeleteFile(ctx context.Context, orgID, userID, appID, filePath string) (*DeployResult, error) {
	segs, err := PathSegments(filePath)
	if err != nil || len(segs) == 0 {
		return nil, userErr("invalid_path", "Invalid file path.")
	}
	if _, err := s.Get(ctx, orgID, appID); err != nil {
		return nil, err
	}
	unlock := s.lock(appID)
	defer unlock()
	a, err := s.Get(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	if a.ActiveDeploymentID == nil {
		return nil, store.ErrNotFound
	}
	if _, info, err := Resolve(s.layout.DeployDir(appID, *a.ActiveDeploymentID), segs); err != nil || !info.Mode().IsRegular() {
		return nil, store.ErrNotFound
	}
	depID := auth.NewID("dep")
	staging, err := s.cloneActive(a, depID)
	if err != nil {
		return nil, err
	}
	if err := os.Remove(filepath.Join(append([]string{staging}, segs...)...)); err != nil {
		os.RemoveAll(staging)
		return nil, err
	}
	count, size, err := scanFiles(staging)
	if err != nil {
		os.RemoveAll(staging)
		return nil, err
	}
	return s.commit(ctx, orgID, userID, appID, depID, staging, count, size, "delete", strings.Join(segs, "/"))
}

func (s *Service) cloneActive(a *App, depID string) (string, error) {
	staging := s.layout.stagingDir(a.ID, depID)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return "", err
	}
	if a.ActiveDeploymentID != nil {
		if err := cloneTree(s.layout.DeployDir(a.ID, *a.ActiveDeploymentID), staging); err != nil {
			os.RemoveAll(staging)
			return "", err
		}
	}
	return staging, nil
}

// commit checks storage quota, moves staging into place, records and
// activates the deployment, then prunes old ones. Caller holds the app lock.
func (s *Service) commit(ctx context.Context, orgID, userID, appID, depID, staging string, count int, size int64, source, note string) (*DeployResult, error) {
	final := s.layout.DeployDir(appID, depID)
	if err := CheckDeployment(staging); err != nil {
		os.RemoveAll(staging)
		return nil, err
	}
	if err := os.Rename(staging, final); err != nil {
		os.RemoveAll(staging)
		return nil, err
	}
	now := s.now().UnixMilli()
	d := &Deployment{ID: depID, AppID: appID, OrgID: orgID, CreatedBy: userID, CreatedAt: now, FileCount: count,
		Size: size, Status: "ready", Source: source, Note: note, Active: true}
	var app *App
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		a, err := appInOrg(ctx, tx, orgID, appID)
		if err != nil {
			return err
		}
		if err := s.checkStorage(ctx, tx, a, size); err != nil {
			return err
		}
		for _, h := range s.hooks {
			if err := h(ctx, tx, DeployCheck{App: a, DeploymentID: depID, UserID: userID, Dir: final}); err != nil {
				return err
			}
		}
		// Keep created_at strictly increasing per app so "previous" is exact.
		var last int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(created_at), 0) FROM deployments WHERE app_id = ?`, appID).Scan(&last); err != nil {
			return err
		}
		if d.CreatedAt <= last {
			d.CreatedAt = last + 1
		}
		if err := insertDeployment(ctx, tx, d); err != nil {
			return err
		}
		if err := setActive(ctx, tx, appID, depID, now); err != nil {
			return err
		}
		if err := recomputeOrgUsage(ctx, tx, orgID, now); err != nil {
			return err
		}
		app, err = appByID(ctx, tx, appID)
		return err
	})
	if err != nil {
		os.RemoveAll(final)
		return nil, err
	}
	s.cache.invalidate()
	s.prune(ctx, appID, depID)
	return &DeployResult{App: app, Deployment: d, Txid: txid}, nil
}

// checkStorage verifies that making a deployment of newSize active keeps the
// org within its storage quota.
func (s *Service) checkStorage(ctx context.Context, q store.Q, a *App, newSize int64) error {
	limits, usage, err := s.Limits(ctx, q, a.OrgID)
	if err != nil {
		return err
	}
	var oldSize int64
	if a.ActiveDeploymentID != nil {
		if old, err := deploymentOf(ctx, q, a.ID, *a.ActiveDeploymentID); err == nil {
			oldSize = old.Size
		}
	}
	delta := newSize - oldSize
	if delta <= 0 {
		return nil
	}
	return quota.CheckAdd(usage, limits, quota.Storage, delta)
}

// Rollback activates an earlier ready deployment; empty deployID means the
// newest ready deployment older than the active one.
func (s *Service) Rollback(ctx context.Context, orgID, appID, deployID string) (*DeployResult, error) {
	if _, err := s.Get(ctx, orgID, appID); err != nil {
		return nil, err
	}
	unlock := s.lock(appID)
	defer unlock()
	var target *Deployment
	var app *App
	now := s.now().UnixMilli()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		a, err := appInOrg(ctx, tx, orgID, appID)
		if err != nil {
			return err
		}
		if deployID == "" {
			if a.ActiveDeploymentID == nil {
				return userErr("no_previous", "This app has no deployment to roll back from.")
			}
			cur, err := deploymentOf(ctx, tx, appID, *a.ActiveDeploymentID)
			if err != nil {
				return err
			}
			target, err = scanDeployment(tx.QueryRowContext(ctx, `SELECT `+depCols+` FROM deployments
				WHERE app_id = ? AND status = 'ready' AND id <> ? AND (created_at < ? OR (created_at = ? AND id < ?))
				ORDER BY created_at DESC, id DESC LIMIT 1`, appID, cur.ID, cur.CreatedAt, cur.CreatedAt, cur.ID))
			if err != nil {
				if errors.Is(notFound(err), store.ErrNotFound) {
					return userErr("no_previous", "There is no earlier deployment to roll back to.")
				}
				return err
			}
		} else {
			if target, err = deploymentOf(ctx, tx, appID, deployID); err != nil {
				return err
			}
			if target.Status != "ready" {
				return userErr("pruned", "That deployment's files were pruned; it can't be activated.")
			}
		}
		if err := s.checkStorage(ctx, tx, a, target.Size); err != nil {
			return err
		}
		if err := setActive(ctx, tx, appID, target.ID, now); err != nil {
			return err
		}
		if err := recomputeOrgUsage(ctx, tx, orgID, now); err != nil {
			return err
		}
		app, err = appByID(ctx, tx, appID)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.cache.invalidate()
	target.Active = true
	return &DeployResult{App: app, Deployment: target, Txid: txid}, nil
}

// prune removes files of ready deployments beyond KeepDeployments (never the
// active one) and marks their rows pruned. Failures only leave extra files.
func (s *Service) prune(ctx context.Context, appID, activeID string) {
	ds, err := listDeployments(ctx, s.st.DB(), appID)
	if err != nil {
		return
	}
	kept := 0
	var drop []string
	for _, d := range ds {
		if d.Status != "ready" || d.ID == activeID {
			continue
		}
		kept++
		if kept > KeepDeployments {
			drop = append(drop, d.ID)
		}
	}
	if len(drop) == 0 {
		return
	}
	_, err = s.st.Write(ctx, func(tx store.Tx) error {
		for _, id := range drop {
			if _, err := tx.ExecContext(ctx, `UPDATE deployments SET status = 'pruned' WHERE id = ?`, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.Warn("prune deployments", "app", appID, "err", err)
		return
	}
	for _, id := range drop {
		os.RemoveAll(s.layout.DeployDir(appID, id))
		os.RemoveAll(s.layout.EntriesDir(appID, id))
	}
}

// ActiveFiles lists the files of the app's active deployment.
func (s *Service) ActiveFiles(ctx context.Context, orgID, appID string) ([]FileEntry, error) {
	a, err := s.Get(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	if a.ActiveDeploymentID == nil {
		return []FileEntry{}, nil
	}
	return ListFiles(s.layout.DeployDir(appID, *a.ActiveDeploymentID))
}

// DB exposes the read pool for callers that pass it to Limits.
func (s *Service) DB() store.Q { return s.st.DB() }
