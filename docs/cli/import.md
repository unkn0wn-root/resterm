# Import curl and OpenAPI

Convert curl into Resterm request files:

```bash
resterm --from-curl "curl https://example.com -H 'X-Test: 1'" --http-out example.http
resterm --from-curl ./requests.curl --http-out requests.http
cat requests.curl | resterm --from-curl - --http-out requests.http
```

One file or paste can hold several curl commands. Every line that starts with `curl` begins a new one, and each command becomes its own request. `--next` inside a command also starts a new request.

Most curl flags have a direct equivalent:

| curl | Resterm |
| --- | --- |
| `-X`, `-H`, `--url`, `-I` | Method, headers, and URL. |
| `-d`, `--data-raw`, `--data-binary`, `--data-urlencode`, `--json`, `-F`, `--form-string` | Request body. |
| `-G` | Moves the data into the query string and sends a GET. |
| `-T <file>` | Sends the file as the body. The method becomes PUT unless `-X` sets one. |
| `-u user:pass` | `@auth basic`. |
| `-A`, `-e`, `-b` | `User-Agent`, `Referer`, and `Cookie` headers. |
| `--compressed` | An `Accept-Encoding: gzip` header. |
| `-k`, `-x`, `-L`, `-m` | The `http-insecure`, `proxy`, `followredirects`, and `timeout` settings. |
| `--cacert`, `--cert`, `--key` | The `http-root-cas`, `http-client-cert`, and `http-client-key` settings. |

Several data flags are joined with `&`, and a `--json` value is added without a separator. A file, as in `-d @body.json`, cannot be combined with other data. Resterm sends it as it is, while curl removes the line breaks for `-d`. The data is sent as a form (`application/x-www-form-urlencoded`), even when it looks like JSON, and `--json` sets `Content-Type` and `Accept` to `application/json`. A `-H` header with the same name wins.

The importer rejects spaces in URL paths. Encode each space as `%20`, as in `/files/my%20report.pdf`.

A body has to stay the same in a request file. If a line would read as a comment, script or directive there, the import stops and writes nothing. That is a line that starts with `#`, `//`, `--`, `/*` or `>`, also after spaces. In a multipart body only `###` counts. A body of only spaces, or with control characters, is refused too. Save the text in a file next to the request file and use `--data-binary @file`. Lines of only spaces become empty lines, with a warning.

`-A ''` becomes an empty `User-Agent:` header, so the request sends no User-Agent, as curl does. Several `-b` values are joined into one `Cookie` header, as curl does. A `-b` value without `=` names a cookie file, as in curl, and the file is not read.

Other flags, such as `--retry`, `--connect-timeout`, `--max-redirs`, `-v`, `-o`, and `--http2`, are ignored. The generated file starts with a comment that names the Resterm version, then the original command under `Source:`, then a warning for each ignored flag, each cookie file, blank lines that lost their spaces, and shell text that is not part of the request.

Such text is a redirect like `> out.json`, or anything after the command, like `| jq .`, `&& echo done`, or a `# comment`. A command with two URLs is an error, so use one curl command per URL.

Generate a collection from OpenAPI 3.0/3.1/3.2 or Swagger 2.0:

```bash
resterm \
  --from-openapi openapi.yml \
  --http-out openapi.http \
  --openapi-mode both \
  --openapi-resolve-refs \
  --openapi-server-index 1
```

## Explore and selectively import OpenAPI specs

Use `resterm openapi explore` to open a local spec, scan a directory for OpenAPI/Swagger specs, or load a remote HTTP(S) spec. You can filter endpoints, inspect parameters, schemas and responses, and export only what you select. `import` and `list` work without the explorer:

```bash
# Interactively explore a local file, directory, or remote spec URL
resterm openapi explore ./openapi.yml
resterm openapi explore ./specs
resterm openapi explore https://api.example.com/openapi.json --bearer "$API_TOKEN"

# Non-interactive filtered import or split by tag
resterm openapi import ./openapi.yml --tag devices --required-only --out devices.http
resterm openapi import ./openapi.yml --split-by-tag --out-dir ./api-requests --force
resterm openapi import https://api.example.com/openapi.json -H "X-API-Key: $KEY" --method POST --path "/v1/*"

# Inspect endpoints or discover local specs (supports --json)
resterm openapi list ./specs
resterm openapi list ./openapi.yml --tag devices --json
```

