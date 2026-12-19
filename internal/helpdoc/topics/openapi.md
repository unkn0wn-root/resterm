# OpenAPI Explorer

Open a spec file, a folder, or an `http(s)` URL with `:openapi`, then select operations and import them as requests, mocks, or both. Without an argument it looks in the workspace.

```text
:openapi
:openapi specs/payments.yaml --resolve-refs
:openapi https://api.internal/spec.json -H "X-Api-Key: dev-7f3a9c"
```

A folder shows a list of the specs found in it. `-H` and `--header` can be repeated and work only with a URL. They are sent only to that URL's origin.

`Space` selects an operation, `a` selects every visible one, and `A` clears the selection. `/` searches, `f` picks a method, `d` shows deprecated operations, and `m` switches between requests, mocks, and both. `p` limits parameters to required ones, `s` picks another server, and `o` opens another spec. `Tab` moves to the operation details. `e` exports the selection, or the highlighted operation when nothing is selected.

Export inserts into the open `.http` or `.rest` file, writes one `.http` file, or writes one file per tag. **Insert does not save the file.** Press `u` to undo it. Variables the file already declares keep their values, and clashing request names are renamed. Insert refuses a file with parse errors, or a file that already reads a variable the insert would declare.

From the shell, `resterm openapi explore` opens the same explorer, and `resterm openapi import` and `resterm openapi list` work without it. Run `:docs openapi` for the full page.
