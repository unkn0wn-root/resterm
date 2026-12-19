# OpenAPI explorer

```text
:openapi specs/payments.yaml
```

Run `:openapi` in the TUI with a spec file, a folder, or an `http(s)` URL. Without an argument it looks in the workspace. The explorer lists the spec's operations. Select the ones you need and import them as requests, mocks, or both. Swagger 2.0 and OpenAPI 3.0, 3.1 and 3.2 specs are supported.

`resterm openapi explore` opens the same explorer from the shell. It writes files and exits, since there is no open file to insert into. [`resterm openapi`](cli/import.md#explore-and-selectively-import-openapi-specs) shows the CLI commands, including `import` and `list` for scripts.

## Finding a spec

Given a folder, the explorer lists the specs it finds, even when there is only one. It looks up to eight folders deep and skips hidden folders, `node_modules`, `vendor`, and folders Resterm cannot read. The search stops after 2,000 YAML and JSON files or 200 specs, and says so. Press `/` to filter the list and `Enter` to open a spec.

Press `o` to open another file, folder, or URL. The form has a field for one header to send with a remote spec. `Ctrl+R` shows or hides its value. The toggle below it resolves external `$ref` references.

Headers and `$ref` resolution can also go on the command line:

```text
:openapi https://payments.internal.example.eu/openapi.json -H "X-Api-Key: dev-7f3a9c" --resolve-refs
```

`-H` and `--header` can be repeated and work only with a URL. Resterm sends them only to that URL's origin, including after redirects and for external `$ref` fetches.

## Picking operations

Operations are grouped by tag. The right pane shows the highlighted operation's authentication, parameters, request body, and responses.

| Key | Action |
| --- | --- |
| `Space` | Select or clear the highlighted operation. |
| `a` / `A` | Select every visible operation / clear the selection. |
| `/` | Search by method, path, operation ID, summary, or tag. |
| `f` | Show one HTTP method at a time. |
| `d` | Show or hide deprecated operations. |
| `m` | Generate requests, mocks, or both. |
| `p` | Use all parameters or only the required ones. |
| `s` | Use the next server, when the spec lists more than one. |
| `h` / `l` | Collapse or expand a tag. |
| `Tab` | Move between the list and the right pane. |
| `e` | Export the selection. |
| `o` | Open another spec. |
| `q` / `Esc` | Close the explorer. |

## Exporting

Press `e` to export. With nothing selected, `e` or `Enter` exports the highlighted operation. Use `←` and `→` to choose a target:

- Insert into the open file. Offered only when a `.http` or `.rest` file is open.
- Write .http file. One file, named after the spec, so `payments.yaml` becomes `payments.http`.
- Split by tag. One file per tag in a folder.

A relative path is resolved against the workspace. From the shell, it is resolved against the current directory. An existing file is not replaced unless you turn on Overwrite. Open generated file after write opens the new file, or the first file of a split. It is on unless the open file has unsaved changes.

When the spec lists a server, requests read their base URL from a file variable, `baseUrl` by default. Rename it in Base URL Variable.

## Inserting into the open file

Insert adds the operations to the end of the open file and moves the cursor to them. **Insert does not save the file.** Press `u` to undo it.

A variable the file already declares keeps the file's value, which is why the form marks the base URL "if unset". Requests whose names the file already uses are renamed. Resterm does not insert into a file with parse errors. It also refuses when the file already reads a variable the insert would declare, because that could change what existing requests send. Declare the variable in the file or rename the base variable, then insert again.

## What gets generated

Security schemes become `@auth` lines with placeholder globals such as `replace-with-token`. Replace them before you send requests. [Import curl and OpenAPI](cli/import.md) describes request bodies, auth, and mocks in detail.