Inside the TUI, `:openapi [path|url]` opens the same explorer and can also insert operations into the open file. [OpenAPI explorer](../openapi.md) describes its keys and export options.

Given a folder, `resterm openapi list` and the Explorer look for specs up to eight folders deep. They skip hidden folders, `node_modules`, `vendor`, and folders Resterm cannot read, and `--no-recursive` keeps `openapi list` to the top folder. A search looks in nearer folders first, stops after 2,000 YAML and JSON files or 200 specs, and says so. List a subfolder to see the rest.

`--path` matches any part of an operation's path, ignoring case. A pattern with `*`, `?` or `[` must match the whole path instead, and its `*` also matches `/`, so `--path "/v1/*"` selects both `/v1/users` and `/v1/users/{id}`.

`--header`/`-H` and `--bearer` apply only to an http(s) spec URL. Resterm sends them only to that URL's origin, including after redirects and for external `$ref` fetches. `resterm openapi import` does not replace an existing file unless you pass `--force`.

Resterm supports JSON (`application/json` and `*+json`), `application/x-www-form-urlencoded`, `multipart/form-data`, XML (`application/xml`, `text/xml`, `*+xml`), and `text/plain` request bodies, along with Swagger 2.0 and OpenAPI 3.0/3.1/3.2 specifications. An example that would be read as a template (`{{`), an `env:` reference or request file syntax is left out of the request, and Resterm reports it. In a multipart form only that field changes: it gets the value `sample`. Requests skip operations whose method a request file cannot send, such as `QUERY`, but mocks keep them.

`--from-openapi` also takes an `http(s)` URL and fetches the spec directly:

```bash
resterm --from-openapi https://petstore3.swagger.io/api/v3/openapi.json --http-out petstore.http
```

For a URL spec, relative `servers` URLs are resolved against it, and `--openapi-resolve-refs`
follows external `$ref`s over HTTP. `--insecure`, `--proxy` and `--timeout` apply to the fetch.

The base URL comes from the first entry in the spec's `servers` list and is saved without its trailing `/` as a file variable named `baseUrl`, so a server of just `/` adds none. Pass `--openapi-server-index` to pick another entry, counting from 0, and `--openapi-base-var` to use another variable name. An index past the end of the list falls back to the first server.

Security schemes in the spec become `@auth` on the requests that use them:

| Scheme | Generated auth | Placeholder globals |
| --- | --- | --- |
| HTTP basic | `@auth basic` | `auth.username`, `auth.password` |
| HTTP bearer | `@auth bearer` | `auth.token` |
| API key | `@auth apikey` in the header or query parameter the spec names. The header defaults to `X-API-Key`. A key sent as a cookie goes into the request's `Cookie` header instead, because `@auth apikey` has no cookie placement. | `auth.apiKey` |
| OAuth 2.0 | `@auth oauth2` with the client credentials, password, or authorization code flow, picked in that order | `oauth.clientId`, `oauth.clientSecret`, plus `oauth.scope`, `oauth.username`, and `oauth.password` when the flow needs them |
| OAuth 2.0 implicit flow only | `@auth bearer` | `auth.token` |

The globals are written at the top of the file with placeholder values such as `replace-with-token`, and secrets use `@global-secret`. When several schemes would share a global, each gets its own named `<global>.<scheme>`, such as `auth.token.adminToken`, with characters other than ASCII letters, digits and `_` in the scheme name turned into `_`, and `_2`, `_3` added to names that would match ignoring case. Replace the placeholders before you send requests. Schemes Resterm cannot convert are skipped with a warning.

Mock generation creates a mock for every specific response status and media example in the spec. Named examples become named scenarios. If a response has no example, Resterm generates a sample from its schema.

Range responses such as `2XX` and `default` are skipped. External examples and binary bodies cannot be turned into a fixed inline mock, so Resterm skips them and reports why.

Without `--http-out`, Resterm picks the output name:

- a curl file such as `requests.curl` becomes `requests.http` next to it
- an inline curl command or one read from stdin becomes `curl.http` in the current directory
- an OpenAPI file such as `openapi.yml` becomes `openapi.http` next to it
- an OpenAPI URL is named after the last part of its path and written to the current directory, so `https://example.com/v3/spec.json` becomes `spec.http`

An existing output file is replaced without asking, but `--from-openapi` stops with an error when the output path is the spec itself or the spec has nothing to generate. `--from-curl` and `--from-openapi` cannot be used together.
