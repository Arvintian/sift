package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDefault(t *testing.T) {
	cfg := Default()
	if cfg.Server.Port != 8081 || cfg.Server.Mode != "release" {
		t.Errorf("unexpected server defaults: %+v", cfg.Server)
	}
	if cfg.Store.Driver != "sqlite" || cfg.Store.SQLite.File != "data/sift.db" {
		t.Errorf("unexpected store defaults: %+v", cfg.Store)
	}
	if cfg.Object.Driver != "local" || cfg.Object.Local.Dir != "data/objects" {
		t.Errorf("unexpected object defaults: %+v", cfg.Object)
	}
	if cfg.Vector.Driver != "qdrant" || cfg.Vector.Qdrant.Endpoint != "127.0.0.1:6334" {
		t.Errorf("unexpected vector defaults: %+v", cfg.Vector)
	}
	if cfg.Vector.Qdrant.Dimension != 256 || cfg.Vector.MaxTopK != 50 {
		t.Errorf("unexpected numeric defaults: %+v %+v", cfg.Vector.Qdrant, cfg.Vector)
	}
}

func TestLoadFullConfig(t *testing.T) {
	yaml := `
server:
  port: 9090
  mode: debug
  read_timeout: 60s

api:
  token: "sk-test"

store:
  driver: mysql
  sqlite:
    file: custom/sift.db
  mysql:
    dsn: user:pass@tcp(127.0.0.1:3306)/sift?parseTime=true

object:
  driver: s3
  local:
    dir: elsewhere/objects
  s3:
    endpoint: minio:9000
    bucket: docs
    access_key: ak
    secret_key: sk
    use_ssl: true
    region: cn-north-1
    path_style: true

vector:
  driver: qdrant
  qdrant:
    endpoint: qdrant:6334
    api_key: vk
    collection: chunks
    dimension: 1536
  max_top_k: 100
  search_multiplier: 8

pipeline:
  queue_size: 500
  num_workers: 8

qa:
  system_prompt: custom answer prompt
  rewrite_prompt: custom rewrite prompt

log:
  level: warn
`
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Server.Port != 9090 || cfg.Server.Mode != "debug" ||
		cfg.Server.ReadTimeout != 60*time.Second {
		t.Errorf("server: %+v", cfg.Server)
	}
	if cfg.API.Token != "sk-test" {
		t.Errorf("api token: %q", cfg.API.Token)
	}
	// driver sub-objects
	if cfg.Store.Driver != "mysql" || cfg.Store.MySQL.DSN == "" {
		t.Errorf("store mysql: %+v", cfg.Store)
	}
	if cfg.Store.SQLite.File != "custom/sift.db" {
		t.Errorf("store sqlite.file not parsed: %q", cfg.Store.SQLite.File)
	}
	if cfg.Object.Driver != "s3" || cfg.Object.S3.Endpoint != "minio:9000" ||
		!cfg.Object.S3.UseSSL || !cfg.Object.S3.PathStyle || cfg.Object.S3.Bucket != "docs" {
		t.Errorf("object s3: %+v", cfg.Object.S3)
	}
	if cfg.Object.Local.Dir != "elsewhere/objects" {
		t.Errorf("object local.dir not parsed: %q", cfg.Object.Local.Dir)
	}
	if cfg.Vector.Driver != "qdrant" || cfg.Vector.Qdrant.Endpoint != "qdrant:6334" ||
		cfg.Vector.Qdrant.APIKey != "vk" || cfg.Vector.Qdrant.Collection != "chunks" ||
		cfg.Vector.Qdrant.Dimension != 1536 {
		t.Errorf("vector qdrant: %+v", cfg.Vector.Qdrant)
	}
	if cfg.Vector.MaxTopK != 100 || cfg.Vector.SearchMultiplier != 8 {
		t.Errorf("vector tuning: %+v", cfg.Vector)
	}
	if cfg.Pipeline.QueueSize != 500 || cfg.Pipeline.NumWorkers != 8 {
		t.Errorf("pipeline: %+v", cfg.Pipeline)
	}
	if cfg.QA.SystemPrompt != "custom answer prompt" || cfg.QA.RewritePrompt != "custom rewrite prompt" {
		t.Errorf("qa prompts: %+v", cfg.QA)
	}
	if cfg.Log.Level != "warn" {
		t.Errorf("log level: %q", cfg.Log.Level)
	}
}

func TestQAPromptsDefaultToEmpty(t *testing.T) {
	cfg := Default()
	if cfg.QA.SystemPrompt != "" || cfg.QA.RewritePrompt != "" {
		t.Errorf("qa prompts must default to empty (code defaults win): %+v", cfg.QA)
	}
	yaml := "qa:\n  system_prompt: only answer\n"
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.QA.SystemPrompt != "only answer" || cfg.QA.RewritePrompt != "" {
		t.Errorf("partial qa config: %+v", cfg.QA)
	}
}

func TestLoadPartialKeepsDefaults(t *testing.T) {
	yaml := "server:\n  port: 7070\n"
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Port != 7070 {
		t.Errorf("port: %d", cfg.Server.Port)
	}
	// untouched sections keep defaults
	if cfg.Store.Driver != "sqlite" || cfg.Object.Driver != "local" ||
		cfg.Vector.Driver != "qdrant" || cfg.Vector.Qdrant.Dimension != 256 {
		t.Errorf("defaults not preserved: %+v", cfg)
	}
}

func TestParseYAMLScalarAndComments(t *testing.T) {
	src := `
# leading comment
a: 1
b: true
c: "quoted # not a comment"
d: 1.5
nested:
  e: value
`
	m, err := parseYAML(src)
	if err != nil {
		t.Fatal(err)
	}
	if m["a"] != 1 || m["b"] != true || m["d"] != 1.5 {
		t.Errorf("scalars: %v %v %v", m["a"], m["b"], m["d"])
	}
	if m["c"] != "quoted # not a comment" {
		t.Errorf("quoted string: %v", m["c"])
	}
	nested, ok := m["nested"].(map[string]any)
	if !ok || nested["e"] != "value" {
		t.Errorf("nested map: %v", m["nested"])
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.yaml")); err == nil {
		t.Fatal("expected error for missing config file")
	}
}
