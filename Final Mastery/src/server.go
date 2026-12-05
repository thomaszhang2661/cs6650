package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Server holds the HTTP handlers and the background photo pipeline.
//
// Upload path:  POST handler streams the "photo" part to a local spool file,
// assigns seq with the store's atomic counter, writes a "processing" record,
// enqueues a job on an in-process channel and returns 202. Worker goroutines
// take jobs off the channel, upload the spool file to the blob store and flip
// the record to "completed" (conditionally, so a concurrent DELETE wins).
type Server struct {
	st  Store
	bl  Blob
	cfg Config
	log *slog.Logger

	jobs    chan job
	pending atomic.Int64 // jobs accepted but not finished (queued + in progress)
	deleted sync.Map     // photo key -> time.Time, photos deleted while possibly queued
}

type job struct {
	AlbumID, PhotoID, Path, ContentType string
	Size                                int64
	Enqueued                            time.Time
}

func NewServer(st Store, bl Blob, cfg Config, log *slog.Logger) *Server {
	return &Server{st: st, bl: bl, cfg: cfg, log: log, jobs: make(chan job, cfg.QueueSize)}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /albums", s.listAlbums)
	mux.HandleFunc("PUT /albums/{album_id}", s.putAlbum)
	mux.HandleFunc("GET /albums/{album_id}", s.getAlbum)
	mux.HandleFunc("POST /albums/{album_id}/photos", s.uploadPhoto)
	mux.HandleFunc("GET /albums/{album_id}/photos/{photo_id}", s.getPhoto)
	mux.HandleFunc("DELETE /albums/{album_id}/photos/{photo_id}", s.deletePhoto)
	mux.HandleFunc("GET /files/photos/{album_id}/{photo_id}", s.serveFile)
	mux.HandleFunc("GET /debug/stats", s.stats)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, errBody("not found"))
	})
	return s.logRequests(mux)
}

// ------------------------------------------------------------- helpers

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func errBody(msg string) map[string]string { return map[string]string{"error": msg} }

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// retry runs f up to 3 times with a short backoff, for transient AWS errors
// (throttling, a dropped connection) that would otherwise surface as 5xx.
func retry(ctx context.Context, f func() error) error {
	var err error
	for i := 0; i < 3; i++ {
		if err = f(); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(25<<i) * time.Millisecond):
		}
	}
	return err
}

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(c int) { r.code = c; r.ResponseWriter.WriteHeader(c) }

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, code: 200}
		next.ServeHTTP(rec, r)
		d := time.Since(start)
		// Log every non-2xx and every slow request; log the rest only if asked.
		if s.cfg.LogAll || rec.code >= 300 || d > 500*time.Millisecond {
			s.log.Info("req", "method", r.Method, "path", r.URL.Path, "status", rec.code,
				"ms", d.Milliseconds(), "len", r.ContentLength)
		}
	})
}

// ------------------------------------------------------------- health

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"pending": s.pending.Load(), "queued": len(s.jobs)})
}

// ------------------------------------------------------------- albums

func (s *Server) putAlbum(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("album_id")
	var a Album
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&a); err != nil {
		writeJSON(w, http.StatusBadRequest, errBody("invalid JSON body"))
		return
	}
	a.AlbumID = id // the path is authoritative
	var created bool
	err := retry(r.Context(), func() (e error) { created, e = s.st.PutAlbum(r.Context(), a); return })
	if err != nil {
		s.log.Error("put album", "album", id, "err", err)
		writeJSON(w, http.StatusServiceUnavailable, errBody("store unavailable"))
		return
	}
	code := http.StatusOK
	if created {
		code = http.StatusCreated
	}
	writeJSON(w, code, a)
}

func (s *Server) getAlbum(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("album_id")
	var (
		a  Album
		ok bool
	)
	err := retry(r.Context(), func() (e error) { a, ok, e = s.st.GetAlbum(r.Context(), id); return })
	if err != nil {
		s.log.Error("get album", "album", id, "err", err)
		writeJSON(w, http.StatusServiceUnavailable, errBody("store unavailable"))
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, errBody("not found"))
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) listAlbums(w http.ResponseWriter, r *http.Request) {
	var list []Album
	err := retry(r.Context(), func() (e error) { list, e = s.st.ListAlbums(r.Context()); return })
	if err != nil {
		s.log.Error("list albums", "err", err)
		writeJSON(w, http.StatusServiceUnavailable, errBody("store unavailable"))
		return
	}
	if list == nil {
		list = []Album{}
	}
	writeJSON(w, http.StatusOK, list)
}

// ------------------------------------------------------------- photos

