# Request file anatomy

A `.http` or `.rest` file holds requests, with a method, URL, headers, and an optional body for each one. Comments can hold directives that name a request, set options, or add tests. Resterm skips a byte order mark at the start of a file, and the editor saves the file without it.

## Separators and comments

Separate requests with `###`. Each block can have only one request line before the body.

### Request lines

Start the method in column one, followed by a space and the URL. Resterm rejects `ET /users` (unknown method), `GEThttps://example.com` (missing space) and `DELETE` (missing URL).

Use uppercase for relative paths like `GET users`. Lowercase works with a host (`get https://example.com`), a placeholder at the start (`get {{base}}/users`) or a leading slash (`get /users`).

Write spaces in paths as `%20`. Queries can contain spaces, as in `GET /search?q=two words`. A trailing comment such as `GET /search?q=two # note` is a parse error. In a query, `//` and `--` start comments only as separate words, so `GET /search?q=git --version` works.

Write notes as comments on their own lines, even in blocks without a request. Stray text like `Delete account` or an indented request line stops the whole file from running.

Resterm warns about request directives and scripts in a block without a request line. They do not apply to bare URLs or `curl` commands.

### Bare URLs and curl commands

To send an `http://` or `https://` URL by itself or a pasted `curl` command, use the editor. Place the cursor on the URL, anywhere in the command or on the blank line just below it. Press `Ctrl+Enter`.

`resterm run` skips bare HTTP URLs and `curl` commands. When you run the whole file, the warning includes the count. To run one from the CLI, add a method (`GET https://example.com`) or [import the command](cli/import.md).

Use a separate `###` block for pasted commands and bare URLs. Mixing them with a request line is a parse error. Inside a request body, they count as data.

A trailing backslash or an open quote continues a `curl` command onto the next line. An unclosed quote is a parse error, even if it is the apostrophe in `curl isn't needed`.

After a backslash, indent any argument that looks like a request, such as `POST https://example.com` after `-X`. Resterm rejects comments and script blocks there.

A missing quote could send the next request as part of the payload. Inside a multiline quote, Resterm rejects lines that start a request, another `curl` command, a known directive, a variable assignment, a block comment or a script block. Ambiguous text like `Delete the user` gets a warning. To send that data, save it in a file and use `-d @file`.

### Comments and directives

