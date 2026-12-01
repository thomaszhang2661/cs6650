// Command kvstore is one node of a replicated in-memory key-value store.
//
// The same binary runs a leader-follower cluster or a leaderless cluster:
//
//	MODE      leader-follower | leaderless
//	NODE_ID   this node's index in PEERS
//	PEERS     comma-separated base URLs of all N nodes, e.g. http://10.0.1.10:8080,...
//	LEADER_ID leader-follower only: index of the leader in PEERS (default 0)
//	R, W      initial read and write quorum sizes (default 1 and N); change later with PUT /config
//	PORT      listen port (default 8080)
//	AFTER_SEND_MS, REPLICA_APPLY_MS, REPLICA_READ_MS  override the simulated delays (200/100/50)
package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	n, err := nodeFromEnv(log)
	if err != nil {
		log.Error("bad configuration", "err", err)
		os.Exit(2)
	}
	addr := ":" + envOr("PORT", "8080")
	log.Info("starting", "addr", addr, "node", n.ID, "role", n.Role, "config", n.Config(), "peers", n.Peers)
	srv := &http.Server{Addr: addr, Handler: n.Routes(), ReadHeaderTimeout: 5 * time.Second}
	if err := srv.ListenAndServe(); err != nil {
		log.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func nodeFromEnv(log *slog.Logger) (*Node, error) {
	peers := strings.Split(os.Getenv("PEERS"), ",")
	for i := range peers {
		peers[i] = strings.TrimRight(strings.TrimSpace(peers[i]), "/")
	}
	if len(peers) == 0 || peers[0] == "" {
		return nil, fmt.Errorf("PEERS is required")
	}
	id, err := envInt("NODE_ID", -1)
	if err != nil {
		return nil, err
	}
	leader, err := envInt("LEADER_ID", 0)
	if err != nil {
		return nil, err
	}
	var role Role
	switch mode := envOr("MODE", "leader-follower"); mode {
	case "leader-follower":
		role = RoleFollower
		if id == leader {
			role = RoleLeader
		}
	case "leaderless":
		role = RoleLeaderless
	default:
		return nil, fmt.Errorf("MODE must be leader-follower or leaderless, got %q", mode)
	}
	r, err := envInt("R", 1)
	if err != nil {
		return nil, err
	}
	w, err := envInt("W", len(peers))
	if err != nil {
		return nil, err
	}
	d := DefaultDelays
	for _, o := range []struct {
		env string
		dst *time.Duration
	}{{"AFTER_SEND_MS", &d.AfterSend}, {"REPLICA_APPLY_MS", &d.ReplicaApply}, {"REPLICA_READ_MS", &d.ReplicaRead}} {
		if v := os.Getenv(o.env); v != "" {
			ms, err := strconv.Atoi(v)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", o.env, err)
			}
			*o.dst = time.Duration(ms) * time.Millisecond
		}
	}
	return NewNode(id, role, peers, leader, Config{R: r, W: w}, d, log)
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) (int, error) {
	v := os.Getenv(k)
	if v == "" {
		return def, nil
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", k, err)
	}
	return i, nil
}
