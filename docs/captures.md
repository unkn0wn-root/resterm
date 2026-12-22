# Captures

Use `@capture <scope> <name> <expression>` to save a value from a response for later requests. The expression runs after the response arrives.

Captures run from top to bottom. Each capture can read the results of earlier ones through `vars.get`, `{{= ... }}`, or `{{name}}`. Resterm saves the values only when every capture succeeds. If one fails, the existing request, file, and global values stay unchanged.

Expressions can reference:

- `response.statusCode`, `response.statusText`, `response.text()`
- `response.headers["header-name"]` or `response.header("Header-Name")` for a single-valued header
- `response.json.path` shorthand (equivalent to `response.json().path`). `last.json.path` works the same way. The shorthand works only in a capture expression, not inside `{{= ... }}` or other directives. Elsewhere, call the function: `response.json().path` in `@assert`, or `last.json("path")` in `@when`.
- `stream.kind()`, `stream.summary().sentCount`, `stream.summary().dropped`, and `stream.events()[0].text` for streaming transcripts (available when the request used `@sse`, `@websocket`, or a streaming `@grpc` method). A non-zero `dropped` value means the retained transcript is incomplete.
- `vars.*`, `env.*`, `last.*`, imported `@use` modules, and other RestermScript helpers

Example:

```http
### Seed session
# @name AnalyticsSeedSession
# @capture global-secret analytics.sessionToken = response.json.sessionToken
# @capture file analytics.lastJobId = response.json.jobId
# @capture request analytics.trace = response.header("x-amzn-trace-id")
POST https://httpbin.org/anything/analytics/sessions
```

Template captures such as `{{response.json.token}}` still work and can be used next to RTS capture expressions. The template forms are:

- `{{response.body}}`, `{{response.status}}`, and `{{response.statusCode}}`
- `{{response.headers.X-Request-Id}}`. A header sent more than once gives its values joined with `, `.
- `{{response.json}}` for the whole body, or a path such as `{{response.json.items[0].id}}`. A negative index counts from the end, so `{{response.json.items[-1]}}` is the last item. Use `{{response.json["display.name"]}}` for a key containing a dot.
- `{{stream.kind}}`, `{{stream.summary.eventCount}}`, and `{{stream.events[-1].text}}` for streaming transcripts. Paths follow the same syntax as `{{response.json}}`; field names are case-sensitive.

`@capture` treats a value with a complete, unquoted `{{...}}` marker as interpolated text. Otherwise it parses the value as RestermScript. In text mode, surrounding characters such as `#` and unmatched brackets are literal. In script mode, `#` starts a comment.

An unquoted marker in a script comment switches the capture to text mode. Resterm warns when the remaining text looks like a function call, but it cannot reliably detect every case. Quote markers mentioned in comments:

```http
# @capture request x response.statusCode # mention "{{token}}"
```

Set `# @setting capture.strict true` to make a template capture such as `{{response.json.token}}` fail when its path is missing, instead of saving an empty string. It does not change RTS captures such as `response.json.token`, which still save an empty string, so check those values with `@assert`, as in `# @assert response.json().token != null`. Invalid paths, such as `{{response.json.items[*]}}`, always fail.

Do not mix unquoted template markers and RTS call syntax in the same capture expression (for example `contains({{name}}, "x")`). Use pure RTS (`contains(vars.get("name") ?? "", "x")`) or a template expression (`{{= contains(...) }}`).

Use `capture.strict` in new files. The older names `capture-strict` and `capture_strict` still work. If more than one is present, Resterm checks them in this order: `capture.strict` > `capture-strict` > `capture_strict`.
