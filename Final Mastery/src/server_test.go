package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"
	"time"
)

// slowBlob delays Put so tests can act while a photo is still processing.
type slowBlob struct {
	Blob
	delay time.Duration
}

func (b slowBlob) Put(ctx context.Context, key, path, ct string) error {
	time.Sleep(b.delay)
	return b.Blob.Put(ctx, key, path, ct)
}

func newTestServer(t *testing.T, delay time.Duration) (*httptest.Server, *Server) {
	t.Helper()
	ts := httptest.NewUnstartedServer(nil)
	base := "http://" + ts.Listener.Addr().String()
	cfg := loadConfig()
	cfg.SpoolDir = t.TempDir()
	cfg.Workers = 8
	cfg.QueueSize = 1000
	var bl Blob = NewDiskBlob(t.TempDir(), base)
	if delay > 0 {
		bl = slowBlob{bl, delay}
	}
	srv := NewServer(NewMemStore(), bl, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv.StartWorkers(cfg.Workers)
	ts.Config.Handler = srv.Routes()
	ts.Start()
	t.Cleanup(ts.Close)
	return ts, srv
}

func do(t *testing.T, method, url string, body io.Reader, ct string) (int, map[string]any, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, url, body)
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return resp.StatusCode, m, raw
}

func upload(t *testing.T, base, album string, data []byte) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("photo", "p.jpg")
	fw.Write(data)
	mw.Close()
	code, m, _ := do(t, "POST", base+"/albums/"+album+"/photos", &buf, mw.FormDataContentType())
	return code, m
}

