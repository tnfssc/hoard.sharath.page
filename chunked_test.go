package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func doReq(srv *Server, method, target, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	return rec
}

func TestChunkedUploadRoundTrip(t *testing.T) {
	srv := newTestServer(t)
	srv.cfg.BaseURL = "https://hoard.example"
	acme := createTenant(t, srv, "acme")
	tok, _, _ := mintJWT([]byte(acme.JWTSecret), "laptop", time.Hour)

	part0 := "hello "
	part1 := "chunked "
	part2 := "world!\n"
	want := part0 + part1 + part2

	// Start session via JSON body with declared size and TTL.
	initBody := fmt.Sprintf(`{"filename":"report.txt","ttl":"12h","size":%d}`, len(want))
	rec := doReq(srv, http.MethodPost, "/t/acme/uploads", tok, initBody)
	if rec.Code != http.StatusCreated {
		t.Fatalf("init status = %d: %s", rec.Code, rec.Body.String())
	}
	var initResp chunkedInitResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &initResp); err != nil {
		t.Fatalf("decode init: %v", err)
	}
	if !validUploadID(initResp.UploadID) {
		t.Fatalf("unexpected upload_id: %q", initResp.UploadID)
	}
	if initResp.MaxUploadBytes != 1<<20 {
		t.Fatalf("max_upload_bytes = %d, want %d", initResp.MaxUploadBytes, 1<<20)
	}

	// Upload chunks out of order, and retry chunk 1 with different then final data.
	for _, step := range []struct {
		idx  int
		data string
	}{
		{2, part2},
		{1, "wrong-1!"},
		{0, part0},
		{1, part1},
	} {
		rec = doReq(srv, http.MethodPut, fmt.Sprintf("/t/acme/uploads/%s/chunks/%d", initResp.UploadID, step.idx), tok, step.data)
		if rec.Code != http.StatusOK {
			t.Fatalf("put chunk %d status = %d: %s", step.idx, rec.Code, rec.Body.String())
		}
	}

	// In-progress upload must not show up in Store.List.
	files, err := srv.store.List("acme", time.Now())
	if err != nil || len(files) != 0 {
		t.Fatalf("List during upload = %v, %v; want empty", files, err)
	}

	// Complete session.
	rec = doReq(srv, http.MethodPost, fmt.Sprintf("/t/acme/uploads/%s/complete", initResp.UploadID), tok, `{"chunks":3}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("complete status = %d: %s", rec.Code, rec.Body.String())
	}
	var up uploadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &up); err != nil {
		t.Fatalf("decode complete: %v", err)
	}
	if up.Size != int64(len(want)) || up.Filename != "report.txt" {
		t.Fatalf("unexpected upload response: %+v", up)
	}
	if !strings.HasPrefix(up.URL, "https://hoard.example/t/acme/f/") {
		t.Fatalf("unexpected url: %q", up.URL)
	}

	// Session directory should be cleaned up.
	if _, err := os.Stat(srv.store.uploadDir("acme", initResp.UploadID)); !os.IsNotExist(err) {
		t.Fatalf("session dir still exists after complete: %v", err)
	}

	// Serve the assembled file and verify exact bytes and content type.
	serveRec := doReq(srv, http.MethodGet, "/t/acme/f/"+up.ID+"/"+up.Filename, "", "")
	if serveRec.Code != http.StatusOK {
		t.Fatalf("serve status = %d", serveRec.Code)
	}
	if serveRec.Body.String() != want {
		t.Fatalf("served body = %q, want %q", serveRec.Body.String(), want)
	}
	if ct := serveRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("content type = %q, want text/plain", ct)
	}

	// Completing again returns 404.
	if rec = doReq(srv, http.MethodPost, fmt.Sprintf("/t/acme/uploads/%s/complete", initResp.UploadID), tok, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("second complete status = %d, want 404", rec.Code)
	}
}

func TestChunkedUploadQueryInitAndTextFormat(t *testing.T) {
	srv := newTestServer(t)
	srv.cfg.BaseURL = "https://hoard.example"
	tok, _, _ := mintJWT(srv.cfg.JWTSecret, "ci", time.Hour)

	rec := doReq(srv, http.MethodPost, "/uploads?filename=build.apk&ttl=24h", tok, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("legacy init status = %d: %s", rec.Code, rec.Body.String())
	}
	var initResp chunkedInitResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &initResp)

	if rec = doReq(srv, http.MethodPut, "/uploads/"+initResp.UploadID+"/chunks/0", tok, "PK\x03\x04abc"); rec.Code != http.StatusOK {
		t.Fatalf("chunk 0 status = %d", rec.Code)
	}
	rec = doReq(srv, http.MethodPost, "/uploads/"+initResp.UploadID+"/complete?format=text", tok, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("complete status = %d: %s", rec.Code, rec.Body.String())
	}
	url := strings.TrimSpace(rec.Body.String())
	if !strings.HasPrefix(url, "https://hoard.example/f/") || !strings.HasSuffix(url, "/build.apk") {
		t.Fatalf("unexpected text URL: %q", url)
	}
}

func TestChunkedUploadLimitsAndValidation(t *testing.T) {
	srv := newTestServer(t)
	srv.cfg.BaseURL = "https://hoard.example"
	tiny, err := srv.tenants.Create("tiny", 0, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	tok, _, _ := mintJWT([]byte(tiny.JWTSecret), "ci", time.Hour)

	// Declared size over tenant limit fails at init.
	if rec := doReq(srv, http.MethodPost, "/t/tiny/uploads?filename=big.bin&size=11", tok, ""); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize init status = %d, want 413", rec.Code)
	}

	// Start valid session without declared size.
	rec := doReq(srv, http.MethodPost, "/t/tiny/uploads?filename=ok.bin", tok, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("init status = %d", rec.Code)
	}
	var initResp chunkedInitResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &initResp)
	id := initResp.UploadID

	// Invalid chunk indices.
	for _, bad := range []string{"-1", "abc", "10000"} {
		if rec := doReq(srv, http.MethodPut, "/t/tiny/uploads/"+id+"/chunks/"+bad, tok, "a"); rec.Code != http.StatusBadRequest {
			t.Errorf("chunk %q status = %d, want 400", bad, rec.Code)
		}
	}

	// Put 6 bytes in chunk 0.
	if rec := doReq(srv, http.MethodPut, "/t/tiny/uploads/"+id+"/chunks/0", tok, "123456"); rec.Code != http.StatusOK {
		t.Fatalf("chunk 0 status = %d", rec.Code)
	}
	// Put 5 bytes in chunk 1 -> total 11 > 10 -> 413.
	if rec := doReq(srv, http.MethodPut, "/t/tiny/uploads/"+id+"/chunks/1", tok, "78901"); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize chunk 1 status = %d, want 413", rec.Code)
	}
	// Overwriting chunk 0 with 6 bytes stays within 10 -> 200.
	if rec := doReq(srv, http.MethodPut, "/t/tiny/uploads/"+id+"/chunks/0", tok, "abcdef"); rec.Code != http.StatusOK {
		t.Fatalf("overwrite chunk 0 status = %d, want 200", rec.Code)
	}
	// Put chunk 2 leaving a gap at chunk 1.
	if rec := doReq(srv, http.MethodPut, "/t/tiny/uploads/"+id+"/chunks/2", tok, "gh"); rec.Code != http.StatusOK {
		t.Fatalf("chunk 2 status = %d", rec.Code)
	}
	// Completing with a gap fails with 400.
	if rec := doReq(srv, http.MethodPost, "/t/tiny/uploads/"+id+"/complete", tok, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("gap complete status = %d, want 400", rec.Code)
	}
	// Fill chunk 1 (total 10 bytes), wrong count fails, right count succeeds.
	if rec := doReq(srv, http.MethodPut, "/t/tiny/uploads/"+id+"/chunks/1", tok, "ij"); rec.Code != http.StatusOK {
		t.Fatalf("chunk 1 status = %d", rec.Code)
	}
	if rec := doReq(srv, http.MethodPost, "/t/tiny/uploads/"+id+"/complete", tok, `{"chunks":2}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong count complete status = %d, want 400", rec.Code)
	}
	if rec := doReq(srv, http.MethodPost, "/t/tiny/uploads/"+id+"/complete", tok, `{"chunks":3}`); rec.Code != http.StatusCreated {
		t.Fatalf("final complete status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestChunkedUploadIsolationAbortAndSweep(t *testing.T) {
	srv := newTestServer(t)
	srv.cfg.BaseURL = "https://hoard.example"
	a := createTenant(t, srv, "alpha")
	b := createTenant(t, srv, "beta")
	tokA, _, _ := mintJWT([]byte(a.JWTSecret), "ci", time.Hour)
	tokB, _, _ := mintJWT([]byte(b.JWTSecret), "ci", time.Hour)

	rec := doReq(srv, http.MethodPost, "/t/alpha/uploads?filename=secret.bin", tokA, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("init status = %d", rec.Code)
	}
	var initResp chunkedInitResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &initResp)
	id := initResp.UploadID

	// Tenant beta cannot access alpha's upload session.
	if rec := doReq(srv, http.MethodPut, "/t/beta/uploads/"+id+"/chunks/0", tokB, "x"); rec.Code != http.StatusNotFound {
		t.Errorf("cross-tenant chunk put = %d, want 404", rec.Code)
	}
	if rec := doReq(srv, http.MethodPost, "/t/beta/uploads/"+id+"/complete", tokB, ""); rec.Code != http.StatusNotFound {
		t.Errorf("cross-tenant complete = %d, want 404", rec.Code)
	}
	if rec := doReq(srv, http.MethodDelete, "/t/beta/uploads/"+id, tokB, ""); rec.Code != http.StatusNotFound {
		t.Errorf("cross-tenant abort = %d, want 404", rec.Code)
	}

	// Abort deletes the session.
	if rec := doReq(srv, http.MethodDelete, "/t/alpha/uploads/"+id, tokA, ""); rec.Code != http.StatusOK {
		t.Fatalf("abort status = %d", rec.Code)
	}
	if rec := doReq(srv, http.MethodPut, "/t/alpha/uploads/"+id+"/chunks/0", tokA, "x"); rec.Code != http.StatusNotFound {
		t.Fatalf("put after abort = %d, want 404", rec.Code)
	}

	// Sweep cleans up stale abandoned sessions, keeps fresh ones.
	rec1 := doReq(srv, http.MethodPost, "/t/alpha/uploads?filename=stale.bin", tokA, "")
	rec2 := doReq(srv, http.MethodPost, "/t/alpha/uploads?filename=fresh.bin", tokA, "")
	var stale, fresh chunkedInitResponse
	_ = json.Unmarshal(rec1.Body.Bytes(), &stale)
	_ = json.Unmarshal(rec2.Body.Bytes(), &fresh)

	staleDir := srv.store.uploadDir("alpha", stale.UploadID)
	old := time.Now().Add(-2 * orphanGrace)
	_ = os.Chtimes(filepath.Join(staleDir, sessionName), old, old)
	_ = os.Chtimes(staleDir, old, old)

	srv.store.Sweep(time.Now())

	if _, err := os.Stat(staleDir); !os.IsNotExist(err) {
		t.Errorf("stale upload dir was not swept")
	}
	if _, err := os.Stat(srv.store.uploadDir("alpha", fresh.UploadID)); err != nil {
		t.Errorf("fresh upload dir was unexpectedly swept: %v", err)
	}
}

