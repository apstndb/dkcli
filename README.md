# dkcli

CLI client for the [Google Developer Knowledge API](https://developers.google.com/knowledge/api).

## Install

```
go install github.com/apstndb/dkcli@latest
```

## Authentication

By default, Developer Knowledge API commands use `DEVELOPERKNOWLEDGE_API_KEY` or
`GOOGLE_API_KEY` when set, and otherwise fall back to Application Default
Credentials (ADC).

For `search`, `get`, and `batch-get`, you can pass `--no-auth` to use [unauthenticated access](https://developers.google.com/knowledge/api#unauthenticated-access). `--no-auth` explicitly bypasses both API key and ADC authentication even when credentials are configured, and `dkcli` never falls back to unauthenticated requests automatically. Example: `dkcli get --no-auth https://developers.google.com/knowledge/release-notes`.

Other commands keep their credential requirements: `answer-query` requires project credentials, and `create-api-key` remains ADC-only.

Set up ADC:

```
gcloud auth application-default login
```

When using local ADC, the Developer Knowledge API also requires a quota project. dkcli reads that from `GOOGLE_CLOUD_QUOTA_PROJECT` or `quota_project_id` in the ADC file. The standard way to set that up is `gcloud auth application-default set-quota-project <project-id>`.

To use an API key, set one of the following environment variables:

```
export DEVELOPERKNOWLEDGE_API_KEY=<your-key>
# or
export GOOGLE_API_KEY=<your-key>
```

## Usage

### Search documents

```
dkcli search "how to create a Cloud Storage bucket"

# Auto-paging fetches subsequent pages automatically (default max: 5 pages)
dkcli search -a "Cloud Storage"

# Restrict results to a specific corpus source
dkcli search --filter 'data_source = "docs.cloud.google.com"' "BigQuery"

# Fetch more pages
dkcli search -a --max-pages 20 "Cloud Storage"
```

Search returns chunks, so several hits can come from the same document.
Both `search` and `answer-query` send `--filter` verbatim. Quote `uri`
wildcards (`=` or `!=`) so the shell does not expand `*`:

```bash
dkcli search --filter 'uri = "https://docs.cloud.google.com/bigquery/*"' --page-size 3 -f json 'partitioned tables'
```

Search queries and filters are each limited to 500 characters.

### Get a document

```
dkcli get docs.cloud.google.com/storage/docs/creating-buckets
# Full URL also works
dkcli get https://docs.cloud.google.com/storage/docs/creating-buckets
```

For search results, pass the exact `documents/...` name from `parent` to
`get` or `batch-get`, including any trailing slash. For example,
`dkcli get documents/pay.google.com/about/pay-online/` uses a single-name
`batchGet` directly. Pasted URLs and shorthand paths still lose trailing
slashes during normalization. A 404 does not trigger a fallback.

If you already know the document URL, skip `search` and go straight to `get` or `batch-get`.
Invalid URL-like document names are rejected locally before authentication or an API request.

To inspect metadata without downloading content, request the basic view. It
reports `content_length_bytes` and `update_time`, so size and freshness checks
transfer a fraction of the full document:

```
dkcli get --view basic -f yaml docs.cloud.google.com/storage/docs/creating-buckets
dkcli get --view basic --size-only docs.cloud.google.com/storage/docs/creating-buckets
```

### Get multiple documents

The live API accepts up to 20 document names per batch request. `batch-get`
automatically chunks larger input lists into multiple requests.

```
dkcli batch-get docs.cloud.google.com/path/to/doc1 docs.cloud.google.com/path/to/doc2

# Write each document as a separate file
dkcli batch-get --outdir out docs.cloud.google.com/path/to/doc1 docs.cloud.google.com/path/to/doc2

# With YAML frontmatter
dkcli batch-get --outdir out --frontmatter docs.cloud.google.com/path/to/doc1 docs.cloud.google.com/path/to/doc2

```

### Create an API key

Creates an API key restricted to the Developer Knowledge API.

```
dkcli create-api-key --project my-gcp-project
# or
export GOOGLE_CLOUD_PROJECT=my-gcp-project
dkcli create-api-key
```

### Answer a grounded query

Uses the GA `v1:answerQuery` endpoint. It works with an API key, or with ADC if
a quota project is available. The query can contain up to 2,000 Unicode
characters (not bytes). The filter has a separate 500-character limit.

```
dkcli answer-query "How do I create a Cloud Storage bucket?"

# Optional AIP-160 filter. The string is sent verbatim. Field names in the
# filter use snake_case, not the camelCase JSON names.
dkcli answer-query --filter 'data_source = "docs.cloud.google.com"' "How do I create a Cloud Storage bucket?"
```

The text output prints the generated answer followed by source references when
the API returns them. Structured formats include the full `answer` payload,
including citation spans, referenced document chunks, and `relevanceScore`
when the API provides it.

For full-document verification, prefer the `search` + `get` workflow.

## Global flags

| Flag | Short | Description |
|------|-------|-------------|
| `--format` | `-f` | Output format: `text` (default), `json`, `jsonl`, `yaml`, `txtar` |
| `--output` | `-o` | Write output to file instead of stdout |
| `--verbose` | `-v` | Dump response headers to stderr |

## Command-specific flags

`search`, `get`, and `batch-get` also accept `--no-auth` to bypass API keys and ADC.

### `search`

| Flag | Description |
|------|-------------|
| `--page-size` | Max results to return (max: 100, default is set by the API) |
| `--page-token` | Pagination token from previous response |
| `--auto-paging`, `-a` | Automatically fetch subsequent pages |
| `--max-pages` | Max pages to fetch with `--auto-paging` (default: 5, 0 for unlimited) |
| `--filter` | AIP-160 filter on document metadata, sent verbatim |

### `get`

| Flag | Description |
|------|-------------|
| `--frontmatter` | Prepend YAML frontmatter to content (`--format=text` only; incompatible with `--size-only`) |
| `--size-only` | Print document size only, suppress content |
| `--view` | Document view: `basic` (metadata only, no content), `full`, or `content` (default is set by the API) |

### `batch-get`

| Flag | Description |
|------|-------------|
| `--outdir` | Write each document to a separate file under this directory |
| `--frontmatter` | Prepend YAML frontmatter to content (`--format=text` only; incompatible with `--size-only`) |
| `--size-only` | Print document sizes only, suppress content |
| `--view` | Document view: `basic` (metadata only, no content), `full`, or `content` (default is set by the API) |

### `answer-query`

| Flag | Description |
|------|-------------|
| `--filter` | AIP-160 filter on document metadata, sent verbatim. Examples use `data_source`, `content_length_bytes`, `update_time`, and `uri`. |

### `create-api-key`

| Flag | Short | Description |
|------|-------|-------------|
| `--project` | `-p` | GCP project ID (env: `GOOGLE_CLOUD_PROJECT`) |
| `--display-name` | `-d` | Display name for the key (default: `dkcli`) |
| `--key-only` |  | Print only the API key string (for use in scripts) |

## Rate limiting

### Project credentials

By [default](https://developers.google.com/knowledge/quota), `search` and
`answer-query` share 100 requests per minute per project. Answer generation
also has limits of 10 requests per minute and 50 per day per project.

dkcli retries HTTP 429 up to twice unless the server asks it to wait longer than one minute. It does not switch commands automatically.
If `answer-query` still fails and search quota may remain, try one `search`
with the same filter and a query of at most 500 characters. If that also
returns 429, stop. Otherwise verify the results with `get` or `batch-get`.

### Unauthenticated access

Unauthenticated calls share rolling per-IPv4 address or IPv6 `/64` prefix limits with MCP ([unauthenticated limits](https://developers.google.com/knowledge/quota#unauthenticated-limits)):

- **Search**: `10` requests/min and `100`/day.
- **Document retrieval (`get`, `batch-get`)**: `60` document tokens/min and `1,000`/day, consuming `1` token per requested document name (including duplicates), with a maximum of `20` names per batch. If remaining tokens are insufficient for the requested batch, the entire batch is rejected.

Local per-process pacing accounts for retries within the current process but cannot observe shared remaining quota consumed by other processes or MCP clients. Respect `RetryInfo.retryDelay` on rate-limit responses and avoid retry loops. Existing project-authenticated quotas are unchanged.
