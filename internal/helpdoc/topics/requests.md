# Requests

A request starts with a method and URL. Metadata comments immediately above it describe how Resterm should run or display it.

```http
### Users
# @name listUsers
# @tag users smoke
GET {{apiUrl}}/users
Accept: application/json
```

Start each request with a `###` separator. Comments may use `#`, `//`, or `--`. The body follows a blank line after the headers, or comes from a file with `< ./payload.json`. One blank line after the body is not sent; inline NDJSON bodies (`application/x-ndjson`, `application/ndjson`) automatically end with `\n`. Add `# @body trailing-newline` (or `false`) to control trailing newlines explicitly.

Related: `:help variables`, `:help authentication`, `:help transport`.
