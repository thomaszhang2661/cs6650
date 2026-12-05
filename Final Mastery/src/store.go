package main

import (
	"context"
	"sort"
	"sync"
)

// Album is the metadata record for one album, exactly the four contract fields.
type Album struct {
	AlbumID     string `json:"album_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Owner       string `json:"owner"`
}

// Photo statuses, checked literally by the contract.
const (
	StatusProcessing = "processing"
	StatusCompleted  = "completed"
	StatusFailed     = "failed"
)

// Photo is the metadata record for one uploaded photo.
type Photo struct {
	AlbumID string
	PhotoID string
	Seq     int64
	Status  string
	URL     string
}

// Store is the metadata store. DynamoStore is used in production; MemStore
// is used for local runs and unit tests.
type Store interface {
	// PutAlbum creates or replaces an album; created reports whether it was new.
	PutAlbum(ctx context.Context, a Album) (created bool, err error)
	GetAlbum(ctx context.Context, albumID string) (Album, bool, error)
	ListAlbums(ctx context.Context) ([]Album, error)

	// NextSeq atomically increments and returns the album's photo counter.
	// It is called synchronously in the upload handler, so every photo has
	// its seq before the client sees the 202.
	NextSeq(ctx context.Context, albumID string) (int64, error)

	PutPhoto(ctx context.Context, p Photo) error
	GetPhoto(ctx context.Context, albumID, photoID string) (Photo, bool, error)

	// FinishPhoto moves a photo from processing to status (completed or failed),
	// but only if the record still exists and is still processing. ok=false means
	// the photo was deleted meanwhile, so the caller must clean up the file.
	FinishPhoto(ctx context.Context, albumID, photoID, status, url string) (ok bool, err error)

	// DeletePhoto removes the record; existed reports whether there was one.
	DeletePhoto(ctx context.Context, albumID, photoID string) (existed bool, err error)
}

// MemStore is an in-memory Store with the same semantics as DynamoStore.
type MemStore struct {
	mu       sync.Mutex
	albums   map[string]Album
	counters map[string]int64
	photos   map[[2]string]Photo
}

func NewMemStore() *MemStore {
	return &MemStore{
		albums:   map[string]Album{},
		counters: map[string]int64{},
		photos:   map[[2]string]Photo{},
	}
}

func (m *MemStore) PutAlbum(_ context.Context, a Album) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, existed := m.albums[a.AlbumID]
	m.albums[a.AlbumID] = a
	return !existed, nil
}

func (m *MemStore) GetAlbum(_ context.Context, id string) (Album, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.albums[id]
	return a, ok, nil
}

func (m *MemStore) ListAlbums(_ context.Context) ([]Album, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Album, 0, len(m.albums))
	for _, a := range m.albums {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AlbumID < out[j].AlbumID })
	return out, nil
}

func (m *MemStore) NextSeq(_ context.Context, id string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.counters[id]++
	return m.counters[id], nil
}

func (m *MemStore) PutPhoto(_ context.Context, p Photo) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.photos[[2]string{p.AlbumID, p.PhotoID}] = p
	return nil
}

func (m *MemStore) GetPhoto(_ context.Context, albumID, photoID string) (Photo, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.photos[[2]string{albumID, photoID}]
	return p, ok, nil
}

func (m *MemStore) FinishPhoto(_ context.Context, albumID, photoID, status, url string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := [2]string{albumID, photoID}
	p, ok := m.photos[k]
	if !ok || p.Status != StatusProcessing {
		return false, nil
	}
	p.Status, p.URL = status, url
	m.photos[k] = p
	return true, nil
}

func (m *MemStore) DeletePhoto(_ context.Context, albumID, photoID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := [2]string{albumID, photoID}
	_, ok := m.photos[k]
	delete(m.photos, k)
	return ok, nil
}