func (s *Server) uploadPhoto(w http.ResponseWriter, r *http.Request) {
	albumID := r.PathValue("album_id")
	t0 := time.Now()
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxUpload)

	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "multipart/form-data" {
		writeJSON(w, http.StatusBadRequest, errBody("expected multipart/form-data"))
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errBody("malformed multipart body"))
		return
	}

	photoID := newUUID()
	spool := filepath.Join(s.cfg.SpoolDir, albumID+"_"+photoID)
	var (
		found       bool
		size        int64
		contentType string
	)
	// Stream the photo part straight to disk; a 200 MB upload never sits in memory.
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			os.Remove(spool)
			writeJSON(w, http.StatusBadRequest, errBody("malformed multipart body"))
			return
		}
		if part.FormName() != "photo" || found {
			part.Close()
			continue
		}
		f, err := os.Create(spool)
		if err != nil {
			s.log.Error("spool create", "err", err)
			writeJSON(w, http.StatusServiceUnavailable, errBody("cannot store upload"))
			return
		}
		size, err = io.Copy(f, part)
		cerr := f.Close()
		part.Close()
		if err != nil || cerr != nil {
			os.Remove(spool)
			writeJSON(w, http.StatusBadRequest, errBody("could not read photo"))
			return
		}
		found = true
		contentType = part.Header.Get("Content-Type")
	}
	if !found || size == 0 {
		os.Remove(spool)
		writeJSON(w, http.StatusBadRequest, errBody("missing photo field"))
		return
	}
	if contentType == "" || contentType == "application/octet-stream" {
		contentType = sniff(spool)
	}

	tBody := time.Now()

	// seq is assigned here, synchronously, after the body is known to be valid
	// (so a rejected upload never burns a number and leaves a gap).
	ctx := r.Context()
	var seq int64
	if err := retry(ctx, func() (e error) { seq, e = s.st.NextSeq(ctx, albumID); return }); err != nil {
		os.Remove(spool)
		s.log.Error("next seq", "album", albumID, "err", err)
		writeJSON(w, http.StatusServiceUnavailable, errBody("store unavailable"))
		return
	}
	tSeq := time.Now()
	p := Photo{AlbumID: albumID, PhotoID: photoID, Seq: seq, Status: StatusProcessing}
	if err := retry(ctx, func() error { return s.st.PutPhoto(ctx, p) }); err != nil {
		os.Remove(spool)
		s.log.Error("put photo", "album", albumID, "err", err)
		writeJSON(w, http.StatusServiceUnavailable, errBody("store unavailable"))
		return
	}

	tPut := time.Now()
	s.enqueue(job{AlbumID: albumID, PhotoID: photoID, Path: spool, ContentType: contentType, Size: size, Enqueued: tPut})
	if s.cfg.LogPhases {
		s.log.Info("upload accepted", "photo", photoID, "seq", seq, "bytes", size,
			"body_ms", tBody.Sub(t0).Milliseconds(), "seq_ms", tSeq.Sub(tBody).Milliseconds(),
			"put_ms", tPut.Sub(tSeq).Milliseconds(), "pending", s.pending.Load())
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"photo_id": photoID,
		"seq":      seq,
		"status":   StatusProcessing,
	})
}

func sniff(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "application/octet-stream"
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := f.Read(buf)
	return http.DetectContentType(buf[:n])
}

func (s *Server) getPhoto(w http.ResponseWriter, r *http.Request) {
	albumID, photoID := r.PathValue("album_id"), r.PathValue("photo_id")
	var (
		p  Photo
		ok bool
	)
	err := retry(r.Context(), func() (e error) { p, ok, e = s.st.GetPhoto(r.Context(), albumID, photoID); return })
	if err != nil {
		s.log.Error("get photo", "photo", photoID, "err", err)
		writeJSON(w, http.StatusServiceUnavailable, errBody("store unavailable"))
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, errBody("not found"))
		return
	}
	body := map[string]any{
		"photo_id": p.PhotoID,
		"album_id": p.AlbumID,
		"seq":      p.Seq,
		"status":   p.Status,
	}
	if p.Status == StatusCompleted {
		body["url"] = p.URL
	}
	writeJSON(w, http.StatusOK, body)
}