func TestChunkedUploadConcurrentChunks(t *testing.T) {
	srv := newTestServer(t)
	srv.cfg.BaseURL = "https://hoard.example"
	acme := createTenant(t, srv, "acme")
	tok, _, _ := mintJWT([]byte(acme.JWTSecret), "ci", time.Hour)

	const numChunks = 16
	rec := doReq(srv, http.MethodPost, "/t/acme/uploads?filename=parallel.bin", tok, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("init status = %d", rec.Code)
	}
	var initResp chunkedInitResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &initResp)

	var wg sync.WaitGroup
	errs := make(chan error, numChunks)
	for i := range numChunks {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload := bytes.Repeat([]byte{byte('a' + idx)}, 1024)
			r := doReq(srv, http.MethodPut, fmt.Sprintf("/t/acme/uploads/%s/chunks/%d", initResp.UploadID, idx), tok, string(payload))
			if r.Code != http.StatusOK {
				errs <- fmt.Errorf("chunk %d status %d: %s", idx, r.Code, r.Body.String())
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	rec = doReq(srv, http.MethodPost, fmt.Sprintf("/t/acme/uploads/%s/complete", initResp.UploadID), tok, fmt.Sprintf(`{"chunks":%d}`, numChunks))
	if rec.Code != http.StatusCreated {
		t.Fatalf("complete status = %d: %s", rec.Code, rec.Body.String())
	}
	var up uploadResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &up)

	serveRec := doReq(srv, http.MethodGet, "/t/acme/f/"+up.ID+"/"+up.Filename, "", "")
	if serveRec.Code != http.StatusOK {
		t.Fatalf("serve status = %d", serveRec.Code)
	}
	var want bytes.Buffer
	for i := range numChunks {
		want.Write(bytes.Repeat([]byte{byte('a' + i)}, 1024))
	}
	if !bytes.Equal(serveRec.Body.Bytes(), want.Bytes()) {
		t.Fatalf("assembled bytes mismatch: got %d bytes, want %d bytes", serveRec.Body.Len(), want.Len())
	}
}
