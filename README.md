# sift

A RAG (Retrieval-Augmented Generation) server written in Go, providing model management, datasets, document ingestion, vector retrieval, question answering and generation.

## Usage

```bash
cp config.example.yaml config.yaml   # then fill in real values
./bin/sift -config config.yaml       # open http://localhost:8081
```

On first load the web UI asks for the API token configured as `api.token`
(leave empty if auth is disabled).

## Configuration

The server reads its settings from a YAML file (default `config.yaml`, see
`config.example.yaml` for a fully commented template). Omitted keys fall
back to the defaults shown below.

```yaml
server:
  port: 8081               # HTTP listen port
  mode: release            # debug | release
  read_timeout: 120s       # request read timeout
  write_timeout: 300s      # response write timeout (LLM calls can be slow)
  idle_timeout: 300s

api:
  token: ""                # Bearer token for /api/v1/*; empty disables auth

store:
  driver: sqlite           # sqlite | mysql
  sqlite:
    file: data/sift.db     # sqlite file path
  # mysql:
  #   dsn: sift:sift@tcp(127.0.0.1:3306)/sift?parseTime=true

object:
  driver: local            # local | s3 (S3-compatible: MinIO, AWS S3, ...)
  local:
    dir: data/objects      # raw-file storage root
  # s3:
  #   endpoint: localhost:9000
  #   bucket: sift
  #   access_key: ""
  #   secret_key: ""
  #   use_ssl: false
  #   region: us-east-1
  #   path_style: true     # required for most MinIO setups

vector:
  driver: qdrant
  qdrant:
    endpoint: 127.0.0.1:6334   # gRPC address (6333 is the HTTP port)
    # api_key: ""
    collection: sift_chunks    # created with cosine distance if missing
    dimension: 256             # vector size used when creating a missing collection
    # pool_size: 1             # raise for high-concurrency search
  max_top_k: 50                # retrieval cap
  search_multiplier: 4         # fetch topK*multiplier candidates before filtering

pipeline:
  queue_size: 1000          # document ingest queue capacity
  num_workers: 4            # parallel ingest workers

embedding:
  batch_size: 10            # embedding batch size

llm:
  timeout: 120s             # per LLM call timeout
  max_retries: 2

qa:
  # Prompt overrides for the QA pipeline. Empty (or omitted) values fall
  # back to the built-in defaults in the code.
  # system_prompt: "..."   # answer-generation system prompt
  # rewrite_prompt: "..."  # multi-turn query-rewrite system prompt

log:
  level: info               # debug | info | warn | error
```