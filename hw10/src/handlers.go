package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
)

// Public API
//
//	POST /set         {"key":"k","value":"v"}  -> 201 {"key","value","version","acks"}
//	GET  /get?key=k                            -> 200 {"key","value","version","node","replicas","diverged"} | 404
//	GET  /local_read?key=k                     -> this node's copy only (test endpoint)
//	GET  /config, PUT /config {"r":3,"w":3}    -> read / change R and W on the whole cluster
//	POST /admin/reset                          -> clear every node
//	GET  /health, GET /stats
//
// Internal (node to node)
//
//	POST /internal/replicate {"key","entry","epoch"} -> replica applies a write (sleeps 100ms); 409 if from before the last reset
//	GET  /internal/read?key=k                  -> replica returns its copy (followers sleep 50ms)
func (n *Node) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /set", n.handleSet)
	mux.HandleFunc("GET /get", n.handleGet)
	mux.HandleFunc("GET /local_read", n.handleLocalRead)
	mux.HandleFunc("GET /config", n.handleGetConfig)
	mux.HandleFunc("PUT /config", n.handlePutConfig)
	mux.HandleFunc("POST /admin/reset", n.handleReset)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "node": n.ID, "role": n.Role})
	})
	mux.HandleFunc("GET /stats", n.handleStats)
	mux.HandleFunc("POST /internal/replicate", n.handleReplicate)
	mux.HandleFunc("GET /internal/read", n.handleReplicaRead)
	return mux
}

type setReq struct {
	Key   string  `json:"key"`
	Value *string `json:"value"` // pointer: "" is a valid value, a missing field is not
}

type kvResp struct {
	Key      string  `json:"key"`
	Value    string  `json:"value"`
	Version  Version `json:"version"`
	Node     int     `json:"node"`
	Acks     int     `json:"acks,omitempty"`
	Replicas int     `json:"replicas,omitempty"`
	Diverged bool    `json:"diverged"`
}

func (n *Node) handleSet(w http.ResponseWriter, r *http.Request) {
	var req setReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "body must be JSON {\"key\":..., \"value\":...}")
		return
	}
	if req.Key == "" {
		writeErr(w, http.StatusBadRequest, "key must not be empty")
		return
	}
	if req.Value == nil {
		writeErr(w, http.StatusBadRequest, "value is required (the empty string is allowed)")
		return
	}
	e, acks, err := n.Write(req.Key, *req.Value)
	switch {
	case errors.Is(err, ErrNotLeader):
		// 421 Misdirected Request: tell the client where writes go.
		writeJSON(w, http.StatusMisdirectedRequest, map[string]any{"error": err.Error(), "leader": n.Peers[n.Leader]})
		return
	case err != nil:
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, kvResp{Key: req.Key, Value: e.Value, Version: e.Version, Node: n.ID, Acks: acks})
}

func (n *Node) handleGet(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	if key == "" {
		writeErr(w, http.StatusBadRequest, "key must not be empty")
		return
	}
	res, err := n.Read(r.Context(), key)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("X-Replicas-Read", strconv.Itoa(res.Replicas))
	w.Header().Set("X-Replicas-Diverged", strconv.FormatBool(res.Diverged))
	if !res.Found {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "key not found", "key": key, "node": n.ID, "replicas": res.Replicas, "diverged": res.Diverged})
		return
	}
	writeJSON(w, http.StatusOK, kvResp{Key: key, Value: res.Entry.Value, Version: res.Entry.Version, Node: n.ID, Replicas: res.Replicas, Diverged: res.Diverged})
}

func (n *Node) handleLocalRead(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	e, ok := n.LocalRead(key)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "key not found", "key": key, "node": n.ID})
		return
	}
	writeJSON(w, http.StatusOK, kvResp{Key: key, Value: e.Value, Version: e.Version, Node: n.ID})
}

func (n *Node) handleReplicate(w http.ResponseWriter, r *http.Request) {
	var req replicateReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Key == "" {
		writeErr(w, http.StatusBadRequest, "bad replicate request")
		return
	}
	applied, err := n.ApplyReplica(req.Key, req.Entry, req.Epoch)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error()) // 409: the coordinator counts it as a failed replica
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"applied": applied})
}

func (n *Node) handleReplicaRead(w http.ResponseWriter, r *http.Request) {
	e, ok := n.ReplicaRead(r.URL.Query().Get("key"))
	writeJSON(w, http.StatusOK, replicaReadResp{Found: ok, Entry: e})
}

func (n *Node) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"config": n.Config(), "role": n.Role, "node": n.ID, "leader": n.Leader, "peers": n.Peers})
}

func (n *Node) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	var c Config
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		writeErr(w, http.StatusBadRequest, "body must be JSON {\"r\":..,\"w\":..}")
		return
	}
	if err := n.SetConfig(c, r.URL.Query().Get("local") == "1"); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": n.Config()})
}

func (n *Node) handleReset(w http.ResponseWriter, r *http.Request) {
	epoch, _ := strconv.ParseUint(r.URL.Query().Get("epoch"), 10, 64)
	if err := n.Reset(r.URL.Query().Get("local") == "1", epoch); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reset": true, "epoch": n.store.Epoch()})
}

func (n *Node) handleStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"node": n.ID, "role": n.Role, "config": n.Config(), "keys": n.store.Len(),
		"writes_coordinated": n.writes.Load(), "reads_coordinated": n.reads.Load(),
		"replication_failures": n.replFail.Load(), "reads_diverged": n.diverged.Load(),
		"out_of_order_replicas_ignored": n.staleRepl.Load(),
		"sleep_overruns_100ms":          n.sleepOverrun.Load(), "replica_fetches_over_250ms": n.slowFetch.Load(),
		"replicas_fenced_old_epoch": n.fenced.Load(), "epoch": n.store.Epoch(),
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
