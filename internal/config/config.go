// Package config loads sift server configuration.
//
// The loader implements a small YAML-subset parser (nested maps of scalars,
// comments, quoted strings) so the server has zero external dependencies.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the root configuration structure.
type Config struct {
	Server    ServerConfig
	API       APIConfig
	Store     StoreConfig
	Object    ObjectConfig
	Pipeline  PipelineConfig
	Embedding EmbeddingConfig
	Vector    VectorConfig
	LLM       LLMConfig
	QA        QAConfig
	Log       LogConfig
}

// StoreConfig metadata store settings. Each driver has its own sub-object;
// only the one selected by Driver is used.
type StoreConfig struct {
	Driver string            // sqlite | mysql
	SQLite SQLiteStoreConfig // driver: sqlite
	MySQL  MySQLStoreConfig  // driver: mysql
}

// SQLiteStoreConfig file-based SQLite settings.
type SQLiteStoreConfig struct {
	File string // sqlite file path (relative to the working directory)
}

// MySQLStoreConfig MySQL settings.
type MySQLStoreConfig struct {
	DSN string // go-sql-driver DSN, e.g. user:pass@tcp(127.0.0.1:3306)/sift?parseTime=true
}

// ServerConfig HTTP server settings.
type ServerConfig struct {
	Port         int
	Mode         string
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	IdleTimeout  time.Duration
}

// APIConfig authentication settings.
type APIConfig struct {
	Token string
}

// ObjectConfig raw-file object storage settings. Each driver has its own
// sub-object; only the one selected by Driver is used.
type ObjectConfig struct {
	Driver string            // local | s3
	Local  LocalObjectConfig // driver: local
	S3     S3ObjectConfig    // driver: s3
}

// LocalObjectConfig filesystem-backed object storage.
type LocalObjectConfig struct {
	Dir string // store root directory
}

// S3ObjectConfig S3-compatible object storage (MinIO, AWS S3, ...).
type S3ObjectConfig struct {
	Endpoint  string // host:port (e.g. localhost:9000)
	Bucket    string
	AccessKey string
	SecretKey string
	UseSSL    bool
	Region    string
	PathStyle bool
}

// PipelineConfig document ingest pipeline settings.
type PipelineConfig struct {
	QueueSize  int
	NumWorkers int
}

// EmbeddingConfig embedding settings.
type EmbeddingConfig struct {
	BatchSize int
}

// VectorConfig vector database settings. Each driver has its own
// sub-object; only the one selected by Driver is used.
type VectorConfig struct {
	Driver           string             // qdrant (more can be added)
	Qdrant           QdrantVectorConfig // driver: qdrant
	MaxTopK          int                // retrieval tuning (driver-independent)
	SearchMultiplier int
}

// QdrantVectorConfig Qdrant connection settings.
type QdrantVectorConfig struct {
	Endpoint   string // gRPC address, host:port
	APIKey     string
	Collection string
	Dimension  int // vector size used when creating a missing collection (default 256)
	PoolSize   int // gRPC connection pool size (default 1)
}

// LLMConfig LLM provider settings.
type LLMConfig struct {
	Timeout    time.Duration
	MaxRetries int
}

// LogConfig logging settings.
type LogConfig struct {
	Level string
}

// QAConfig question-answering prompt overrides. Empty values fall back to
// the built-in defaults in the service layer.
type QAConfig struct {
	SystemPrompt  string // system prompt for the answer-generation call
	RewritePrompt string // system prompt for multi-turn query rewriting
}

// Load reads and parses the configuration file at path.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	m, err := parseYAML(string(raw))
	if err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	cfg := Default()
	applyServer(cfg, section(m, "server"))
	applyAPI(cfg, section(m, "api"))

	applyStore(cfg, section(m, "store"))
	applyObject(cfg, section(m, "object"))
	applyPipeline(cfg, section(m, "pipeline"))
	applyEmbedding(cfg, section(m, "embedding"))
	applyVector(cfg, section(m, "vector"))
	applyLLM(cfg, section(m, "llm"))
	applyQA(cfg, section(m, "qa"))
	applyLog(cfg, section(m, "log"))
	return cfg, nil
}

