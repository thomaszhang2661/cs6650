// Command arenasim is a local stand-in for ChaosArena: it runs correctness
// checks modelled on S1-S10 and concurrent load modelled on S11-S15 against
// any base URL, and prints p50/p95/p99 and error rates.
//
//	go run . -base http://localhost:8080
//	go run . -base http://<alb-dns> -conc 50 -large-mb 50
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

var (
	base    = flag.String("base", "http://localhost:8080", "service base URL")
	conc    = flag.Int("conc", 32, "concurrent clients for load scenarios")
	perConn = flag.Int("n", 20, "requests per client for metadata load")
	photoKB = flag.Int("photo-kb", 200, "photo size for S12/S14 uploads")
	largeMB = flag.Int("large-mb", 20, "photo size for S15 uploads")
	largeN  = flag.Int("large-n", 8, "concurrent S15 uploads")
	only    = flag.String("only", "", "run only 'correct' or 'load'")
)

var client = &http.Client{
	Timeout:   5 * time.Minute,
	Transport: &http.Transport{MaxIdleConnsPerHost: 512, MaxIdleConns: 1024},
}

func uuid() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

type resp struct {
	code int
	body map[string]any
	raw  []byte
	err  error
	dur  time.Duration
}

func call(method, path string, body io.Reader, ct string) resp {
	url := path
	if path[0] == '/' {
		url = *base + path
	}
	req, _ := http.NewRequest(method, url, body)
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	start := time.Now()
	r, err := client.Do(req)
	if err != nil {
		return resp{err: err, dur: time.Since(start)}
	}
	defer r.Body.Close()
	raw, _ := io.ReadAll(r.Body)
	out := resp{code: r.StatusCode, raw: raw, dur: time.Since(start)}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func putAlbum(id string) resp {
	b, _ := json.Marshal(map[string]string{"album_id": id, "title": "t-" + id[:8], "description": "d", "owner": "sim@example.edu"})
	return call("PUT", "/albums/"+id, bytes.NewReader(b), "application/json")
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	copy(b, []byte("\xff\xd8\xff\xe0")) // JPEG magic
	return b
}

func upload(album string, data []byte) resp {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		fw, _ := mw.CreateFormFile("photo", "photo.jpg")
		fw.Write(data)
		mw.Close()
		pw.Close()
	}()
	return call("POST", "/albums/"+album+"/photos", pr, mw.FormDataContentType())
}