- Lines prefixed with `#`, `//`, or `--` are treated as comments. Metadata directives live inside these comment blocks.
- A block comment starts with `/*` at the beginning of a line and ends at `*/`. Directives inside it are read like any other comment, and a leading `*` on each line is skipped, so a `/** ... */` block with `* @name login` lines works. A block comment that is never closed is a parse error.
- A standalone comment whose content starts with `@name` is treated as a directive.
- At file or request scope, an unknown directive is ignored with a warning. A known directive used in the wrong place is handled the same way.
- Inside a [workflow](workflows.md#where-a-workflow-ends), an unknown directive like `@stpe` is a parse error. Keep all steps above the next request's `@name`, script or `curl` command.
- After `@mock` and before the response, only `@match` and `@expect` are allowed. Any other directive-shaped comment is a parse error.
- To write a comment that starts like a directive, add another comment marker, for example `## @if ...`.
- If a directive problem does not make the file invalid, Resterm reports a warning and keeps parsing. For example, it drops an unknown option on `@ssh`, `@k8s`, `@sse`, or `@websocket` but keeps the rest of the directive. A mistake in `@body` is always an error, because it changes what is sent. An extra word on `@ssh` is an error too, because it is usually the rest of a password that needs quotes.

  If Resterm cannot read a directive at all, such as an `@capture` with no usable scope, it drops the whole directive and reports the problem. Warnings never change the exit code.
- An option may appear only once in a directive. Resterm reports duplicates instead of silently keeping the last value. Repeated `@match json` and `@match json-rules` declarations are merged as described in [Splitting a long matcher](mock-servers.md#splitting-a-long-matcher).
- Write options as `key=value` without spaces around `=`. In most directives, a bare key means `true`, but a bare key for an option that takes a value, such as `jitter`, is an error. Resterm rejects `key = value`, `key =value`, `key= value`, and `=value` without setting the option. This keeps `persist = false` from enabling persistence by mistake.
- Use `=` for regular options: `timeout<=1s` is an error. `@trace` latency budgets also accept `<=`.
- Quote only the value, as in `cmd="gh auth token"`. A quoted field such as `"timeout=1s"` is a plain word and does not set `timeout`. Directives that accept only options, such as `@settings`, warn about quoted options.
- An empty value such as `strict_hostkey=` is allowed at the end of the line or before another `key=value` option. `@body` does not accept empty values.
- A file or global `@ssh` or `@k8s` profile with spaces around an operator, a missing key, or the wrong operator is unavailable to requests. Requests using an invalid `@ssh` profile report its name, source line, and underlying error; requests using an invalid `@k8s` profile report the profile's error.
- Alternate names count as the same option. For example, you cannot use both `known_hosts` and `known-hosts` on one `@ssh` directive. Empty values are ignored for regular options, but not for switches. `strict_hostkey=` enables the switch, so it conflicts with `strict-hostkey=false`.
- `@compare` requires non-empty values for its baseline and group options. This is stricter than general alias conflict handling: `# @ssh host=h known-hosts=a known_hosts=` is valid, but `# @compare dev stage base=dev baseline=` reports an empty baseline.
- Directives that require a value report an error when left empty or given only quotes, such as `@name ""`. `@name`, `@body`, `@operation`, `@grpc-descriptor`, `@grpc-proto`, `@grpc-import-path`, `@grpc-authority`, and `@grpc-metadata` report `value missing`, while `@run` and the [polling and retry](polling-and-retries.md) directives name what is missing, such as `@retry count is required`. Some directives deliberately accept an empty value. `@graphql` enables GraphQL, `@query` and `@variables` read the lines below them, and `@grpc-reflection` defaults to on.
- A request directive that replaces one value may appear only once. This includes `@auth`, `@name`, `@timeout`, `@when`, `@for-each`, `@poll`, `@retry`, `@trace`, `@profile`, `@compare`, and the single-value gRPC and GraphQL directives. A second declaration is a parse error; remove it before running the file.

  A declaration the parser rejects does not count toward this check. A GraphQL directive ignored while GraphQL is off does not count either, but it still produces a warning.
- Directives such as `@tag`, `@capture`, `@assert`, `@apply`, `@var`, `@setting`, and `@body` add to earlier declarations. `@graphql`, `@sse`, and `@websocket` may repeat because `off` resets their state. For GraphQL, the reset also clears `@operation`, `@variables`, and `@query`, so they may be declared again after `@graphql off`. Duplicate directive checks apply only within a request. File directives may repeat because some of them define named profiles.
- Using both `@sse` and WebSocket (`@websocket` or a `@ws` step) on one request is a parse error, and so is using `@graphql`, `@sse`, or WebSocket on a `GRPC` request line. `@graphql` combines with either `@sse` or WebSocket. Turning a protocol off, as with `@sse off`, never conflicts.
- Files can be saved with parse errors. The status line shows the number of errors, for example `Saved requests.http (1 parse error)`. Requests cannot run until those errors are fixed.
- In the TUI, live editor diagnostics underline offending text and show `ERR <n>` / `WARN <n>` counts beside the status message. Press `K` in editor normal mode for details on the current line, or `g .` / `:diagnostics` for the complete list. When editor diagnostics are disabled, the existing `WARN line <n>` segment reports warnings from the last matching parse. Parse warnings also appear in the Explain pane for each run.
- When editor diagnostics are disabled, editing hides the `WARN line <n>` segment until the document is parsed again on save, explicit reload, or request execution.
- `resterm run` shows warnings under `WARN` in text reports, `Warnings:` in single-request output and `warnings` in JSON. If no request matches, warnings appear before the error.

## Multiline directives

Some directives can span multiple comment lines. Resterm keeps reading while the directive's expression, matcher, or template is incomplete:

```http
# @assert licensing.assertResponse(
#   response,
#   expected,
#   options
# )
```

- RestermScript expressions continue while an opening `(`, `[`, or `{` remains unmatched outside a string or comment. This applies to `@assert`, `@when`, `@skip-if`, `@capture`, `@apply`, `@patch`, `@for-each`, `@if`, `@elif`, `@switch`, and `@case`.
- `@match` continues while a quoted or bracketed option value remains open. See [Splitting a long matcher](mock-servers.md#splitting-a-long-matcher).
- Text captures continue while a `{{` marker remains open. See [Captures](captures.md).
- Continuation lines may use any supported comment marker and do not repeat the directive name. Directives such as `@name`, `@tag`, and `@step` remain on one line.
- Only the expression can keep a directive open. Names, messages, options, and loop variables do not. Separators such as `=>`, `run=`, `as`, and `in` only count outside strings, comments, and nested groups.
- Options and loop variables after the closing delimiter remain part of the directive.
- A new directive, a non-comment line, a request separator, or the end of the file stops collection. Resterm reports an unmatched delimiter at the opening line and drops the incomplete directive.
- Errors inside continued expressions keep their original line and column. Reports and stack frames show the expression on one line.

## Metadata directives

| Directive | Syntax | Description |
| --- | --- | --- |
| `@name` | `# @name identifier` | Friendly name used in the navigator, history, and captures. |
| `@const` | `# @const name value` | A constant available to every request in the document. Captures and scripts cannot override it, and a helper such as `{{$uuid}}` in it keeps one value until the file is edited, saved or reloaded. |
| `@description` / `@desc` | `# @description ...` | Multi-line description. Lines are joined with newlines. |
| `@tag` / `@tags` | `# @tag smoke billing` | Tags for grouping and filters, separated by spaces. |
| `@trace` | `# @trace dns<=40ms total<=200ms tolerance=25ms` | Enable per-phase tracing and optional latency budgets. `@trace off` turns it off. See [Timeline & tracing](ui-tour.md#timeline--tracing). |
| `@no-log` / `@nolog` | `# @no-log` | Prevents the response body snippet from being stored in history. |
| `@log-sensitive-headers` / `@log-secret-headers` | `# @log-sensitive-headers [true\|false]` | Allow allowlisted sensitive headers (Authorization, Proxy-Authorization, and API-token headers such as `X-API-Key`, `X-Access-Token`, and `X-Auth-Key`) to appear in history. Omit it or set it to `false` to keep them masked, which is the default. |
| `@setting` | `# @setting key value` | Set an HTTP, transport, or TLS option such as `timeout`, `proxy`, `max-redirects`, or `max-response-size`. |
| `@settings` | `# @settings key1=val1 key2=val2 ...` | Several settings on one line. Supports the same keys as `@setting` and future prefixes. |
| `@timeout` | `# @timeout 5s` | Equivalent to `@setting timeout 5s`. |

## Body content

Set body options with `@body`. To put several on one line, write them as `key=value`:

```http
# @body expand=true includes=false
```

This expands templates in a body file and sends its `@ path` lines as written. After the first `key=value`, a name on its own means `true`, as in `# @body expand=true inline`.

A line can also hold a single option as `# @body includes false`, or only its name: `# @body expand` means `expand=true`. Repeat `@body` on a new line to set another option. An option that is unknown, repeated on the same line, or has a value it does not accept is a parse error.

- **Inline**: everything after the blank line that separates headers and body, up to its last line of text. One blank line after the body is not sent, and each further one adds a line break. Separate headers from the request body with a blank line. Resterm reports a parse error if it encounters an invalid header before the blank line.
- **Trailing newline**: inline NDJSON bodies (`application/x-ndjson` and `application/ndjson`) automatically end with `\n` (set `# @body trailing-newline false` to send exact bytes without one). External files and other content types, including JSON Lines (`application/jsonl`), keep their bytes by default; add `# @body trailing-newline` to ensure a trailing `\n`. Resterm warns when an inline JSON Lines body has no trailing newline; `# @body trailing-newline false` hides the warning.
- **External file**: `< ./payloads/create-user.json` loads the file relative to the request file and sends it as it is. Add `# @body expand` (or `# @body expand-templates`) to expand `{{...}}` templates and `@ path` include lines in the file first. To also search the workspace root and the current working directory, set `RESTERM_ENABLE_FALLBACK=1`. A body is either text or one file. Resterm warns when it has both, because only one of them is sent.
- **Inline includes**: lines in the body starting with `@ path/to/file` are replaced with the file contents (useful for multi-part templates). Only lines written in the body count. A value placed by a template never becomes an include, even when it contains a line that starts with `@`. Add `# @body includes false` above the body to send every line that starts with `@` as written, including one such as `@a=1` that would otherwise set a variable.
- **XML/SOAP**: inline XML is sent exactly as written after template expansion. XML tags such as `<soap:Envelope>` are body text, not file references.
- **Forced inline body**: add `# @body inline` (or `# @body raw`) when a literal body line intentionally looks like a file reference, such as `< this is just a string`. This only affects parsing. Template expansion and inline includes still work as usual.
- **Multipart**: set `Content-Type: multipart/form-data; boundary=...` and write the parts inline. Everything from the first `--boundary` line to the closing `--boundary--` line is body text, so part lines that start with `#`, `//`, or `--` are sent as written instead of being read as comments. Without a `boundary` in the header, the boundary lines are still kept, but part lines that start with `#` or `//` are read as comments. An `@ path` line inside a part is replaced with the file's bytes unchanged, so binary files work. Resterm sends multipart bodies with CRLF line endings.
- **GraphQL**: handled separately (see [GraphQL](graphql.md)).

A multipart upload with one text field and one file:

```http
### Upload avatar
POST https://example.com/upload
Content-Type: multipart/form-data; boundary=resterm

--resterm
Content-Disposition: form-data; name="title"

Profile photo
--resterm
Content-Disposition: form-data; name="file"; filename="avatar.png"
Content-Type: image/png

@ ./avatar.png
--resterm--
```
