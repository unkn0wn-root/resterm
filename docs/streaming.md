# WebSocket and SSE

Streaming sessions show up in the Stream response tab and are saved in history. Captures and scripts can read them too. A request uses SSE or WebSocket, not both. GraphQL can run over either one, as [GraphQL subscriptions](graphql.md#subscriptions) describes, and a `GRPC` request can use none of them.

## Server-Sent Events (`@sse`)

Add `# @sse` to keep an HTTP request open for events:

```http
### Notifications
# @name notifications
# @sse duration=2m idle=15s max-events=250
GET https://api.example.com/notifications
```

`@sse off` turns SSE off again and clears the options set so far. Other false values such as `false` or `disable` work too.

`@sse` accepts the following options:

| Token | Description |
| --- | --- |
| `duration` / `timeout` | Maximum lifetime of the stream. Resterm cancels the request once the timer elapses. If the server has not answered by then, the request fails with a timeout. |
| `idle` / `idle-timeout` | Longest time to wait for more data. Resterm cancels the request if no data arrives before this time. This limit is separate from `duration`. |
| `max-events` | Stop after this many events. |
| `max-bytes` / `limit-bytes` | Maximum amount of stream data to read, after gzip decoding. The stream ends when it reaches this limit. |
| `max-line-bytes` | Largest allowed line. The default is 4 MiB, or whatever `@setting sse-max-line-bytes` sets. A larger line stops the stream with an error. |
| `max-event-bytes` | Largest allowed event, counting every line it is built from. The default is 8 MiB, or whatever `@setting sse-max-event-bytes` sets. A larger event stops the stream with an error. |

Resterm decodes a gzip stream as it reads it, also when the request sets its own `Accept-Encoding`, so events, `byteCount`, and every limit use the decoded data. Unless the server answers `200` with the `text/event-stream` content type, the request fails and Resterm shows the server's answer so you can inspect it. When that answer's body is larger than the response size limit, or a timeout cuts it short, Resterm shows the answer without its body, and the error gives the reason. For a successful stream, Resterm shows the events and their details in the Stream tab and saves them in history. Templates and scripts can read `eventCount`, `byteCount`, `duration`, `reason`, `error`, `errorClass`, and `dropped` from the summary. A non-zero `dropped` value means the retained transcript is incomplete. `reason` has one of these values:

| Reason | Meaning |
| --- | --- |
| `eof` | The server closed the stream. |
| `complete` | A GraphQL operation sent its `complete` event. |
| `timeout:idle` | The stream went quiet for longer than `idle`. |
| `timeout:total` | The stream ran for longer than `duration`. |
| `limit:max_events` | `max-events` was reached. |
| `limit:max_bytes` | `max-bytes` was reached. |
| `limit:line_bytes` | One line was larger than `max-line-bytes`. |
| `limit:event_bytes` | One event was larger than `max-event-bytes`. |
| `context_canceled` | The run was canceled. |
| `context_deadline` | The run's deadline expired before the stream reached one of its own limits. |
| `error` | The stream failed. `summary.error` contains the error message and `summary.errorClass` names what kind of failure it was. |

A configured `duration` is a normal limit. An expired run deadline is a `timeout` failure. [Limits](#limits) lists which endings fail the request.

Resterm reads events the way the [SSE specification](https://html.spec.whatwg.org/multipage/server-sent-events.html#event-stream-interpretation) describes. Lines can end with CRLF, LF, or CR. A byte order mark before the first line is dropped, and one space after a field's colon is removed. A `retry` value that is not only digits, or is over 2147483647, is ignored and does not fail the stream. The transcript is for inspecting what the server sent, so it also keeps what a browser `EventSource` drops: comments, blocks without a `data` line, and an unfinished block when the server closes the stream. Each event's `id` is the one sent in its own block, not the last id seen.

## WebSockets (`@websocket`, `@ws`)

Use `# @websocket` to upgrade the connection, then script the session with `# @ws` lines:

```http
### Chat session
# @name chatSession
# @websocket timeout=10s idle-timeout=4s subprotocols=chat.v2,json compression=true
# @ws send {"type":"hello"}
# @ws wait 1s
# @ws send-json {"type":"message","text":"Hello from Resterm"}
# @ws ping heartbeat
# @ws close 1000 "client done"
GET wss://chat.example.com/room
```

A `@ws` step also turns WebSocket on. `@websocket off` turns WebSocket off again and clears the options and steps set so far. Other false values such as `false` or `disable` work too.

Available WebSocket options:

| Token | Description |
| --- | --- |
| `timeout` | Handshake deadline (applies until the connection upgrades). |
| `idle-timeout` / `idle` | Idle timeout once the socket is open. Resets on every frame Resterm sends and every message it receives. Pings and pongs from the server do not reset it. Set it to 0 for no limit. |
| `max-message-bytes` | Largest inbound message allowed. The default is 32 KiB. |
| `subprotocols` / `subprotocol` | Comma-separated list advertised during the handshake. A `@graphql` request offers `graphql-transport-ws`, and any other value is a parse error. |
| `compression=<true\|false>` | Offer per-message compression to the server. The default is `true`, and `false` turns it off. To change the default for a whole file or an environment, use the `ws-compression` setting, for example `# @setting ws-compression false`. |

Supported `@ws` steps:

| Step | Effect |
| --- | --- |
| `@ws send <text>` | Send a UTF-8 text frame. Templates expand before sending. |
| `@ws send-json <object>` | Encode JSON and send it as text. |
| `@ws send-base64 <data>` | Decode base64 and send the result as binary. |
| `@ws send-file <path>` | Send a file from disk (relative to the request file unless absolute). |
| `@ws ping [payload]` / `@ws pong [payload]` | Send control frames (payload up to 125 bytes). |
| `@ws wait <duration>` | Pause for the given duration, for example `500ms`. |
| `@ws close [code] [reason]` | Close the connection (default code `1000`). The reason can be quoted. `@ws close` must be the last step. |

When the server answers without upgrading the connection, the request fails with a protocol error and Resterm shows the server's answer to help you find the problem. Captures and asserts do not run on that answer. An upgrade with an invalid handshake, such as a subprotocol Resterm did not offer, also fails the request. To test that a server refuses the upgrade, send the handshake as a plain request and assert on its status. If the server upgrades instead, the response has status `101` and the assert fails.

```http
# @assert response.statusCode == 401
GET https://example.com/ws
Connection: Upgrade
Upgrade: websocket
Sec-WebSocket-Version: 13
Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==
```

During a successful session, events appear in the UI and history together with their direction, opcode, size, and close status. Pings and pongs from the server are listed as received frames and count toward `receivedCount`, as sent pings count toward `sentCount`. Resterm answers each ping. Templates and scripts can read `sentCount`, `receivedCount`, `duration`, `closedBy`, `closeCode`, `closeReason`, `errorClass`, and `dropped` from the summary. `closedBy` has one of these values:

| Value | Meaning |
| --- | --- |
| `server` | The server closed the connection. |
| `client` | Resterm closed the connection through `@ws close`, after the last step, or after a GraphQL operation ended. Resterm records what the server sends until it answers, for up to 5 seconds after the close is sent. A server that stays silent or hangs up instead of answering does not fail the request. A frame that breaks the protocol still does, and so does a connection reset unless the GraphQL operation has already ended. A server that closes the connection without reading Resterm's close can count as a reset. |
| `timeout` | The idle limit was reached, or the run's deadline expired. An idle timeout is a normal ending. An expired run deadline is a failure and sets `errorClass` to `timeout`. |
| `canceled` | The run was canceled. |
| `error` | The session failed. `closeReason` contains the error message and `errorClass` names what kind of failure it was. |

`error`, `canceled`, and a `timeout` with an `errorClass` cause the request to fail. Resterm keeps the transcript in every case.

If the server closes the socket or the idle timeout expires with a `send`, `ping` or `pong` still pending, the run fails with `closedBy: error`. The error names the first unsent step. The run can still succeed if only `wait` or `close` steps remain.

> **Heads-up:** When you keep a WebSocket URL in `@const`, `@global`, or `@var`, write the request line as `GET {{ws.url}}` (or whichever variable you use). The parser needs the explicit method to recognize the line as a WebSocket request before template expansion. Literal `ws://` / `wss://` URLs without a method still work when written directly.

## Limits

- SSE lines are limited to 4 MiB and SSE events to 8 MiB. Change these limits with `@sse max-line-bytes` and `@sse max-event-bytes`. A larger line or event stops the stream with an error naming the limit to raise. Reaching `@sse max-bytes` ends the stream without an error. WebSocket messages are limited to 32 KiB unless `@websocket max-message-bytes` sets another limit. A larger message stops the session with an error naming that option.
- To change these limits for more than one request, use the `sse-max-line-bytes`, `sse-max-event-bytes`, and `ws-max-message-bytes` settings. They take a size such as `8mb` and set the default every request starts from, so an environment or a file can raise a limit once instead of repeating it. A `@sse` or `@websocket` directive on the request still wins. These settings do not accept `none`, because a stream with no line limit has nothing to stop it.

  ```http
  # @setting sse-max-line-bytes 16mb
  # @setting ws-max-message-bytes 1mb
  ```
- Most events arrive as a single `data:` line, so the line limit is the one they reach first. Raise `max-line-bytes` along with `max-event-bytes` when a single line carries the whole payload. Base64 adds about a third to a payload, so a 3 MiB file needs roughly 4 MiB of headroom.
- Resterm limits how much stream data it keeps in memory. An SSE session keeps up to 1024 events and 16 MiB, or twice `max-event-bytes` when that is larger. The size of an SSE event includes its data, comment, id, name, and other saved fields. A gRPC stream keeps up to 8 MiB of messages. A WebSocket session keeps up to 8 MiB, or twice `max-message-bytes` when that is larger, and at most 1024 events when you drive it from the console. The Stream pane keeps up to 5000 events or 16 MiB. If Resterm removes older events, the summary counts them in `dropped`. The Stream tab shows `Transcript incomplete` when its view is missing events.
- Streams normally end successfully at `max-events`, `max-bytes`, `idle` or `duration`. An idle timeout fails the request if a WebSocket still has messages to send or if it occurs before Resterm receives `connection_ack` on a GraphQL WebSocket. Resterm saves everything read before the limit.
- Other failures include an expired run deadline, a read error such as gzip data that cannot be decoded, an event stream in a content encoding Resterm cannot decode, an SSE line or event that exceeds its limit, a GraphQL message that breaks its protocol, a WebSocket text message or close reason that is not valid UTF-8, and a WebSocket session that ends with `closedBy: error`. Resterm still saves and reports the transcript it collected. With detailed exit codes, a canceled run returns `130`. A stream error returns the code for the failure named in `summary.errorClass`: `20` for `timeout`, `21` for `network`, `22` for `tls`, `25` for `filesystem` such as an `@ws send-file` payload Resterm could not read, and `26` for `protocol`. A stream that failed for a reason Resterm cannot name reports `protocol`. A stream the server did not open has no transcript and returns `26`. A stream that fails the request also fails its workflow step, for-each item, compare row, or profile run.

## Stream tab, history, and console

- The Stream tab appears automatically whenever a streaming session is active. Scroll to review frames, press `Ctrl+B` to bookmark important events, and switch tabs with the arrow keys (`Ctrl+H` / `Ctrl+L`).
- While the Stream tab is focused, use `g+w` then `i` to toggle the interactive WebSocket console, `p` to send ping, `c` to close gracefully, or `l` to clear the live buffer. If the console is focused for typing, press `Esc` first. Inside the console, cycle payload modes with `F2`, send payloads with `Ctrl+S` or `Ctrl+Enter`, and reuse previous payloads with the arrow keys.
- Finished transcripts are saved with the request in history, along with summary headers (`X-Resterm-Stream-Type`, `X-Resterm-Stream-Summary`). Scripts and captures can read the same data through `stream.*` templates and APIs. See [Scripting](scripting.md).