// Default returns a configuration with sane defaults applied.
func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Port: 8081, Mode: "release",
			ReadTimeout: 120 * time.Second, WriteTimeout: 300 * time.Second,
			IdleTimeout: 300 * time.Second,
		},
		API: APIConfig{Token: ""},

		Store: StoreConfig{
			Driver: "sqlite",
			SQLite: SQLiteStoreConfig{File: "data/sift.db"},
		},
		Object: ObjectConfig{
			Driver: "local",
			Local:  LocalObjectConfig{Dir: "data/objects"},
		},
		Pipeline:  PipelineConfig{QueueSize: 1000, NumWorkers: 4},
		Embedding: EmbeddingConfig{BatchSize: 10},
		Vector: VectorConfig{
			Driver: "qdrant",
			Qdrant: QdrantVectorConfig{
				Endpoint: "127.0.0.1:6334", Collection: "sift_chunks", Dimension: 256,
			},
			MaxTopK: 50, SearchMultiplier: 4,
		},
		LLM: LLMConfig{Timeout: 120 * time.Second, MaxRetries: 2},
		QA:  QAConfig{}, // empty prompts → built-in defaults in the service layer
		Log: LogConfig{Level: "info"},
	}
}

func section(m map[string]any, name string) map[string]any {
	if s, ok := m[name].(map[string]any); ok {
		return s
	}
	return nil
}

func applyServer(c *Config, s map[string]any) {
	if s == nil {
		return
	}
	c.Server.Port = getInt(s, "port", c.Server.Port)
	c.Server.Mode = getString(s, "mode", c.Server.Mode)
	c.Server.ReadTimeout = getDuration(s, "read_timeout", c.Server.ReadTimeout)
	c.Server.WriteTimeout = getDuration(s, "write_timeout", c.Server.WriteTimeout)
	c.Server.IdleTimeout = getDuration(s, "idle_timeout", c.Server.IdleTimeout)
}

func applyAPI(c *Config, s map[string]any) {
	if s == nil {
		return
	}
	c.API.Token = getString(s, "token", c.API.Token)
}

func applyStore(c *Config, s map[string]any) {
	if s == nil {
		return
	}
	c.Store.Driver = getString(s, "driver", c.Store.Driver)
	if q := section(s, "sqlite"); q != nil {
		c.Store.SQLite.File = getString(q, "file", c.Store.SQLite.File)
	}
	if m := section(s, "mysql"); m != nil {
		c.Store.MySQL.DSN = getString(m, "dsn", c.Store.MySQL.DSN)
	}
}

func applyObject(c *Config, s map[string]any) {
	if s == nil {
		return
	}
	c.Object.Driver = getString(s, "driver", c.Object.Driver)
	if l := section(s, "local"); l != nil {
		c.Object.Local.Dir = getString(l, "dir", c.Object.Local.Dir)
	}
	if o := section(s, "s3"); o != nil {
		c.Object.S3.Endpoint = getString(o, "endpoint", c.Object.S3.Endpoint)
		c.Object.S3.Bucket = getString(o, "bucket", c.Object.S3.Bucket)
		c.Object.S3.AccessKey = getString(o, "access_key", c.Object.S3.AccessKey)
		c.Object.S3.SecretKey = getString(o, "secret_key", c.Object.S3.SecretKey)
		c.Object.S3.UseSSL = getBool(o, "use_ssl", c.Object.S3.UseSSL)
		c.Object.S3.Region = getString(o, "region", c.Object.S3.Region)
		c.Object.S3.PathStyle = getBool(o, "path_style", c.Object.S3.PathStyle)
	}
}

func getBool(m map[string]any, key string, def bool) bool {
	if v, ok := m[key]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return def
}

func applyPipeline(c *Config, s map[string]any) {
	if s == nil {
		return
	}
	c.Pipeline.QueueSize = getInt(s, "queue_size", c.Pipeline.QueueSize)
	c.Pipeline.NumWorkers = getInt(s, "num_workers", c.Pipeline.NumWorkers)
}

