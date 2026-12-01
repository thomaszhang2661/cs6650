package main

import "sync"

// Version is the logical version of one key.
//
// Counter goes up by one on every write to the key. Node is the id of the node
// that coordinated the write. In leader-follower every write goes through the
// leader, so Node is always the leader's id and Counter alone orders writes.
// In leaderless two coordinators can pick the same Counter for concurrent
// writes; Node breaks the tie, so every replica orders the two writes the same
// way and all replicas converge on the same winner (last writer wins).
type Version struct {
	Counter uint64 `json:"counter"`
	Node    int    `json:"node"`
}

// Less orders versions by (Counter, Node).
func (v Version) Less(o Version) bool {
	if v.Counter != o.Counter {
		return v.Counter < o.Counter
	}
	return v.Node < o.Node
}

// Entry is a value and its version. The zero Entry (Counter 0) means "absent".
type Entry struct {
	Value   string  `json:"value"`
	Version Version `json:"version"`
}

// Store is the in-memory hash table on one node. Nothing is persisted.
//
// epoch numbers the store's lifetimes: every reset starts a new epoch, and a
// replication message carries the epoch its write was made in. A message from
// an older epoch is refused, so writes still being replicated when the
// cluster was reset cannot reappear afterwards. The epoch is guarded by the
// same lock as the map, so a reset cannot slip in between the check and the
// write.
type Store struct {
	mu    sync.RWMutex
	m     map[string]Entry
	epoch uint64
}

func NewStore() *Store { return &Store{m: make(map[string]Entry)} }

// Get returns the local entry for key.
func (s *Store) Get(key string) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.m[key]
	return e, ok
}

// NextWrite assigns the next version for key, stores value under it and
// returns the new entry and the current epoch. The read of the current version
// and the store happen under one lock, so two concurrent writes on this node
// never get the same version.
func (s *Store) NextWrite(key, value string, node int) (Entry, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := Entry{Value: value, Version: Version{Counter: s.m[key].Version.Counter + 1, Node: node}}
	s.m[key] = e
	return e, s.epoch
}

// Apply stores e only if it is newer than what the node has, and reports
// whether it did. Replication messages for one key can arrive out of order
// (each write has its own replication goroutine), so a replica must never let
// an older version overwrite a newer one. staleEpoch is true when the write
// was made before the last reset; it is then refused.
func (s *Store) Apply(key string, e Entry, epoch uint64) (applied, staleEpoch bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if epoch < s.epoch {
		return false, true
	}
	if cur, ok := s.m[key]; ok && !cur.Version.Less(e.Version) {
		return false, false
	}
	s.m[key] = e
	return true, false
}

// Reset drops every key and moves to epoch (never backwards).
func (s *Store) Reset(epoch uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m = make(map[string]Entry)
	s.epoch = max(s.epoch, epoch)
}

// Epoch is the current epoch.
func (s *Store) Epoch() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.epoch
}

// Len is the number of keys.
func (s *Store) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.m)
}
