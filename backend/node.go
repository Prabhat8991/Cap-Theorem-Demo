package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/lib/pq"
)

type Node struct {
	Name        string
	Port        string
	Peers       []string
	Mode        string
	Partitioned bool

	mu           sync.RWMutex
	Store        map[string]string
	BlockedPeers map[string]bool
	DB           *sql.DB
}

type WriteRequest struct {
	Key   string `json:"key" binding:"required"`
	Value string `json:"value" binding:"required"`
}

type PartitionRequest struct {
	Enabled     bool     `json:"enabled"`
	BlockedPeer []string `json:"blocked_peers"`
}

type Event struct {
	ID        int64     `json:"id"`
	Node      string    `json:"node"`
	Type      string    `json:"type"`
	Key       string    `json:"key,omitempty"`
	Value     string    `json:"value,omitempty"`
	Details   string    `json:"details,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

var node Node

func main() {
	node = Node{
		Name:         envOrDefault("NODE_NAME", "node-1"),
		Port:         envOrDefault("PORT", "8080"),
		Mode:         envOrDefault("MODE", "AP"),
		Store:        map[string]string{},
		BlockedPeers: map[string]bool{},
	}

	node.Peers = parsePeers(envOrDefault("PEERS", "http://localhost:8081,http://localhost:8082,http://localhost:8083"))

	if dbURL := os.Getenv("DATABASE_URL"); dbURL != "" {
		db, err := sql.Open("postgres", dbURL)
		if err != nil {
			log.Printf("database init failed: %v", err)
		} else {
			if err := db.Ping(); err != nil {
				log.Printf("database ping failed: %v", err)
			} else {
				node.DB = db
				if err := initSchema(db); err != nil {
					log.Printf("database schema init failed: %v", err)
				}
			}
		}
	}

	r := gin.Default()
	r.Use(cors())

	r.POST("/write", writeHandler)
	r.POST("/replicate", replicateHandler)
	r.GET("/read", readHandler)
	r.GET("/status", statusHandler)
	r.GET("/events", eventsHandler)

	r.POST("/partition", partitionHandler)
	r.POST("/heal", healHandler)
	r.POST("/mode/:mode", modeHandler)

	log.Printf("%s running on %s (mode=%s, peers=%v)", node.Name, node.Port, node.Mode, node.Peers)
	if err := r.Run(":" + node.Port); err != nil {
		log.Fatal(err)
	}
}

func parsePeers(value string) []string {
	chunks := strings.Split(value, ",")
	result := make([]string, 0, len(chunks))
	for _, c := range chunks {
		peer := strings.TrimSpace(c)
		if peer == "" {
			continue
		}
		result = append(result, strings.TrimRight(peer, "/"))
	}
	return result
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func writeHandler(c *gin.Context) {
	var req WriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	node.mu.Lock()
	partitioned := node.Partitioned
	mode := node.Mode
	if partitioned && mode == "CP" {
		node.mu.Unlock()
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "cluster partitioned in CP mode: write rejected"})
		return
	}
	node.Store[req.Key] = req.Value
	snapshot := cloneMap(node.Store)
	node.mu.Unlock()

	persistKV(req.Key, req.Value)
	logEvent("write", req.Key, req.Value, "client write accepted")

	go replicate(req)

	c.JSON(http.StatusOK, gin.H{"node": node.Name, "store": snapshot})
}

func replicate(req WriteRequest) {
	node.mu.RLock()
	if node.Partitioned {
		node.mu.RUnlock()
		return
	}
	peers := append([]string(nil), node.Peers...)
	blocked := cloneBoolMap(node.BlockedPeers)
	port := node.Port
	node.mu.RUnlock()

	body, _ := json.Marshal(req)
	client := &http.Client{Timeout: 2 * time.Second}

	for _, peer := range peers {
		if peer == "http://localhost:"+port {
			continue
		}
		if blocked[peer] {
			continue
		}
		_, err := client.Post(peer+"/replicate", "application/json", bytes.NewBuffer(body))
		if err != nil {
			logEvent("replication_error", req.Key, req.Value, fmt.Sprintf("peer=%s err=%v", peer, err))
		}
	}
}

func replicateHandler(c *gin.Context) {
	var req WriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	node.mu.Lock()
	node.Store[req.Key] = req.Value
	node.mu.Unlock()

	persistKV(req.Key, req.Value)
	logEvent("replicated_write", req.Key, req.Value, "received from peer")
	c.JSON(http.StatusOK, gin.H{"status": "replicated"})
}

func readHandler(c *gin.Context) {
	node.mu.RLock()
	store := cloneMap(node.Store)
	node.mu.RUnlock()
	c.JSON(http.StatusOK, gin.H{"node": node.Name, "store": store})
}

func statusHandler(c *gin.Context) {
	node.mu.RLock()
	store := cloneMap(node.Store)
	blocked := boolMapKeys(node.BlockedPeers)
	resp := gin.H{
		"node":          node.Name,
		"mode":          node.Mode,
		"partitioned":   node.Partitioned,
		"blocked_peers": blocked,
		"store":         store,
		"peers":         node.Peers,
	}
	node.mu.RUnlock()
	c.JSON(http.StatusOK, resp)
}

func eventsHandler(c *gin.Context) {
	if node.DB == nil {
		c.JSON(http.StatusOK, gin.H{"events": []Event{}})
		return
	}

	rows, err := node.DB.Query(`
		SELECT id, node_name, event_type, key, value, details, created_at
		FROM cap_events
		ORDER BY id DESC
		LIMIT 50
	`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()

	events := make([]Event, 0, 50)
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Node, &e.Type, &e.Key, &e.Value, &e.Details, &e.CreatedAt); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		events = append(events, e)
	}
	c.JSON(http.StatusOK, gin.H{"events": events})
}

func partitionHandler(c *gin.Context) {
	var req PartitionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	node.mu.Lock()
	node.Partitioned = req.Enabled
	node.BlockedPeers = map[string]bool{}
	for _, p := range req.BlockedPeer {
		node.BlockedPeers[strings.TrimRight(strings.TrimSpace(p), "/")] = true
	}
	blocked := boolMapKeys(node.BlockedPeers)
	node.mu.Unlock()

	logEvent("partition", "", "", fmt.Sprintf("enabled=%t blocked=%v", req.Enabled, blocked))
	c.JSON(http.StatusOK, gin.H{"node": node.Name, "partitioned": req.Enabled, "blocked_peers": blocked})
}

func healHandler(c *gin.Context) {
	node.mu.Lock()
	node.Partitioned = false
	node.BlockedPeers = map[string]bool{}
	snapshot := cloneMap(node.Store)
	node.mu.Unlock()

	go func(s map[string]string) {
		for k, v := range s {
			replicate(WriteRequest{Key: k, Value: v})
		}
	}(snapshot)

	logEvent("heal", "", "", "node healed and anti-entropy triggered")
	c.JSON(http.StatusOK, gin.H{"node": node.Name, "status": "healed"})
}

func modeHandler(c *gin.Context) {
	mode := strings.ToUpper(c.Param("mode"))
	if mode != "AP" && mode != "CP" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "mode must be AP or CP"})
		return
	}

	node.mu.Lock()
	node.Mode = mode
	node.mu.Unlock()

	logEvent("mode", "", "", "switched to "+mode)
	c.JSON(http.StatusOK, gin.H{"node": node.Name, "mode": mode})
}

func cloneMap(src map[string]string) map[string]string {
	cp := make(map[string]string, len(src))
	for k, v := range src {
		cp[k] = v
	}
	return cp
}

func cloneBoolMap(src map[string]bool) map[string]bool {
	cp := make(map[string]bool, len(src))
	for k, v := range src {
		cp[k] = v
	}
	return cp
}

func boolMapKeys(src map[string]bool) []string {
	keys := make([]string, 0, len(src))
	for k, v := range src {
		if v {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

func cors() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func initSchema(db *sql.DB) error {
	query := `
	CREATE TABLE IF NOT EXISTS cap_events (
		id BIGSERIAL PRIMARY KEY,
		node_name TEXT NOT NULL,
		event_type TEXT NOT NULL,
		key TEXT,
		value TEXT,
		details TEXT,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now()
	);

	CREATE TABLE IF NOT EXISTS cap_kv (
		node_name TEXT NOT NULL,
		key TEXT NOT NULL,
		value TEXT NOT NULL,
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		PRIMARY KEY (node_name, key)
	);
	`
	_, err := db.Exec(query)
	return err
}

func persistKV(key, value string) {
	if node.DB == nil {
		return
	}
	_, err := node.DB.Exec(`
		INSERT INTO cap_kv(node_name, key, value, updated_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (node_name, key)
		DO UPDATE SET value = EXCLUDED.value, updated_at = now()
	`, node.Name, key, value)
	if err != nil {
		log.Printf("persist kv failed: %v", err)
	}
}

func logEvent(eventType, key, value, details string) {
	if node.DB == nil {
		return
	}
	_, err := node.DB.Exec(`
		INSERT INTO cap_events(node_name, event_type, key, value, details)
		VALUES ($1, $2, $3, $4, $5)
	`, node.Name, eventType, key, value, details)
	if err != nil {
		log.Printf("log event failed: %v", err)
	}
}
