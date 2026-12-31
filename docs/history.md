# History and diffing

- Every successful request saves its request text, method, status, duration, and a body snippet to history. `@no-log` omits the body snippet.
- Secret values show as `•••`. Sensitive headers on Resterm's list (such as Authorization, Proxy-Authorization, `X-API-Key`, `X-Access-Token`, `X-Auth-Key`, and `X-Amz-Security-Token`) are masked too unless you opt in with `@log-sensitive-headers`. Resterm always masks usernames and passwords in URLs.
- If a later request reveals a new secret, for example through a `-secret` capture, Resterm masks it in the entries saved earlier in the same session. When those responses add up to more than 16 MiB, it masks the oldest body snippets whole instead, along with any single one over 16 MiB.
- History entries remember their environment, and switching environments filters the list. Grouped entries save both the display label and the individual group selections. Replaying an entry restores those selections if they still exist.

  If a group or profile has been removed, Resterm keeps the current selection, shows a warning, and blocks the immediate resend. This prevents a replay from silently using different credentials.
- With the history list focused, press `Enter` to load a request into the editor without sending it. Use `r`/`Ctrl+R` (or your normal send shortcut such as `Ctrl+Enter` / `Cmd+Enter`) to replay the loaded entry.
- History records the auth method and tunnel type but masks credentials and profile names, for example `# @auth bearer •••` or `# @ssh use=•••`.
- Resterm blocks replay if the request contains `•••` and tells you which values are missing. Press `Enter` to load the request, fill in the missing values and send it from the editor.
- Requests that used a session cookie can't be replayed because history omits those cookies. Replay ignores existing session cookies but accepts new ones, including those set by redirects.
- The Diff tab compares the focused pane with the pinned one, which helps you spot regressions.
- Compare runs are stored as grouped rows (`COMPARE` method), including the varied group, target profile, and full selection for each row. The preview (`p`) shows the entire bundle, `Enter` loads the failing (or baseline) environment back into the editor, and the Compare tab fills in again so you can review the differences offline.

JSON reports stay at schema version `1`. Grouped runs add `environmentSelection` and `compare.group`, while the existing `envName` and `environment` strings keep the full display label. Text and JUnit output only use those labels.