// waitCompleted polls until the photo leaves "processing"; returns final status.
func waitCompleted(album, photo string, timeout time.Duration) (map[string]any, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		r := call("GET", "/albums/"+album+"/photos/"+photo, nil, "")
		if r.err == nil && r.code == 200 && r.body["status"] != "processing" {
			return r.body, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil, fmt.Errorf("still processing after %v", timeout)
}

// ---------------------------------------------------------------- correctness

type check struct {
	name string
	fn   func() error
}

func expect(cond bool, format string, a ...any) error {
	if !cond {
		return fmt.Errorf(format, a...)
	}
	return nil
}

func correctness() int {
	album := uuid()
	var photo, url string
	checks := []check{
		{"S1 health", func() error {
			r := call("GET", "/health", nil, "")
			return expect(r.err == nil && r.code == 200 && r.body["status"] == "ok", "got %d %s %v", r.code, r.raw, r.err)
		}},
		{"S2 album create+read", func() error {
			r := putAlbum(album)
			if err := expect(r.code == 200 || r.code == 201, "PUT %d %s", r.code, r.raw); err != nil {
				return err
			}
			r2 := putAlbum(album)
			if err := expect(r2.code == 200 || r2.code == 201, "second PUT %d", r2.code); err != nil {
				return err
			}
			g := call("GET", "/albums/"+album, nil, "")
			if err := expect(g.code == 200 && g.body["album_id"] == album && g.body["owner"] == "sim@example.edu" && g.body["title"] != nil && g.body["description"] == "d", "GET %d %s", g.code, g.raw); err != nil {
				return err
			}
			m := call("GET", "/albums/"+uuid(), nil, "")
			return expect(m.code == 404 && m.body["error"] == "not found", "missing album %d %s", m.code, m.raw)
		}},
		{"S3 async upload", func() error {
			r := upload(album, randomBytes(50<<10))
			if err := expect(r.code == 202 && r.body["status"] == "processing" && r.body["seq"] != nil, "POST %d %s", r.code, r.raw); err != nil {
				return err
			}
			photo, _ = r.body["photo_id"].(string)
			st, err := waitCompleted(album, photo, 30*time.Second)
			if err != nil {
				return err
			}
			url, _ = st["url"].(string)
			if err := expect(st["status"] == "completed" && url != "" && st["seq"] != nil && st["album_id"] == album, "final %v", st); err != nil {
				return err
			}
			f := call("GET", url, nil, "")
			return expect(f.code == 200, "url fetch %d", f.code)
		}},
		{"S4 delete", func() error {
			start := time.Now()
			d := call("DELETE", "/albums/"+album+"/photos/"+photo, nil, "")
			if err := expect((d.code == 200 || d.code == 204) && time.Since(start) < 5*time.Second, "DELETE %d in %v", d.code, time.Since(start)); err != nil {
				return err
			}
			g := call("GET", "/albums/"+album+"/photos/"+photo, nil, "")
			f := call("GET", url, nil, "")
			return expect(g.code == 404 && f.code != 200, "after delete: GET %d, url %d", g.code, f.code)
		}},
		{"S5 list albums", func() error {
			r := call("GET", "/albums", nil, "")
			var arr []map[string]any
			if json.Unmarshal(r.raw, &arr) != nil {
				var w struct{ Albums []map[string]any }
				json.Unmarshal(r.raw, &w)
				arr = w.Albums
			}
			for _, a := range arr {
				if a["album_id"] == album {
					return nil
				}
			}
			return fmt.Errorf("album %s not in list of %d (code %d)", album, len(arr), r.code)
		}},
		{"S6 strict health", func() error {
			req, _ := http.NewRequest("GET", *base+"/health", nil)
			r, err := client.Do(req)
			if err != nil {
				return err
			}
			defer r.Body.Close()
			raw, _ := io.ReadAll(r.Body)
			return expect(r.Header.Get("Content-Type") == "application/json" && bytes.Contains(raw, []byte(`"status":"ok"`)), "ct=%q body=%s", r.Header.Get("Content-Type"), raw)
		}},
		{"S7 delete twice / unknown / wrong album", func() error {
			r := upload(album, randomBytes(10<<10))
			p := r.body["photo_id"].(string)
			if _, err := waitCompleted(album, p, 30*time.Second); err != nil {
				return err
			}
			w := call("DELETE", "/albums/"+uuid()+"/photos/"+p, nil, "")
			if err := expect(w.code < 500 && w.code != 200 && w.code != 204, "wrong-album delete %d", w.code); err != nil {
				return err
			}
			d1 := call("DELETE", "/albums/"+album+"/photos/"+p, nil, "")
			d2 := call("DELETE", "/albums/"+album+"/photos/"+p, nil, "")
			u := call("DELETE", "/albums/"+album+"/photos/"+uuid(), nil, "")
			return expect(d1.code < 300 && d2.code < 500 && u.code < 500, "delete codes %d %d %d", d1.code, d2.code, u.code)
		}},
		{"S8 delete while processing", func() error {
			r := upload(album, randomBytes(5<<20))
			p := r.body["photo_id"].(string)
			d := call("DELETE", "/albums/"+album+"/photos/"+p, nil, "")
			if err := expect(d.code < 300, "delete %d", d.code); err != nil {
				return err
			}
			time.Sleep(3 * time.Second)
			g := call("GET", "/albums/"+album+"/photos/"+p, nil, "")
			return expect(g.code == 404, "photo came back after delete-while-processing: %d %s", g.code, g.raw)
		}},
		{"S9 concurrent deletes of many photos", func() error {
			var ids []string
			for i := 0; i < 10; i++ {
				ids = append(ids, upload(album, randomBytes(20<<10)).body["photo_id"].(string))
			}
			var urls []string
			for _, p := range ids {
				st, err := waitCompleted(album, p, 30*time.Second)
				if err != nil {
					return err
				}
				urls = append(urls, st["url"].(string))
			}
			var wg sync.WaitGroup
			var bad atomic.Int32
			for _, p := range ids {
				wg.Add(1)
				go func(p string) {
					defer wg.Done()
					if d := call("DELETE", "/albums/"+album+"/photos/"+p, nil, ""); d.code >= 300 {
						bad.Add(1)
					}
				}(p)
			}
			wg.Wait()
			for i, p := range ids {
				if call("GET", "/albums/"+album+"/photos/"+p, nil, "").code != 404 || call("GET", urls[i], nil, "").code == 200 {
					bad.Add(1)
				}
			}
			return expect(bad.Load() == 0, "%d failures", bad.Load())
		}},
		{"S10 per-album seq under concurrency", func() error {
			a, b := uuid(), uuid()
			putAlbum(a)
			putAlbum(b)
			var mu sync.Mutex
			seqs := map[string][]int{}
			var wg sync.WaitGroup
			for _, al := range []string{a, b} {
				for i := 0; i < 20; i++ {
					wg.Add(1)
					go func(al string) {
						defer wg.Done()
						r := upload(al, randomBytes(4<<10))
						if v, ok := r.body["seq"].(float64); ok {
							mu.Lock()
							seqs[al] = append(seqs[al], int(v))
							mu.Unlock()
						}
					}(al)
				}
			}
			wg.Wait()
			for _, al := range []string{a, b} {
				s := seqs[al]
				sort.Ints(s)
				for i, v := range s {
					if v != i+1 {
						return fmt.Errorf("album %s seqs %v", al[:8], s)
					}
				}
				if len(s) != 20 {
					return fmt.Errorf("album %s got %d seqs", al[:8], len(s))
				}
			}
			return nil
		}},
	}
	failed := 0
	for _, c := range checks {
		start := time.Now()
		err := c.fn()
		status := "PASS"
		if err != nil {
			status = "FAIL: " + err.Error()
			failed++
		}
		fmt.Printf("%-42s %6dms  %s\n", c.name, time.Since(start).Milliseconds(), status)
	}
	return failed
}

// ---------------------------------------------------------------- load

type stats struct {
	mu   sync.Mutex
	lat  []time.Duration
	errs int
}

func (s *stats) add(d time.Duration, isErr bool) {
	s.mu.Lock()
	s.lat = append(s.lat, d)
	if isErr {
		s.errs++
	}
	s.mu.Unlock()
}

func (s *stats) report(name string, wall time.Duration) {
	sort.Slice(s.lat, func(i, j int) bool { return s.lat[i] < s.lat[j] })
	pct := func(p float64) int64 {
		if len(s.lat) == 0 {
			return 0
		}
		return s.lat[int(p*float64(len(s.lat)-1))].Milliseconds()
	}
	fmt.Printf("%-34s n=%-5d p50=%-6d p95=%-6d p99=%-6d err=%.1f%%  wall=%v\n",
		name, len(s.lat), pct(.5), pct(.95), pct(.99), 100*float64(s.errs)/float64(max(1, len(s.lat))), wall.Round(time.Millisecond))
}

func isErr(r resp) bool { return r.err != nil || r.code >= 500 }

func parallel(n int, f func(i int)) time.Duration {
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) { defer wg.Done(); f(i) }(i)
	}
	wg.Wait()
	return time.Since(start)
}

