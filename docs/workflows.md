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

  Each `using=` or `run=` name must match exactly one request, ignoring case. Resterm checks all names before sending the first request.
- `vars.request.*` keys add step-scoped values that are available as `{{vars.request.<name>}}` during that request. They do not rewrite existing `@var` declarations automatically, so reference the namespaced token (or copy it in a pre-request script) when you want the override.
- `vars.workflow.*` keys persist between steps and are available anywhere in the workflow as `{{vars.workflow.<name>}}`, so later requests can reuse or change shared values such as `vars.workflow.userId`.
- `vars.*` assignments accept templates and expressions such as `vars.request.id="{{= last.json('id') }}"`. Resterm expands `@workflow` defaults for each step and evaluates `@step` assignments once per request.

  An `@if` or `@switch` condition runs before a request is chosen, so it can't read `request` and it ignores the variables that a request declares. Defaults that use them are expanded again for the chosen request. All other defaults keep the value that the condition used. Reading a default that has no value yet is an error, and no request is sent.

  An assignment on `@step` can use other values from the same step, the current loop item and `@run var` values from the workflow or request. Loop items are literal text, even if they contain `{{...}}`. If Resterm can't resolve a step assignment, the step fails before sending a request.
- Put `@when` or `@skip-if` above `@step` to control whether it runs. A false `@when` or a true `@skip-if` skips the step.
- Put `@for-each` on the step or on the request it uses, never both. The request runs once per item, even when an `@if` or `@switch` branch selects it. An empty list skips the step and sends nothing.

  To filter individual items, put the condition on the same step or request as the loop. A step accepts one condition and one loop in either order. If the loop is on the request, a condition on the step runs once before the loop starts. Reading the loop variable there is an error.

  If the list may be missing, use `((try json.file("_data/users.json")).value ?? [])`. See [`@for-each`](rts/directives.md#for-each) for the syntax.
- Workflows ignore `@profile` and `@compare` on individual requests.
- `@run var <name> = <value>` gives the steps one shared value. See [Run variables](#run-variables).
- Resterm keeps unknown `@workflow` and `@step` options as metadata. For example, `dry-run` sets `dry-run=true` in `Options` and the request still runs. Bare flags on `@step` start with an ASCII letter or `_`. Digits, `-` and `.` are also allowed after the first character.

> **Tip:** Use `@run var id = {{$uuid}}` on the workflow to share one UUID across all steps.

Every workflow run is saved in History next to regular requests. The newest entry is highlighted, so you can open the generated `@workflow` definition and results from the History pane right after the run.

## Where a workflow ends

Blank lines and ordinary comments keep a workflow open. A request directive such as `@name` or `@grpc-proto`, a `>` script line or a `curl` command ends it. Directives on a request still belong to that request when a workflow runs it.

Keep `@step`, `@if` and `@switch` above the next request's directives. For example, putting `# @step` between `# @name` and `GET` is a parse error.

Write steps as `# @step`. A missing comment marker or a typo such as `# @stpe` is a parse error. Resterm checks the remaining steps, but the file cannot run until you fix the errors.

## Expected status

By default, a step fails on HTTP 400 or higher. For a cleanup step, `expect.statuscode=204,404` accepts `204` after deletion and `404` if the resource is already gone.

Use `expect.statuscode=201` to check just the code or `expect.status="201 Created"` to match the full status. If you set both options, the response must match both. An `@assert` on the request doesn't change which codes the step accepts.

Quote lists with spaces, as in `expect.statuscode="200, 201"`, or escape each space with `\ `. Codes must be non-negative integers. Resterm rejects empty values and missing codes such as `200,,201`. Only `expect.status` and `expect.statuscode` are valid `expect.*` options.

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

- Workflow values are set before the first step. A request's values are set the first time that request runs. Later steps and loop iterations reuse them. A request value takes priority over a workflow, file, global, or environment value with the same name, also inside the `vars.*` values of its step.
- Each new run gets new values. A request sent on its own gets new values each time, while a request with `@for-each` shares its values across iterations. `@profile` and `@compare` set new values for each execution.
- Declarations are set from top to bottom. A value can use helpers, other variables, and the `@run var` declarations above it, but not the ones below it. A request value can build on the workflow value it replaces, for example `# @run var suffix = {{suffix}}-retry`.
- Templates, conditions, loops, and scripts can read the values with `{{suffix}}` or `vars.get("suffix")`. Once set, their contents are plain text and are not expanded again.
- If a declaration fails, Resterm does not send the affected request. The error points to the declaration, and `on-failure` decides whether later steps run. A failed workflow declaration affects every step that runs.
- Names ignore case and cannot be repeated in the same workflow or request. Run values are public, so `env:` references are rejected. Put the `env:` reference in `@file` or `@request`, then use that variable.