func applyEmbedding(c *Config, s map[string]any) {
	if s == nil {
		return
	}
	c.Embedding.BatchSize = getInt(s, "batch_size", c.Embedding.BatchSize)
}

func applyVector(c *Config, s map[string]any) {
	if s == nil {
		return
	}
	c.Vector.Driver = getString(s, "driver", c.Vector.Driver)
	if q := section(s, "qdrant"); q != nil {
		c.Vector.Qdrant.Endpoint = getString(q, "endpoint", c.Vector.Qdrant.Endpoint)
		c.Vector.Qdrant.APIKey = getString(q, "api_key", c.Vector.Qdrant.APIKey)
		c.Vector.Qdrant.Collection = getString(q, "collection", c.Vector.Qdrant.Collection)
		c.Vector.Qdrant.Dimension = getInt(q, "dimension", c.Vector.Qdrant.Dimension)
		c.Vector.Qdrant.PoolSize = getInt(q, "pool_size", c.Vector.Qdrant.PoolSize)
	}
	c.Vector.MaxTopK = getInt(s, "max_top_k", c.Vector.MaxTopK)
	c.Vector.SearchMultiplier = getInt(s, "search_multiplier", c.Vector.SearchMultiplier)
}

func applyLLM(c *Config, s map[string]any) {
	if s == nil {
		return
	}
	c.LLM.Timeout = getDuration(s, "timeout", c.LLM.Timeout)
	c.LLM.MaxRetries = getInt(s, "max_retries", c.LLM.MaxRetries)
}

func applyQA(c *Config, s map[string]any) {
	if s == nil {
		return
	}
	c.QA.SystemPrompt = getString(s, "system_prompt", c.QA.SystemPrompt)
	c.QA.RewritePrompt = getString(s, "rewrite_prompt", c.QA.RewritePrompt)
}

func applyLog(c *Config, s map[string]any) {
	if s == nil {
		return
	}
	c.Log.Level = getString(s, "level", c.Log.Level)
}

// scalar getters with defaults ------------------------------------------------

func getString(m map[string]any, key, def string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return def
}

func getInt(m map[string]any, key string, def int) int {
	if v, ok := m[key]; ok {
		switch n := v.(type) {
		case int:
			return n
		case string:
			if i, err := strconv.Atoi(n); err == nil {
				return i
			}
		}
	}
	return def
}

func getDuration(m map[string]any, key string, def time.Duration) time.Duration {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			if d, err := time.ParseDuration(s); err == nil {
				return d
			}
		}
	}
	return def
}

// parseYAML parses a YAML subset: nested mappings by indentation, scalar
// values (string/int/float/bool), comments and quoted strings.
func parseYAML(src string) (map[string]any, error) {
	lines := strings.Split(src, "\n")
	type frame struct {
		indent int
		m      map[string]any
	}
	root := map[string]any{}
	stack := []frame{{indent: -1, m: root}}

	for ln := 0; ln < len(lines); ln++ {
		line := stripComment(lines[ln])
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		content := strings.TrimLeft(line, " ")

		for len(stack) > 1 && indent <= stack[len(stack)-1].indent {
			stack = stack[:len(stack)-1]
		}
		cur := stack[len(stack)-1]

		key, value, found := strings.Cut(content, ":")
		if !found {
			return nil, fmt.Errorf("line %d: expected 'key: value'", ln+1)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)

		if value == "" {
			child := map[string]any{}
			cur.m[key] = child
			stack = append(stack, frame{indent: indent, m: child})
			continue
		}
		cur.m[key] = parseScalar(value)
	}
	return root, nil
}

// stripComment removes trailing comments outside of quoted strings.
func stripComment(line string) string {
	inQuote := false
	var q byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case inQuote && c == q:
			inQuote = false
		case !inQuote && (c == '\'' || c == '"'):
			inQuote, q = true, c
		case !inQuote && c == '#':
			return strings.TrimRight(line[:i], " ")
		}
	}
	return line
}

func parseScalar(s string) any {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	switch strings.ToLower(s) {
	case "true", "yes":
		return true
	case "false", "no":
		return false
	}
	if i, err := strconv.Atoi(s); err == nil {
		return i
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	return s
}