func waitStatus(t *testing.T, base, album, photo, want string) map[string]any {
	t.Helper()
	for i := 0; i < 200; i++ {
		_, m, _ := do(t, "GET", base+"/albums/"+album+"/photos/"+photo, nil, "")
		if m["status"] == want {
			return m
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("photo %s never reached %s", photo, want)
	return nil
}

func TestHealth(t *testing.T) {
	ts, _ := newTestServer(t, 0)
	code, _, raw := do(t, "GET", ts.URL+"/health", nil, "")
	if code != 200 || string(bytes.TrimSpace(raw)) != `{"status":"ok"}` {
		t.Fatalf("health = %d %s", code, raw)
	}
}

func TestAlbumCRUD(t *testing.T) {
	ts, _ := newTestServer(t, 0)
	id := newUUID()
	body := fmt.Sprintf(`{"album_id":%q,"title":"T","description":"D","owner":"o@x.edu"}`, id)
	code, m, _ := do(t, "PUT", ts.URL+"/albums/"+id, bytes.NewBufferString(body), "application/json")
	if code != 201 || m["title"] != "T" {
		t.Fatalf("create = %d %v", code, m)
	}
	code, _, _ = do(t, "PUT", ts.URL+"/albums/"+id, bytes.NewBufferString(body), "application/json")
	if code != 200 {
		t.Fatalf("second PUT = %d, want 200", code)
	}
	code, m, _ = do(t, "GET", ts.URL+"/albums/"+id, nil, "")
	if code != 200 || m["album_id"] != id || m["owner"] != "o@x.edu" || m["description"] != "D" {
		t.Fatalf("get = %d %v", code, m)
	}
	code, m, _ = do(t, "GET", ts.URL+"/albums/"+newUUID(), nil, "")
	if code != 404 || m["error"] != "not found" {
		t.Fatalf("missing = %d %v", code, m)
	}
	_, _, raw := do(t, "GET", ts.URL+"/albums", nil, "")
	var list []Album
	if err := json.Unmarshal(raw, &list); err != nil || len(list) != 1 {
		t.Fatalf("list = %s", raw)
	}
}

func TestUploadCompleteDelete(t *testing.T) {
	ts, _ := newTestServer(t, 0)
	album := newUUID()
	code, m := upload(t, ts.URL, album, []byte("\xff\xd8\xff fake jpeg"))
	if code != 202 || m["status"] != "processing" || m["seq"] != float64(1) {
		t.Fatalf("upload = %d %v", code, m)
	}
	photo := m["photo_id"].(string)
	done := waitStatus(t, ts.URL, album, photo, "completed")
	url := done["url"].(string)
	if done["seq"] != float64(1) {
		t.Fatalf("seq missing after completion: %v", done)
	}
	if resp, err := http.Get(url); err != nil || resp.StatusCode != 200 {
		t.Fatalf("url fetch failed: %v %v", err, resp)
	}
	code, _, _ = do(t, "DELETE", ts.URL+"/albums/"+album+"/photos/"+photo, nil, "")
	if code != 204 {
		t.Fatalf("delete = %d", code)
	}
	code, _, _ = do(t, "GET", ts.URL+"/albums/"+album+"/photos/"+photo, nil, "")
	if code != 404 {
		t.Fatalf("get after delete = %d", code)
	}
	if resp, _ := http.Get(url); resp.StatusCode == 200 {
		t.Fatalf("file still served after delete")
	}
	code, _, _ = do(t, "DELETE", ts.URL+"/albums/"+album+"/photos/"+photo, nil, "")
	if code != 404 {
		t.Fatalf("second delete = %d, want 404", code)
	}
}

func TestUploadBadRequests(t *testing.T) {
	ts, _ := newTestServer(t, 0)
	album := newUUID()
	code, _, _ := do(t, "POST", ts.URL+"/albums/"+album+"/photos", bytes.NewBufferString("x"), "text/plain")
	if code != 400 {
		t.Fatalf("non-multipart = %d", code)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("other", "x")
	mw.Close()
	code, _, _ = do(t, "POST", ts.URL+"/albums/"+album+"/photos", &buf, mw.FormDataContentType())
	if code != 400 {
		t.Fatalf("missing photo = %d", code)
	}
	// Rejected uploads must not consume a seq.
	_, m := upload(t, ts.URL, album, []byte("img"))
	if m["seq"] != float64(1) {
		t.Fatalf("first good upload seq = %v, want 1", m["seq"])
	}
}

func TestSeqConcurrentPerAlbum(t *testing.T) {
	ts, _ := newTestServer(t, 0)
	albums := []string{newUUID(), newUUID()}
	const n = 50
	var mu sync.Mutex
	seqs := map[string][]int{}
	var wg sync.WaitGroup
	for _, a := range albums {
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(a string) {
				defer wg.Done()
				_, m := upload(t, ts.URL, a, []byte("img"))
				mu.Lock()
				seqs[a] = append(seqs[a], int(m["seq"].(float64)))
				mu.Unlock()
			}(a)
		}
	}
	wg.Wait()
	for _, a := range albums {
		got := seqs[a]
		sort.Ints(got)
		for i, v := range got {
			if v != i+1 {
				t.Fatalf("album %s seqs not 1..%d: %v", a, n, got)
			}
		}
	}
}

func TestDeleteWhileProcessing(t *testing.T) {
	ts, srv := newTestServer(t, 200*time.Millisecond)
	album := newUUID()
	_, m := upload(t, ts.URL, album, []byte("img"))
	photo := m["photo_id"].(string)
	code, _, _ := do(t, "DELETE", ts.URL+"/albums/"+album+"/photos/"+photo, nil, "")
	if code != 204 {
		t.Fatalf("delete = %d", code)
	}
	// Wait for the worker to drain, then the photo must stay gone and no file remain.
	for srv.pending.Load() > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	code, _, _ = do(t, "GET", ts.URL+"/albums/"+album+"/photos/"+photo, nil, "")
	if code != 404 {
		t.Fatalf("photo resurrected: %d", code)
	}
	if resp, _ := http.Get(ts.URL + "/files/" + photoKey(album, photo)); resp.StatusCode == 200 {
		t.Fatalf("orphan file left after delete-while-processing")
	}
	// The next upload continues the sequence; seqs are never reused.
	_, m = upload(t, ts.URL, album, []byte("img"))
	if m["seq"] != float64(2) {
		t.Fatalf("seq after delete = %v, want 2", m["seq"])
	}
}

func TestDeleteWrongAlbum(t *testing.T) {
	ts, _ := newTestServer(t, 0)
	a, b := newUUID(), newUUID()
	_, m := upload(t, ts.URL, a, []byte("img"))
	photo := m["photo_id"].(string)
	waitStatus(t, ts.URL, a, photo, "completed")
	code, _, _ := do(t, "DELETE", ts.URL+"/albums/"+b+"/photos/"+photo, nil, "")
	if code != 404 {
		t.Fatalf("delete via wrong album = %d", code)
	}
	waitStatus(t, ts.URL, a, photo, "completed")
}
