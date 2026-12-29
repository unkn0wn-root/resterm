# Workflows

Use a `@workflow` block to run existing requests in order, such as logging in, creating a user, and fetching that user. Each step names a request and can override its variables or expected response.

```http
### Provision account
# @workflow provision-account on-failure=continue
# @step Authenticate using=AuthLogin expect.statuscode=200
# @step CreateProfile using=CreateUser vars.request.name={{vars.workflow.userName}}
# @step FetchProfile using=GetUser

### AuthLogin
# @name AuthLogin
POST https://example.com/auth

### CreateUser
# @name CreateUser
POST https://example.com/users

### GetUser
# @name GetUser
GET https://example.com/users/{{vars.workflow.userId}}
```

In the navigator, select a workflow under its file and press `Enter`, `Space`, or `Ctrl+Enter`. Resterm runs the steps in order, including any edits you haven't saved.

The status bar shows which step is running. With `on-failure=continue`, Resterm runs the remaining steps even if one fails.

When the run finishes, the **Workflow** tab shows a summary, a stable list of steps, and the selected step's response. Resterm selects the first failed or canceled step, or the first step if everything passed. Press `Enter` or `Space` on a step to focus its response and scroll without moving to another step. The full run is saved as one history entry.

Key directives and tokens:

- `@workflow <name>` starts a workflow. The name is required and cannot be replaced by an option. Add `on-failure=<stop|continue>` to change the default behavior. `fail` and `abort` mean `stop`, `skip` means `continue`, and `@workflow` also accepts `onfailure=`. Other tokens, such as `region=us-east-1`, are kept under `Workflow.Options` for tooling. Empty or invalid `on-failure` values are parse errors on both `@workflow` and `@step`.
- `@description` / `@tag` lines inside the workflow build the description and tag list shown in the UI and stored in history.
- `@step <optional-alias>` defines an execution step. Supply `using=<RequestName>` (required, `run=` works too), `on-failure=<...>` for per-step overrides, `expect.status` / `expect.statuscode`, and any number of `vars.*` assignments. The alias is the first word, so quote it when it holds spaces or an equals sign (`@step "Create Account" using=CreateUser`). `name=` sets it instead when the step starts with an option.
- `vars.request.*` keys add step-scoped values that are available as `{{vars.request.<name>}}` during that request. They do not rewrite existing `@var` declarations automatically, so reference the namespaced token (or copy it in a pre-request script) when you want the override.
- `vars.workflow.*` keys persist between steps and are available anywhere in the workflow as `{{vars.workflow.<name>}}`, so later requests can reuse or change shared values such as `vars.workflow.userId`.
- Put `@when` or `@skip-if`, and `@for-each`, above a `@step` to apply them to that step. A step takes one of each, in either order. A false `@when` or a true `@skip-if` skips the step; `@for-each` runs it once per item.

  If the step has its own `@for-each`, its condition is checked for each item and can read the loop variable. If the loop is on the request instead, the step's condition is checked once before the loop starts. The loop variable does not exist yet, so reading it fails. Put the condition on the request to check each item in that loop.

  If a step's list may be missing, make it optional with `((try json.file("_data/users.json")).value ?? [])`. An empty list skips the step. You cannot put a loop on both a step and the request it uses. [Directives](rts/directives.md) covers the expressions.
- `@run var <name> = <value>` gives the steps one shared value. See [Run variables](#run-variables).
- Resterm keeps unknown `@workflow` and `@step` options as metadata. For example, `dry-run` sets `dry-run=true` in `Options` and the request still runs. Bare flags on `@step` start with an ASCII letter or `_`. Digits, `-` and `.` are also allowed after the first character.
- An unknown directive, or a workflow directive such as `@step` written without a comment marker, between `@workflow` and the next request is a parse error. Directives attached to requests remain request-scoped, even when the workflow runs those requests. A request directive such as `@name` or `@grpc-proto`, a `>` script line, or a line of plain text starts the next request, so a later `@step`, `@if`, or `@switch` before the request line is a parse error. Blank lines and plain comments keep the workflow open. Resterm continues parsing valid workflow steps to report other problems, but it will not run the file until the error is fixed.

> **Tip:** Workflow assignments are expanded when a request runs. Use `@run var` when every step needs the same value from a helper such as `{{$uuid}}`.

Every workflow run is saved in History next to regular requests. The newest entry is highlighted, so you can open the generated `@workflow` definition and results from the History pane right after the run.

## Expected status

By default, a step fails on HTTP 400 or higher. For a cleanup step, `expect.statuscode=204,404` accepts `204` after deletion and `404` if the resource is already gone.

Use `expect.statuscode=201` to check just the code or `expect.status="201 Created"` to match the full status. If you set both options, the response must match both. An `@assert` on the request doesn't change which codes the step accepts.

Quote lists with spaces, as in `expect.statuscode="200, 201"`, or escape each space with `\ `. Codes must be non-negative integers. Resterm rejects empty values and missing codes such as `200,,201`.

A gRPC error such as `NotFound` still fails the step even if you list its code. The same applies when the server refuses an `@sse` or `@websocket` connection.

## Run variables

Use `@run var` in a workflow block to share one value across its steps. Put it on a request to reuse a value each time that request runs within the workflow.

```http
# @workflow create-order
# @run var suffix = {{$fake.word}}-{{$randomInt(1000, 9999)}}
# @step Create using=CreateOrder
# @step Fetch using=GetOrder

### CreateOrder
# @name CreateOrder
POST https://example.com/orders
Content-Type: application/json

{"reference": "order-{{suffix}}"}

### GetOrder
# @name GetOrder
GET https://example.com/orders/order-{{suffix}}
```

- Workflow values are set before the first step. A request's values are set the first time that request runs. Later steps and loop iterations reuse them. A request value takes priority over a workflow value with the same name.
- Each new run gets new values. A request sent on its own gets new values each time, while a request with `@for-each` shares its values across iterations. `@profile` and `@compare` set new values for each execution.
- Declarations are set from top to bottom. A value can use helpers, other variables, and the `@run var` declarations above it, but not the ones below it. A request value can build on the workflow value it replaces, for example `# @run var suffix = {{suffix}}-retry`.
- Templates, conditions, loops, and scripts can read the values with `{{suffix}}` or `vars.get("suffix")`. Once set, their contents are plain text and are not expanded again.
- If a declaration fails, Resterm does not send the affected request. The error points to the declaration, and `on-failure` decides whether later steps run. A failed workflow declaration affects every step that runs.
- Names ignore case and cannot be repeated in the same workflow or request. Run values are public, so `env:` references are rejected. Put the `env:` reference in `@file` or `@request`, then use that variable.