// uploadToCompleted records POST->202 and POST->completed latencies.
func uploadToCompleted(album string, data []byte, accept, complete *stats) {
	start := time.Now()
	r := upload(album, data)
	if accept != nil {
		accept.add(time.Since(start), isErr(r) || r.code != 202)
	}
	if r.code != 202 {
		complete.add(time.Since(start), true)
		return
	}
	st, err := waitCompleted(album, r.body["photo_id"].(string), 2*time.Minute)
	complete.add(time.Since(start), err != nil || st["status"] != "completed")
}

func load() {
	health := func() {
		r := call("GET", "/health", nil, "")
		fmt.Printf("   (health probe: %d in %v)\n", r.code, r.dur.Round(time.Millisecond))
	}
	var albums []string
	var amu sync.Mutex

	s11 := &stats{}
	w := parallel(*conc, func(int) {
		for j := 0; j < *perConn; j++ {
			id := uuid()
			r := putAlbum(id)
			s11.add(r.dur, isErr(r))
			amu.Lock()
			albums = append(albums, id)
			amu.Unlock()
		}
	})
	s11.report("S11 concurrent album creates", w)
	health()

	s12 := &stats{}
	data := randomBytes(*photoKB << 10)
	w = parallel(*conc, func(i int) {
		for j := 0; j < 3; j++ {
			uploadToCompleted(albums[i%len(albums)], data, nil, s12)
		}
	})
	s12.report("S12 uploads POST->completed", w)
	health()

	s13 := &stats{}
	w = parallel(*conc, func(i int) {
		for j := 0; j < *perConn; j++ {
			id := albums[(i*(*perConn)+j)%len(albums)]
			var r resp
			if j%3 == 0 {
				r = putAlbum(id)
			} else {
				r = call("GET", "/albums/"+id, nil, "")
			}
			s13.add(r.dur, isErr(r))
		}
	})
	s13.report("S13 mixed metadata", w)
	health()

	s14m, s14u := &stats{}, &stats{}
	w = parallel(*conc, func(i int) {
		if i%2 == 0 {
			for j := 0; j < *perConn; j++ {
				id := albums[(i+j)%len(albums)]
				r := call("GET", "/albums/"+id, nil, "")
				s14m.add(r.dur, isErr(r))
			}
		} else {
			for j := 0; j < 3; j++ {
				uploadToCompleted(albums[i%len(albums)], data, nil, s14u)
			}
		}
	})
	s14m.report("S14 metadata (with uploads)", w)
	s14u.report("S14 uploads POST->completed", w)
	health()

	s15a, s15c := &stats{}, &stats{}
	big := randomBytes(*largeMB << 20)
	w = parallel(*largeN, func(i int) { uploadToCompleted(albums[i%len(albums)], big, s15a, s15c) })
	s15a.report(fmt.Sprintf("S15 large(%dMB) POST->202", *largeMB), w)
	s15c.report(fmt.Sprintf("S15 large(%dMB) POST->completed", *largeMB), w)
	health()

	lr := call("GET", "/albums", nil, "")
	fmt.Printf("GET /albums after load: %d, %d bytes, %v\n", lr.code, len(lr.raw), lr.dur.Round(time.Millisecond))
}

func main() {
	flag.Parse()
	failed := 0
	if *only != "load" {
		failed = correctness()
	}
	if *only != "correct" {
		load()
	}
	if failed > 0 {
		os.Exit(1)
	}
}
