package files

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/store"
)

type testEnv struct {
	t      *testing.T
	cfg    config.Config
	st     *store.Store
	svc    *Service
	core   *api.Server
	mux    *http.ServeMux
	now    time.Time
	cookie *http.Cookie
	orgID  string
}

func newTestEnv(t *testing.T, driver string, extraEnv map[string]string) *testEnv {
	t.Helper()
	dir := t.TempDir()
	m := map[string]string{
		"DATA_DIR": dir,
		"BASE_URL": "http://localhost:3000",
	}
	for k, v := range extraEnv {
		m[k] = v
	}
	cfg, err := config.Load(func(k string) string { return m[k] })
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Open(context.Background(), driver, cfg.DatabaseURL, cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	st := store.New(conn)
	core := api.New(cfg, st)
	svc, err := NewService(st, filepath.Join(dir, "files"), cfg.Files, cfg.QuotaDefaults, cfg.FileURL)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	core.Mount(NewAPI(svc).Routes()...)

	mux := http.NewServeMux()
	mux.Handle(api.Prefix+"/", core.Handler())
	mux.Handle("/f/", svc.PublicHandler(cfg.Files.Domain))

	te := &testEnv{t: t, cfg: cfg, st: st, svc: svc, core: core, mux: mux, now: now}
	svc.now = func() time.Time { return te.now }
	te.signUp("Alice", "alice@example.com", "correct horse battery")
	te.createOrg("Personal", "personal")
	return te
}

func (te *testEnv) createOrg(name, slug string) {
	te.t.Helper()
	body, _ := json.Marshal(map[string]string{"name": name, "slug": slug})
	w := te.do("POST", api.Prefix+"/orgs", bytes.NewReader(body), "application/json")
	if w.Code != http.StatusCreated {
		te.t.Fatalf("create org: %d %s", w.Code, w.Body.String())
	}
	var res struct {
		Org struct {
			ID string `json:"id"`
		} `json:"org"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	te.orgID = res.Org.ID
}

func (te *testEnv) signUp(name, email, password string) {
	te.t.Helper()
	body, _ := json.Marshal(map[string]string{"name": name, "email": email, "password": password})
	req := httptest.NewRequest("POST", api.Prefix+"/auth/sign-up", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Hoard-CSRF", "1")
	w := httptest.NewRecorder()
	te.mux.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		te.t.Fatalf("sign-up: %d %s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if strings.HasSuffix(c.Name, "hoard_session") {
			te.cookie = c
		}
	}
	var res struct {
		ActiveOrg struct {
			ID string `json:"id"`
		} `json:"activeOrg"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	te.orgID = res.ActiveOrg.ID
}

func (te *testEnv) do(method, path string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	te.t.Helper()
	req := httptest.NewRequest(method, path, body)
	if te.cookie != nil {
		req.AddCookie(te.cookie)
	}
	if method != "GET" && method != "HEAD" {
		req.Header.Set("X-Hoard-CSRF", "1")
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	te.mux.ServeHTTP(w, req)
	return w
}

func TestUploadServeTTLAndQuota(t *testing.T) {
	for _, driver := range []string{db.DriverSQLite, db.DriverTurso} {
		t.Run(driver, func(t *testing.T) {
			te := newTestEnv(t, driver, map[string]string{
				"DEFAULT_QUOTA_STORAGE_BYTES": "1000",
				"FILES_DEFAULT_TTL":           "3d",
			})

			// 1. Multipart upload with default TTL (3d).
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			_ = mw.WriteField("ttl", "")
			part, _ := mw.CreateFormFile("file", "clip.mp4")
			videoBytes := bytes.Repeat([]byte("V"), 400)
			_, _ = part.Write(videoBytes)
			_ = mw.Close()

			w := te.do("POST", api.Prefix+"/files", &buf, mw.FormDataContentType())
			if w.Code != http.StatusCreated {
				t.Fatalf("multipart upload: %d %s", w.Code, w.Body.String())
			}
			var up struct {
				File File  `json:"file"`
				TxID int64 `json:"txid"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &up); err != nil {
				t.Fatal(err)
			}
			if up.File.Filename != "clip.mp4" || up.File.ContentType != "video/mp4" || up.File.Size != 400 || up.TxID == 0 {
				t.Fatalf("unexpected uploaded file: %+v", up)
			}
			if up.File.ExpiresAt == nil {
				t.Fatal("expected default 3d expiry")
			}

			// Verify storage quota updated.
			u, err := store.GetUsage(context.Background(), te.st.DB(), te.orgID)
			if err != nil || u.StorageBytes != 400 {
				t.Fatalf("usage = %+v err=%v, want 400", u, err)
			}

			// 2. Public Range request on video (seeking!).
			rreq := httptest.NewRequest("GET", "/f/"+up.File.ID+"/clip.mp4", nil)
			rreq.Header.Set("Range", "bytes=10-19")
			rw := httptest.NewRecorder()
			te.mux.ServeHTTP(rw, rreq)
			if rw.Code != http.StatusPartialContent || rw.Body.Len() != 10 {
				t.Fatalf("range serve: %d len=%d", rw.Code, rw.Body.Len())
			}
			if !strings.Contains(rw.Header().Get("Content-Disposition"), "inline") {
				t.Fatalf("expected inline disposition for video, got %q", rw.Header().Get("Content-Disposition"))
			}
			if rw.Header().Get("Cross-Origin-Resource-Policy") != "cross-origin" {
				t.Fatalf("expected cross-origin CORP, got %q", rw.Header().Get("Cross-Origin-Resource-Policy"))
			}

			// 3. Same-origin HTML upload MUST be sandboxed against XSS.
			htmlRes := te.do("PUT", api.Prefix+"/files/upload/report.html?ttl=never", strings.NewReader("<h1>hi</h1><script>alert(1)</script>"), "text/html")
			if htmlRes.Code != http.StatusCreated {
				t.Fatalf("html upload: %d %s", htmlRes.Code, htmlRes.Body.String())
			}
			var htmlUp struct {
				File File `json:"file"`
			}
			_ = json.Unmarshal(htmlRes.Body.Bytes(), &htmlUp)
			if htmlUp.File.ExpiresAt != nil {
				t.Fatalf("expected never expire (nil), got %v", *htmlUp.File.ExpiresAt)
			}
			hw := httptest.NewRecorder()
			te.mux.ServeHTTP(hw, httptest.NewRequest("GET", "/f/"+htmlUp.File.ID+"/report.html", nil))
			if hw.Code != http.StatusOK {
				t.Fatalf("html serve: %d", hw.Code)
			}
			if hw.Header().Get("Content-Security-Policy") != "sandbox" {
				t.Fatalf("HTML on control origin must have CSP sandbox, got %q", hw.Header().Get("Content-Security-Policy"))
			}

			// 4. Quota enforcement (400 + 37 = 437 used; adding 700 > 1000 must fail with 403 quota_exceeded).
			over := te.do("PUT", api.Prefix+"/files/upload/big.bin", bytes.NewReader(make([]byte, 700)), "application/octet-stream")
			if over.Code != http.StatusForbidden {
				t.Fatalf("over quota = %d %s, want 403", over.Code, over.Body.String())
			}

			// 5. Org default TTL override to "never", then upload without ttl param.
			orgSet := te.do("PATCH", api.Prefix+"/org/file-settings", strings.NewReader(`{"defaultFileTtl":"never"}`), "application/json")
			if orgSet.Code != http.StatusOK {
				t.Fatalf("set org ttl: %d %s", orgSet.Code, orgSet.Body.String())
			}
			raw2 := te.do("PUT", api.Prefix+"/files/upload/pic.png", bytes.NewReader([]byte("PNGDATA")), "image/png")
			if raw2.Code != http.StatusCreated {
				t.Fatalf("raw2: %d %s", raw2.Code, raw2.Body.String())
			}
			var up2 struct {
				File File `json:"file"`
			}
			_ = json.Unmarshal(raw2.Body.Bytes(), &up2)
			if up2.File.ExpiresAt != nil {
				t.Fatalf("expected org default never, got %v", *up2.File.ExpiresAt)
			}

			// 6. Expiry sweep removes clip.mp4 after 4 days and frees its 400 bytes, keeping never-expire files.
			te.now = te.now.Add(4 * 24 * time.Hour)
			swept := te.svc.Sweep(context.Background())
			if swept != 1 {
				t.Fatalf("swept = %d, want 1", swept)
			}
			gone := httptest.NewRecorder()
			te.mux.ServeHTTP(gone, httptest.NewRequest("GET", "/f/"+up.File.ID+"/clip.mp4", nil))
			if gone.Code != http.StatusNotFound {
				t.Fatalf("expired file returned %d, want 404", gone.Code)
			}
			u, _ = store.GetUsage(context.Background(), te.st.DB(), te.orgID)
			if u.StorageBytes != htmlUp.File.Size+up2.File.Size {
				t.Fatalf("usage after sweep = %d, want %d", u.StorageBytes, htmlUp.File.Size+up2.File.Size)
			}

			// 7. Delete file releases remaining quota.
			del := te.do("DELETE", api.Prefix+"/files/"+htmlUp.File.ID, nil, "")
			if del.Code != http.StatusOK {
				t.Fatalf("delete: %d %s", del.Code, del.Body.String())
			}
			u, _ = store.GetUsage(context.Background(), te.st.DB(), te.orgID)
			if u.StorageBytes != up2.File.Size {
				t.Fatalf("usage after delete = %d, want %d", u.StorageBytes, up2.File.Size)
			}
		})
	}
}

func TestChunkedUploadAndDedicatedDomain(t *testing.T) {
	te := newTestEnv(t, db.DriverSQLite, map[string]string{
		"BASE_URL":     "https://hoard.example.com",
		"FILES_DOMAIN": "f.example.com",
	})

	// Init chunked session.
	initRes := te.do("POST", api.Prefix+"/files/uploads",
		strings.NewReader(`{"filename":"movie.mp4","size":15,"ttl":"7d"}`), "application/json")
	if initRes.Code != http.StatusCreated {
		t.Fatalf("init: %d %s", initRes.Code, initRes.Body.String())
	}
	var sess struct {
		UploadID string `json:"uploadId"`
	}
	_ = json.Unmarshal(initRes.Body.Bytes(), &sess)

	// Upload chunks (including retry on chunk 0).
	for _, tc := range []struct {
		idx  string
		data string
	}{
		{"0", "wrong"},
		{"0", "hello "},
		{"1", "chunked "},
		{"2", "!"},
	} {
		w := te.do("PUT", api.Prefix+"/files/uploads/"+sess.UploadID+"/chunks/"+tc.idx, strings.NewReader(tc.data), "application/octet-stream")
		if w.Code != http.StatusOK {
			t.Fatalf("chunk %s: %d %s", tc.idx, w.Code, w.Body.String())
		}
	}

	// Complete chunked upload.
	comp := te.do("POST", api.Prefix+"/files/uploads/"+sess.UploadID+"/complete",
		strings.NewReader(`{"chunks":3}`), "application/json")
	if comp.Code != http.StatusCreated {
		t.Fatalf("complete: %d %s", comp.Code, comp.Body.String())
	}
	var done struct {
		File File `json:"file"`
	}
	_ = json.Unmarshal(comp.Body.Bytes(), &done)
	if done.File.Size != 15 || !strings.HasPrefix(done.File.URL, "https://f.example.com/f/") {
		t.Fatalf("unexpected completed file: %+v", done.File)
	}

	// Request on control host redirects to FILES_DOMAIN.
	reqControl := httptest.NewRequest("GET", "https://hoard.example.com/f/"+done.File.ID+"/movie.mp4", nil)
	wControl := httptest.NewRecorder()
	te.mux.ServeHTTP(wControl, reqControl)
	if wControl.Code != http.StatusFound || wControl.Header().Get("Location") != done.File.URL {
		t.Fatalf("control redirect: %d %q", wControl.Code, wControl.Header().Get("Location"))
	}

	// Request on FILES_DOMAIN serves the assembled bytes directly.
	reqFiles := httptest.NewRequest("GET", "https://f.example.com/f/"+done.File.ID+"/movie.mp4", nil)
	wFiles := httptest.NewRecorder()
	te.mux.ServeHTTP(wFiles, reqFiles)
	if wFiles.Code != http.StatusOK || wFiles.Body.String() != "hello chunked !" {
		t.Fatalf("files domain serve: %d %q", wFiles.Code, wFiles.Body.String())
	}
}

func TestFilesSyncSnapshot(t *testing.T) {
	te := newTestEnv(t, db.DriverSQLite, nil)
	up := te.do("PUT", api.Prefix+"/files/upload/photo.jpg?ttl=never", strings.NewReader("JPG"), "image/jpeg")
	if up.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", up.Code, up.Body.String())
	}
	snap := te.do("GET", api.Prefix+"/sync/files", nil, "")
	if snap.Code != http.StatusOK {
		t.Fatalf("sync snapshot: %d %s", snap.Code, snap.Body.String())
	}
	var res struct {
		Rows []File `json:"rows"`
	}
	if err := json.Unmarshal(snap.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 || res.Rows[0].Filename != "photo.jpg" || res.Rows[0].UploaderEmail != "alice@example.com" {
		t.Fatalf("unexpected sync rows: %+v", res.Rows)
	}
}
