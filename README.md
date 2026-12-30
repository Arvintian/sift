# sift

A RAG (Retrieval-Augmented Generation) server written in Go, providing model management, datasets, document ingestion, vector retrieval, question answering and generation.

## Web UI

A Vue 3 + Element Plus single-page app lives in `web/` and is embedded into
the server binary (`go:embed`), so the whole product ships as one executable.

```bash
make build-web   # npm build + embed dist + go build -> bin/sift
./bin/sift -config config.yaml
# open http://localhost:8081
```

Frontend-only development (hot reload, proxies API to a server on :8081):

```bash
make web-dev     # vite dev server on http://localhost:5173
```

On first load the UI asks for the API token configured as `api.token` in
`config.yaml` (leave empty if auth is disabled). Features: dataset and model
management, document upload with ingest-progress polling, retrieval testing,
and streaming Q&A with citations.