// deletePhoto removes the record first (so GET returns 404 at once), then the
// file. A worker that is still uploading this photo will find the record gone
// when it tries to mark it completed, and deletes the file it just wrote.
func (s *Server) deletePhoto(w http.ResponseWriter, r *http.Request) {
	albumID, photoID := r.PathValue("album_id"), r.PathValue("photo_id")
	key := photoKey(albumID, photoID)
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()

	var existed bool
	err := retry(ctx, func() (e error) { existed, e = s.st.DeletePhoto(ctx, albumID, photoID); return })
	if err != nil {
		s.log.Error("delete photo record", "photo", photoID, "err", err)
		writeJSON(w, http.StatusServiceUnavailable, errBody("store unavailable"))
		return
	}
	if !existed {
		writeJSON(w, http.StatusNotFound, errBody("not found"))
		return
	}
	s.deleted.Store(key, time.Now())
	if err := retry(ctx, func() error { return s.bl.Delete(ctx, key) }); err != nil {
		// The record is gone, so the photo is deleted from the client's view;
		// finish removing the file in the background rather than fail the call.
		s.log.Error("delete blob, retrying in background", "key", key, "err", err)
		go func() {
			bg, c := context.WithTimeout(context.Background(), time.Minute)
			defer c()
			_ = retry(bg, func() error { return s.bl.Delete(bg, key) })
		}()
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveFile streams a stored photo; it is the photo URL when the bucket is
// not public, and always in local mode.
func (s *Server) serveFile(w http.ResponseWriter, r *http.Request) {
	key := photoKey(r.PathValue("album_id"), r.PathValue("photo_id"))
	rc, ct, err := s.bl.Open(r.Context(), key)
	if errors.Is(err, ErrNoBlob) {
		writeJSON(w, http.StatusNotFound, errBody("not found"))
		return
	}
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errBody("blob unavailable"))
		return
	}
	defer rc.Close()
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	_, _ = io.Copy(w, rc)
}

// ------------------------------------------------------------- worker

func (s *Server) enqueue(j job) {
	s.pending.Add(1)
	select {
	case s.jobs <- j:
	default:
		// Queue full: never block the request; process on a fresh goroutine.
		go s.process(j)
	}
}

func (s *Server) StartWorkers(n int) {
	for i := 0; i < n; i++ {
		go func() {
			for j := range s.jobs {
				s.process(j)
			}
		}()
	}
	// Forget tombstones after ten minutes.
	go func() {
		for range time.Tick(time.Minute) {
			cutoff := time.Now().Add(-10 * time.Minute)
			s.deleted.Range(func(k, v any) bool {
				if v.(time.Time).Before(cutoff) {
					s.deleted.Delete(k)
				}
				return true
			})
		}
	}()
}

func (s *Server) process(j job) {
	defer s.pending.Add(-1)
	defer os.Remove(j.Path)
	key := photoKey(j.AlbumID, j.PhotoID)
	if _, gone := s.deleted.Load(key); gone {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	tStart := time.Now()
	if err := retry(ctx, func() error { return s.bl.Put(ctx, key, j.Path, j.ContentType) }); err != nil {
		s.log.Error("upload failed, marking photo failed", "key", key, "err", err)
		_ = retry(ctx, func() error {
			_, e := s.st.FinishPhoto(ctx, j.AlbumID, j.PhotoID, StatusFailed, "")
			return e
		})
		return
	}
	tS3 := time.Now()
	var ok bool
	err := retry(ctx, func() (e error) {
		ok, e = s.st.FinishPhoto(ctx, j.AlbumID, j.PhotoID, StatusCompleted, s.bl.URL(key))
		return
	})
	if err != nil {
		s.log.Error("mark completed failed", "key", key, "err", err)
		return
	}
	if s.cfg.LogPhases {
		s.log.Info("photo completed", "photo", j.PhotoID, "bytes", j.Size,
			"wait_ms", tStart.Sub(j.Enqueued).Milliseconds(), "s3_ms", tS3.Sub(tStart).Milliseconds(),
			"finish_ms", time.Since(tS3).Milliseconds(), "ok", ok)
	}
	if !ok {
		// Deleted while we were uploading: do not leave an orphan file behind.
		_ = retry(ctx, func() error { return s.bl.Delete(ctx, key) })
	}
}

// Recover re-enqueues spool files left by a crash or restart. A spool file
// exists exactly while its photo is accepted but not yet stored, so each one
// whose record is still "processing" is a job to redo; the upload and the
// conditional status update are both idempotent, so redoing is safe.
func (s *Server) Recover(ctx context.Context) {
	entries, err := os.ReadDir(s.cfg.SpoolDir)
	if err != nil {
		return
	}
	n := 0
	for _, e := range entries {
		albumID, photoID, ok := strings.Cut(e.Name(), "_")
		path := filepath.Join(s.cfg.SpoolDir, e.Name())
		if !ok {
			os.Remove(path)
			continue
		}
		p, found, err := s.st.GetPhoto(ctx, albumID, photoID)
		if err != nil || !found || p.Status != StatusProcessing {
			os.Remove(path)
			continue
		}
		s.enqueue(job{AlbumID: albumID, PhotoID: photoID, Path: path, ContentType: sniff(path), Enqueued: time.Now()})
		n++
	}
	if n > 0 {
		s.log.Info("recovered spooled photos", "count", n)
	}
}
