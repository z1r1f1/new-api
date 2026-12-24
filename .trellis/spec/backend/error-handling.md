# Error Handling

> Error types, propagation, and response patterns used by the backend.

---

## Overview

There are two main error-handling families:

1. Dashboard/admin API handlers return Gin JSON responses, usually with a `success` boolean and a human-readable `message`.
2. Relay handlers return OpenAI/Claude/Midjourney-compatible error shapes using `types.NewAPIError` and wrapper DTOs.

Representative files:

- `controller/relay.go` centralizes relay error rendering.
- `types/error.go` defines `NewAPIError`, error codes, error types, masking, and OpenAI/Claude conversion.
- `service/error.go` wraps provider/upstream errors and converts upstream response bodies.
- `middleware/auth.go` and `middleware/distributor.go` abort request pipelines with auth/distribution errors.
- `model/errors.go` defines model-level sentinel errors.

---

## Relay Error Types

Use `types.NewAPIError` for relay-path errors.

`types/error.go` defines:

- `OpenAIError`
- `ClaudeError`
- `ErrorType`
- `ErrorCode`
- `NewAPIError`
- constructors such as `NewError`, `NewOpenAIError`, `NewErrorWithStatusCode`, and `InitOpenAIError`
- options such as skip-retry / record-error-log control

Relay code should return `*types.NewAPIError`, not write HTTP responses directly, unless it is already at the controller response boundary.

Examples:

- `relay/image_handler.go`, `relay/audio_handler.go`, `relay/rerank_handler.go`, and `relay/compatible_handler.go` return `types.NewError(...)` or `types.NewOpenAIError(...)` from helper failures.
- `service/pre_consume_quota.go` returns `types.NewErrorWithStatusCode(..., http.StatusForbidden, ...)` for quota failures.
- `relay/channel/*` adapters convert provider-specific failures into `types.NewError`/`types.NewOpenAIError`.

Use specific `ErrorCode` constants instead of arbitrary strings. Add a new `ErrorCode` only when the code is part of a stable cross-layer contract.

---

## Relay Error Rendering

`controller.Relay` in `controller/relay.go` defers a centralized renderer:

- logs relay errors with `logger.LogError`;
- appends request ID via `common.MessageWithRequestId`;
- renders Claude format for `types.RelayFormatClaude`;
- renders OpenAI format for most relay requests;
- sends websocket errors through helper functions for realtime relay.

Do not duplicate relay error rendering inside provider adapters. Return `*types.NewAPIError` and let the controller render it.

`controller.RelayMidjourney` is a separate path because Midjourney-compatible endpoints use their own error fields (`description`, `type`, `code`) and task error DTOs.

---

## Scenario: `gpt-image-2` Endpoint Guard

### 1. Scope / Trigger

- Trigger: any relay entry-point change that can route `gpt-image-2` requests
  through OpenAI-compatible text, Responses, Claude Messages, or image endpoints.
- Purpose: prevent `gpt-image-2` from being proxied to non-image upstream
  endpoints such as `/v1/chat/completions`, `/v1/responses`, or `/v1/messages`.

### 2. Signatures

- Entry point: `controller.Relay(c *gin.Context, relayFormat types.RelayFormat)`.
- Guard helper: `validateGPTImage2Endpoint(relayMode int, modelName string) error`.
- Allowed relay modes:
  `relayconstant.RelayModeImagesGenerations` and
  `relayconstant.RelayModeImagesEdits`.

### 3. Contracts

- Model name comparison is case-insensitive after trimming whitespace.
- Exact model `gpt-image-2` is only valid on `/v1/images/generations` and
  `/v1/images/edits` (including equivalent `/pg/images/*` playground relay
  paths after relay mode normalization).
- Non-image endpoints must fail locally before token counting, billing, channel
  selection, retries, or upstream calls.
- The local relay error uses HTTP `400`, `types.ErrorCodeInvalidRequest`, and
  `types.ErrOptionWithSkipRetry()`.

### 4. Validation & Error Matrix

- `model=gpt-image-2` + `/v1/images/generations` -> allowed.
- `model=gpt-image-2` + `/v1/images/edits` -> allowed.
- `model=gpt-image-2` + `/v1/chat/completions` -> HTTP `400`,
  `invalid_request`, no channel selection.
- `model=gpt-image-2` + `/v1/responses` or `/v1/responses/compact` -> HTTP
  `400`, `invalid_request`, no channel selection.
- Any non-`gpt-image-2` model -> unaffected by this guard.

### 5. Good/Base/Bad Cases

- Good: a client that accidentally sends `gpt-image-2` to
  `/v1/chat/completions` receives a clear local error telling them to use a
  `/v1/images/*` endpoint.
- Base: normal image generation/edit requests still reach the image relay
  handler.
- Bad: forwarding a non-image `gpt-image-2` request to ChatGPT Web
  `/backend-api/f/conversation`; upstream may reject it with 413/404/500 after
  consuming retries and delaying the client.

### 6. Tests Required

- `controller`: regression test proving `/v1/chat/completions` with
  `gpt-image-2` returns HTTP `400` with `invalid_request`.
- `controller`: helper tests proving image relay modes are allowed and common
  non-image relay modes are rejected.
- Run `go test ./controller ./relay/helper ./relay/channel/chatgptimg` after
  changing this guard or adjacent relay entry-point behavior.

### 7. Wrong vs Correct

Wrong:

```go
// Let the provider adapter discover that the endpoint is wrong.
newAPIError = relayHandler(c, relayInfo)
```

Correct:

```go
if err := validateGPTImage2Endpoint(relayInfo.RelayMode, relayInfo.OriginModelName); err != nil {
    return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
}
```

---

## Scenario: DeepSeek Native Protocols and Independent Tools

### 1. Scope / Trigger

- Trigger: DeepSeek type-43 handling for Claude Messages, OpenAI Responses,
  Chat Completions, FIM, or independent Search/Fetch endpoints.
- Decision: the operator explicitly selected the upstream native Claude and
  Responses contracts. Do not restore the removed local Chat bridge as a
  fallback. A Chat-only upstream must use an appropriate compatible channel.

### 2. Signatures

- `(*deepseek.Adaptor).ConvertClaudeRequest(c, info, *dto.ClaudeRequest)`.
- `(*deepseek.Adaptor).ConvertOpenAIResponsesRequest(c, info, dto.OpenAIResponsesRequest)`.
- `(*deepseek.Adaptor).GetRequestURL(info)` and `DoResponse(c, resp, info)`.
- Shared filtering uses `RemoveDisabledFields([]byte, dto.ChannelOtherSettings, bool)`;
  its `normalizePromptCacheKeyAndFastServiceTier(*ojson.Doc)` helper batches
  local normalization with the upstream field edits before materializing bytes.
- Raw Chat and HTTP/WebSocket Responses use
  `NewPassthroughJSONBody(common.BodyStorage)` before transport. It returns a
  replayable body plus an optional owned closer: unchanged bodies borrow the
  incoming storage; normalized bodies own separate storage. Closing an outbound
  body must not close or mutate the incoming storage needed by channel retries.

### 3. Contracts

- Claude Messages retains Claude request/response shapes and uses
  `{ChannelBaseUrl}/anthropic/v1/messages` with the Claude adaptor parser.
- Responses retains Responses request/response shapes and uses
  `{ChannelBaseUrl}/responses` with the OpenAI adaptor parser, including SSE.
- Response IDs, `previous_response_id`, hosted tools and continuation are
  upstream-owned. No local Responses history, synthetic IDs, or Chat conversion
  is retained. IDs issued by the removed bridge are not migrated.
- Explicit `@` modifiers still win over model-name tails. DeepSeek renders
  Chat `reasoning_effort`, Claude `thinking`/`output_config.effort`, and
  Responses `reasoning.effort`; Claude conversion restores the reasoning state
  after bypassing Anthropic-specific modifier rules.
- Claude output-config edits and tool-schema DTOs keep nested raw JSON, so a
  thinking modifier cannot reorder schema properties.
- Filtered, channel-passthrough and global-passthrough bodies normalize a literal
  `service_tier: "fast"` to `"priority"` and hash oversized `prompt_cache_key`
  values. When filtering disables service tiers, remove them instead. Use
  `ojson.Doc` edits, not whole-body map decoding; unrelated key order, number
  spelling and large inline data must retain their bytes. Directly forwarding
  `NewReplayableBodyReader(storage)` in passthrough handlers bypasses these
  scalar invariants even when `RemoveDisabledFields` tests pass.
- Chat, FIM and independent Search/Fetch retain their upstream paths. Tool
  billing uses the endpoint routing name, not a client-supplied body model;
  empty results/page content release the reservation. Native Responses vendor
  tool usage remains authoritative for Search/Fetch accounting.

### 4. Validation & Error Matrix

- Valid native Claude JSON/SSE -> Claude-compatible client response.
- Valid native Responses JSON/SSE -> preserve upstream response IDs, tool items,
  namespace/call IDs, usage and terminal status.
- Upstream lacks the native endpoint -> normal relay upstream error/retry
  handling; never silently reroute the request to Chat Completions.
- Conversion failure -> existing `convert_request_failed` error contract.

### 5. Good/Base/Bad Cases

- Good: a native Responses request with `previous_response_id` reaches
  `/responses` unchanged and continues the upstream session.
- Base: ordinary Chat requests still reach `/v1/chat/completions`.
- Bad: restoring local in-memory history or converting native tools to Chat
  because a configured upstream does not support its selected protocol.

### 6. Tests Required

- DeepSeek native nonstream/SSE round trips with captured upstream paths,
  schema property order, modifier precedence, response IDs and usage accounting.
- Isolated gateway HTTP smoke for both native protocols and independent tools;
  use controlled providers, never paid production requests.
- Shared raw-field filtering must retain fast-to-priority and prompt-cache-key
  normalization without decoding nested schemas or precise integers into maps.
- Keep both the local normalization/schema/precise-integer regression and the
  upstream duplicate-disabled-member byte-preservation regression in
  `relay/common/override_test.go`. During a parser migration, update the local
  native tests' package qualifiers as well as imports; replacing `gjson` with
  `ojson` in an import does not migrate retained local assertions.

### 7. Wrong vs Correct

Wrong:

```go
return convertDeepSeekResponsesRequest(c, info, request) // removed Chat bridge
```

Correct:

```go
applyDeepSeekV4ResponsesThinkingSuffix(info, &request)
return request, nil
```

## Upstream Error Wrapping

`service/error.go` contains wrappers for provider/upstream failures:

- `ClaudeErrorWrapper` and `ClaudeErrorWrapperLocal`;
- `TaskErrorWrapper` and `TaskErrorWrapperLocal`;
- `RelayErrorHandler` for non-2xx upstream HTTP responses;
- `ResetStatusCode` for configured status-code mapping.

Important conventions:

- Network-like errors (`post`, `dial`, `http`) are logged and may be replaced or masked before returning to clients.
- `TaskErrorWrapper` uses `common.MaskSensitiveInfo` to avoid exposing sensitive upstream details.
- `RelayErrorHandler` parses known upstream error bodies through `dto.GeneralErrorResponse` and returns provider-compatible `NewAPIError` values.
- `NewAPIError.ToOpenAIError` and `ToClaudeError` mask messages except for selected internal cases such as token counting.

When adding a new provider adapter, prefer converting provider response errors to existing `types.NewAPIError` forms and reuse `service.RelayErrorHandler` when it matches the upstream response shape.

---

## Responses Stream Failure Events

### 1. Scope / Trigger

- Trigger: any change to OpenAI Responses SSE handling in `relay/channel/openai`.
- Applies to both native `/v1/responses` streams and bridge paths such as
  Claude Messages -> OpenAI Responses -> Chat/Claude stream conversion.

### 2. Signatures

- Native stream handler:
  `OaiResponsesStreamHandler(c, info, resp) (*dto.Usage, *types.NewAPIError)`.
- Chat/Claude bridge stream handler:
  `OaiResponsesToChatStreamHandler(c, info, resp) (*dto.Usage, *types.NewAPIError)`.
- Shared failure formatter:
  `newResponsesStreamAPIError(dto.ResponsesStreamResponse, string, ...string) *types.NewAPIError`.
- Checked SSE delivery: `helper.ResponseChunkData(c, event, data) error`.

### 3. Contracts

- Upstream SSE event types `error`, `response.error`, and `response.failed`
  remain failed protocol outcomes. A rejection before upstream acceptance
  returns a relay error. Once a native Responses generation has started, its
  terminal failure must retain actual or estimated usage and settle once;
  returning a relay error there would discard usage and refund billable work.
- Publish `ContextKeyResponseStreamStatus` after `StreamScannerHandler`
  returns: the scanner creates a new status object. Publishing the earlier
  pointer loses failure information and incorrectly increments the successful
  request rate limiter. Require a terminal event on that same final object.
- Consume logs include `stream_status.response_status`; failed outcomes use
  `status=error`. HTTP health is sampled once at the request boundary through
  `RecordRelayResult`, so retries, client cancellations and business rejections
  follow the existing classification policy independently of settlement.
- Observe upstream usage/outcome before calling `helper.ResponseChunkData` so
  write failures retain billable upstream usage. Stop on any event/data/delimiter
  write or flush error; never call `sr.Done()` after a failed delivery.
- For `response.completed` / `response.done`, call `sr.Done()` only after
  delivery succeeds, the event contains a response object, and the accumulated
  protocol outcome is `completed`. Failed/incomplete response statuses do not
  qualify. Do not overwrite the final scanner end reason in the adapter.
- The scanner may correct a concurrent client cancellation only after joining
  callbacks, when a delivered completion called `Done`, the protocol outcome
  is completed, cancellation is the sole end error, and no soft errors exist.
  Earlier parse/scanner/write failures must remain visible.
- Successful Responses final payloads must not expose `response.output` /
  `output` as `null`. Normalize missing or null output arrays to `[]` before
  forwarding native `/v1/responses` bodies or `response.completed` /
  `response.done` SSE events, because SDK clients commonly iterate that field
  during stream finalization.
- Error details must be extracted from nested `response.error` first, and from
  top-level `error` when present.
- Detail extraction must not require `error.type`; `error.message` or
  `error.code` alone is enough to preserve useful upstream diagnostics.
- Returned errors keep the stable relay code `types.ErrorCodeBadResponse` while
  the message includes the upstream event, message, code, type, and param when
  available.
- Thread `common.UpstreamAddresses(c)...` into the formatter before recording
  stream diagnostics. Configured upstream/proxy hosts are masked; unrelated
  documentation URLs and domains remain readable. API-key values, URL query
  values/userinfo, IPv4 and bracketed IPv6 remain masked without host context.
- Do not persist full SSE payloads or request bodies in error logs.

### 4. Validation & Error Matrix

- `response.failed` with `response.error.message` ->
  `responses stream error: response.failed: <message> (...)`.
- `response.failed` with only `response.error.code` -> include `code=<code>`.
- `response.error` with top-level `error` -> include top-level error details.
- No parseable error object -> fall back to
  `responses stream error: <event_type>`.
- Upstream success body or `response.completed` / `response.done` with
  `output: null` or missing `output` -> forward with `output: []`.
- Completed/done event with completed outcome and successful delivery -> stop
  without waiting for upstream EOF; keep actual usage and tool counts.
- Event/data/delimiter write failure, flush failure, or cancellation before
  flush -> preserve failed transport diagnostics and billable upstream usage.
- Completed/done event with failed/incomplete response status -> do not mark
  transport complete merely because of its event name.
- `response.created` followed by a failed terminal -> preserve the upstream
  terminal, settle its usage, record failure, and retain the next request's
  successful-request allowance.

### 5. Good/Base/Bad Cases

- Good: upstream sends `{"type":"response.failed","response":{"error":{"message":"Invalid tool","code":"invalid_tool"}}}` and the recorded relay error includes both
  `Invalid tool` and `invalid_tool`.
- Base: normal `response.completed` streams still mark the stream done and
  settle usage.
- Base: upstream `response.completed` may omit `response.output`; downstream
  OpenAI SDK clients must still receive an iterable `output` array.
- Bad: returning only `responses stream error: response.failed`; this loses the
  actual upstream reason.
- Bad: treating `response.failed` as a normal stream EOF and recording a
  successful consume log with zero completion tokens.
- Bad: forwarding `output: null` in a successful Responses final object; Python
  SDK consumers can fail locally with `TypeError: 'NoneType' object is not
  iterable`.
- Bad: setting `EndReason=done` / clearing `EndError` after the scanner returns
  merely because a completion event was observed; it hides delivery failures.

### 6. Tests Required

- Direct streaming-handler tests must set `constant.StreamingTimeout` to a
  positive value and restore it with `t.Cleanup`; package tests do not run the
  process initialization that sets this value, so zero panics in `time.NewTicker`.
- `relay/channel/openai`: regression tests for native Responses and bridged
  Responses streams proving `response.failed` includes message/code details.
- `relay/channel/openai`: regression tests for non-stream Responses and both
  completed/done SSE aliases proving null/missing `output` is normalized to `[]`.
- `TestOaiResponsesStreamHandlerCompletionLifecycle`: terminal delivery without
  upstream EOF; cancellation during/after flush versus before flush; every SSE
  write boundary and flush failure; earlier parse/scanner errors; failed and
  incomplete status under both completion aliases; retained usage/tool counts.
- Accepted `response.failed` retains usage and failed outcome without returning
  a relay error that would refund already generated work.
- `common`: regression cases proving Responses event names and unrelated domains
  stay readable, supplied upstream hosts are masked, and URL credentials/IPs
  remain masked even without upstream addresses.
- `controller/responses_websocket_test.go`: verify SSE/WebSocket accounting,
  final health counts, and success-rate limits. Compare terminal JSON
  semantically, require exactly one terminal, and preserve the completed-output
  array normalization contract.

### 7. Wrong vs Correct

Wrong:

```go
if oaiErr := streamResp.Response.GetOpenAIError(); oaiErr != nil && oaiErr.Type != "" {
    return types.WithOpenAIError(*oaiErr, http.StatusInternalServerError)
}
return types.NewOpenAIError(fmt.Errorf("responses stream error: %s", streamResp.Type), types.ErrorCodeBadResponse, http.StatusInternalServerError)
```

Correct:

```go
if accepted {
    // The accumulator has already recorded the failed protocol outcome.
    sr.Done()
} else {
    streamErr = newResponsesStreamAPIError(streamResp, data, common.UpstreamAddresses(c)...)
    sr.Stop(streamErr)
}
```

---

## Responses WebSocket Terminal Events

### 1. Scope / Trigger

- Trigger: any change to Responses WebSocket relay handling in
  `relay/responses_websocket.go`.
- Applies to upstream events `response.completed`, `response.done`, and
  `response.incomplete` before they are forwarded to the WebSocket client.

### 2. Signatures

- Entry point:
  `controller.ResponsesWebSocket(c *gin.Context)`.
- Relay helper:
  `ResponsesWebSocketHelper(c *gin.Context, client *websocket.Conn) *types.NewAPIError`.
- Upstream observer:
  `(*responsesWSSession).observeUpstreamMessage(message []byte) ([]byte, bool, bool)`.
- Terminal normalizer:
  `normalizeResponsesWSTerminalMessageForClient(message []byte, state *responsesWSCallState, streamResponse *dto.ResponsesStreamResponse) []byte`.

### 3. Contracts

- Successful terminal WebSocket events must forward an iterable
  `response.output`; if upstream omits it or sends `null`, relay clients must
  receive `output: []`.
- Successful terminal WebSocket events must expose usable `response.usage`
  whenever the relay has upstream or locally estimated token usage.
- Usage sent to WebSocket clients must include Responses-style fields
  `input_tokens`, `output_tokens`, and `total_tokens`; legacy
  `prompt_tokens` and `completion_tokens` may also be present for internal
  billing compatibility.
- Do not overwrite non-zero upstream usage with local estimates. Local
  estimates are a fallback only.

### 4. Validation & Error Matrix

- Terminal event with upstream usage -> forward upstream usage unchanged.
- Terminal event without usage + relay estimated usage -> inject relay usage
  before forwarding to the client.
- Terminal event with missing or null output -> normalize to `output: []`.
- Invalid terminal JSON or missing `response` object -> forward the original
  message rather than failing a successful response.

### 5. Good/Base/Bad Cases

- Good: Codex over WebSocket receives `response.completed.response.usage` and
  can update its context/auto-compact token accounting.
- Base: HTTP/SSE Responses behavior remains unchanged.
- Bad: settling `PostTextConsumeQuota` with estimated usage while forwarding a
  terminal WebSocket event with no `response.usage`; Codex may undercount and
  miss auto-compact before the model rejects the next turn.
- Bad: forwarding `response.output: null`; SDK consumers can crash when they
  iterate output during finalization.

### 6. Tests Required

- `relay`: regression test proving terminal WebSocket normalization injects
  estimated usage and `output: []` when upstream omits them.
- `relay`: regression test proving existing non-zero upstream usage is not
  overwritten by local estimates.
- `go test ./relay/...` and `go test ./...` after changing relay terminal
  event semantics.

### 7. Wrong vs Correct

Wrong:

```go
service.PostTextConsumeQuota(c, info, usage, nil)
return originalTerminalMessage // no response.usage for websocket client
```

Correct:

```go
message = normalizeResponsesWSTerminalMessageForClient(message, state, streamResponse)
service.PostTextConsumeQuota(c, info, state.usage, nil)
return message
```

---

## Scenario: Codex Responses Input Compatibility

### 1. Scope / Trigger

- Trigger: changes to `relay/channel/codex` handling for `/v1/responses` or
  `/v1/responses/compact`.
- Purpose: public Responses API clients may send `input` as a string or other
  non-list JSON shape, while ChatGPT Codex backend
  `/backend-api/codex/responses` rejects non-list input with
  `Input must be a list`.

### 2. Signatures

- Adapter request conversion:
  `(*codex.Adaptor).ConvertOpenAIResponsesRequest(c, info, request)`.
- Input normalizer:
  `normalizeCodexResponsesInputList(input json.RawMessage)`.
- Foreign/synthetic item ID sanitizer:
  `sanitizeCodexResponsesInputItemIDs(input json.RawMessage)`.
- Upstream URL:
  `{ChannelBaseUrl}/backend-api/codex/responses` for normal responses and
  `{ChannelBaseUrl}/backend-api/codex/responses/compact` for compact responses.

### 3. Contracts

- Codex upstream payload `input` must be a JSON list when `input` is present.
- Public Responses string input is converted to:
  `[{"role":"user","content":"<text>"}]`.
- Public Responses list input is preserved unchanged.
- A single content-part object such as
  `{"type":"input_text","text":"..."}` is wrapped as one user message with a
  content-part list.
- `instructions` must still default to an empty string for Codex requests.
- `input[]` item IDs must match the Codex backend's issued format
  (`^[a-z]{2,5}_[0-9a-fA-F]+(?:[_-][0-9a-fA-F]+)*$`) and the known prefix
  for their item type (`rs_` reasoning, `msg_` message, `fc_`/`fco_`
  function call/output, `ctc_`/`ctco_` custom tool call/output, `ws_`/`fs_`/
  `tsc_`/`tso_`/`ig_`/`cmp_`). Foreign synthetic IDs such as
  `rs_cpa_chat_<hash>` (CLIProxyAPI opencode-go) or `<response>_reasoning_N`
  / `_msg_N` / `_call_N` (chat-to-responses bridges) must be removed before
  forwarding because Codex runs with `store=false` and returns
  `404 Item with id ... not found`.
- Reasoning and `item_reference` items with a foreign ID are dropped; other
  item types only lose their `id` member so content and `call_id` pairing stay
  intact. Untouched items keep raw bytes, key order, numbers and explicit
  zeros; unchanged input returns the original bytes without copying.
- Existing Codex restrictions remain: normal responses force
  `stream=true`, `store=false`, and remove unsupported `stream_options`,
  `top_p`, `max_output_tokens`, and `temperature` as appropriate.

### 4. Validation & Error Matrix

- `input: "hello"` -> upstream receives list input; no upstream
  `Input must be a list` error due to string shape.
- `input: [{"role":"user","content":"hello"}]` -> upstream input stays
  unchanged.
- `input: {"type":"input_text","text":"hello"}` -> upstream receives a list
  containing a user message with that content part.
- `input` contains `{"type":"reasoning","id":"rs_cpa_chat_<hash>",...}` ->
  that item is dropped; valid Codex reasoning items (`rs_<hex>`,
  `rs_<hex>_<hex>`) stay byte-for-byte.
- Foreign `id` on a message/function_call/tool output -> only `id` is removed;
  `call_id`, payload and item order are preserved.
- Invalid JSON should still fail during request parsing before adapter
  conversion.

### 5. Good/Base/Bad Cases

- Good: a public Responses client using the shorthand string input works on a
  Codex channel.
- Base: chat-completions compatibility that already constructs Responses list
  input remains unchanged.
- Good: a conversation history previously served through CLIProxyAPI's
  opencode-go bridge still continues on a Codex channel because its
  `rs_cpa_chat_*` reasoning item is dropped and foreign item IDs are stripped.
- Bad: forwarding `input` as a bare JSON string to
  `/backend-api/codex/responses`; upstream returns HTTP `400` with
  `Input must be a list`.

### 6. Tests Required

- `relay/channel/codex`: regression test proving string input is wrapped into
  a user-message list.
- `relay/channel/codex`: regression test proving list input is preserved.
- `relay/channel/codex`: regression test proving a single content-part object
  is wrapped as a user-message list with content parts.
- `relay/channel/codex`: regression test proving `rs_cpa_chat_*` reasoning and
  foreign `item_reference` items are dropped, foreign IDs on messages/tool
  items are stripped while `call_id`/payload stay, and valid Codex IDs plus
  raw key order/precision are preserved byte-for-byte.
- Run `go test ./relay/channel/codex ./relay/channel/openai ./relay/helper ./service ./controller`
  after changing Codex Responses request compatibility.

### 7. Wrong vs Correct

Wrong:

```go
// Public Responses input can be a string; Codex upstream cannot accept it.
return request, nil
```

Correct:

```go
input, err := normalizeCodexResponsesInputList(request.Input)
if err != nil {
    return nil, err
}
request.Input = input
```

Wrong:

```go
// Foreign item IDs reach the store=false Codex backend.
return request, nil
```

Correct:

```go
input, err := sanitizeCodexResponsesInputItemIDs(request.Input)
if err != nil {
    return nil, err
}
request.Input = input
```

---

## Dashboard/API Error Responses

Controller/admin endpoints usually respond with `gin.H`.

Observed shapes:

```go
c.JSON(http.StatusOK, gin.H{"success": false, "message": "..."})
c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": data})
```

Examples:

- `controller/channel.go` returns success/message/data for channel list and channel mutations.
- `middleware/auth.go` returns translated auth failures with `success: false`.
- `controller/custom_oauth.go`, `controller/user.go`, and `controller/option.go` follow the same broad shape.

HTTP status usage is mixed by API family:

- Auth missing/malformed cases often use `http.StatusUnauthorized`.
- Internal/database failures may use `http.StatusInternalServerError`.
- Many business-level failures still return `http.StatusOK` with `success: false`.
- Payment/top-up handlers sometimes use `{ "message": "error", "data": ... }` legacy shapes; preserve existing family shape when editing nearby code.

When adding a new endpoint, match the response shape of adjacent endpoints in the same controller file.

### Scenario: Playground debug capture polling

#### 1. Scope / Trigger

- Trigger: changes to `controller.PlaygroundDebug`,
  `service/playground_debug.go`, `/pg/debug/:debug_id`, or the default
  frontend code that polls playground upstream-request debug data.
- This is a cross-layer diagnostic side channel: the primary relay request may
  succeed even when debug data has not been captured yet.

#### 2. Signatures

- Route: `GET /pg/debug/:debug_id`
- Header used by the primary request: `X-Playground-Debug-Id`
- Handler: `controller.PlaygroundDebug(c *gin.Context)`
- Store lookup: `service.GetPlaygroundUpstreamRequestDebug(userID int, debugID string)`

#### 3. Contracts

- Invalid or missing `debug_id` remains an HTTP `400` with
  `{"success": false, "message": "invalid debug id"}`.
- A valid `debug_id` with no captured upstream request is a normal polling
  miss, not an HTTP/network failure. Return HTTP `200` with
  `{"success": false, "message": "debug data not found"}`.
- Captured debug data returns HTTP `200` with
  `{"success": true, "data": {"upstream_request": ..., "body_bytes": ..., "body_truncated": ..., "captured_at": ...}}`.
- Frontend callers that poll this endpoint must suppress global business-error
  handling for `success:false` misses.
- Provider adapters that bypass `relay/channel.DoApiRequest` and create their
  own upstream `http.Request` values must call
  `service.RecordPlaygroundUpstreamRequestDebug` for the final user-facing
  upstream request body. `relay/channel/chatgptimg` is one such adapter because
  it posts ChatGPT Web payloads directly to `/backend-api/f/conversation`.

#### 4. Validation & Error Matrix

- Malformed id such as `bad/id` -> HTTP `400`, no store lookup.
- Valid id but capture has not happened, expired, or provider path does not
  support capture -> HTTP `200`, `success:false`.
- Valid id with stored capture for the authenticated user -> HTTP `200`,
  `success:true`, debug payload.
- Valid id stored for a different user -> HTTP `200`, `success:false`.

#### 5. Good/Base/Bad Cases

- Good: a streaming playground chat can poll `/pg/debug/:debug_id` while SSE is
  still opening without producing browser 404 console errors.
- Good: ChatGPT Web / `chatgptimg` playground requests capture the final
  `/backend-api/f/conversation` payload even though they bypass the common
  channel request helper.
- Base: relay chat/image responses continue to use their OpenAI-compatible
  status and body shapes.
- Bad: returning HTTP `404` for an uncaptured debug record; browsers report the
  expected polling miss as a network error and the frontend may retry loudly.
- Bad: showing toast errors for `success:false` debug polling misses.
- Bad: only capturing bodies inside `relay/channel.DoApiRequest`; custom
  clients that hand-build upstream HTTP requests will keep returning
  `debug data not found` for otherwise successful playground requests.

#### 6. Tests Required

- `controller`: regression test that a valid uncaptured `debug_id` returns HTTP
  `200` with `success:false`.
- `service`: keep normalization, per-user storage, expiry, and data-url
  redaction tests passing.
- `relay/channel/chatgptimg`: regression tests proving `StreamChatConversation`
  and `StreamFConversation` invoke the final upstream request-body capture hook.
- `web/default`: type-check any frontend polling changes and lint the touched
  file when the full repository lint has unrelated existing failures.

#### 7. Wrong vs Correct

Wrong:

```go
c.JSON(http.StatusNotFound, gin.H{
    "success": false,
    "message": "debug data not found",
})
```

Correct:

```go
c.JSON(http.StatusOK, gin.H{
    "success": false,
    "message": "debug data not found",
})
```

---

## Middleware Abort Patterns

Middleware should stop the Gin chain after writing a response.

Examples:

- `middleware/auth.go` writes `c.JSON(...)`, calls `c.Abort()`, and returns for failed auth.
- `middleware/distributor.go` uses helper functions such as `abortWithOpenAiMessage` for relay-compatible failures.

Always return immediately after aborting to avoid continuing the handler chain.

---

## Model and Service Error Propagation

Model/service functions usually return `error` or `*types.NewAPIError` and let callers decide the HTTP response.

Patterns:

- Model query/update helpers return `error` from GORM calls.
- Service functions return typed relay errors when the caller is relay-related.
- Sentinel errors are used where callers need `errors.Is`; for example auth code checks in `middleware/auth.go` distinguish database errors from invalid access tokens.
- `types.NewAPIError.Unwrap` enables `errors.Is` / `errors.As` on wrapped relay errors.

Do not log and return the same low-level error repeatedly unless the log adds context not available to the caller.

---

## Sensitive Data Handling

Errors that may include upstream URLs, credentials, request bodies, or headers must be masked before client exposure.

Existing helpers:

- `common.MaskSensitiveInfo`
- `NewAPIError.MaskSensitiveError`
- `NewAPIError.MaskSensitiveErrorWithStatusCode`
- `NewAPIError.ToOpenAIError`
- `NewAPIError.ToClaudeError`

Examples:

- `service.TaskErrorWrapper` masks network/upstream error strings.
- `controller.Relay` records masked error logs through `model.RecordErrorLog`.
- `service/download.go` logs masked origin URLs.

Never include API keys, tokens, cookies, auth headers, or full upstream request payloads in client-visible errors.

---

## Common Mistakes to Avoid

- Do not write relay HTTP errors directly inside provider adapters; return `*types.NewAPIError`.
- Do not bypass request ID decoration in `controller.Relay`.
- Do not expose raw upstream/network errors without masking.
- Do not introduce a new dashboard response shape when an adjacent controller already has one.
- Do not call `c.Abort()` without returning.
- Do not collapse distinct error codes into generic strings if retry, billing, or log behavior depends on the code.

## Scenario: Price-save failure propagation across confirmation UI

### 1. Scope / Trigger
Model-pricing save handlers shared by settings forms and comparison dialogs.

### 2. Signatures / Boundaries
The settings `onSave` Promise is the completion contract for its caller.

### 3. Contracts
HTTP-200 business failures and HTTP errors must reject to the caller. Retain
the comparison and draft on failure; emit one error toast per failed request.
Only a successful awaited save may close/reset the confirmation. Preserve
explicit zero, provider overrides and tiny nonzero price display values.

### 4. Validation & Error Matrix
Failed attempt → draft and comparison remain; retry → identical intended payload
and one new toast. Positive values below the ordinary display precision must
not format to zero; ordinary floating-point noise may still be cleaned.

### 5. Good/Base/Bad Cases
Good: failed zero-price save keeps the provider expression and remains editable.
Bad: catch/notify without rethrowing, making the caller treat failure as success.

### 6. Tests Required
Exercise both response failure classes through the real settings/comparison
components and isolated HTTP adapters. Unmount observers before clearing their
QueryClient or restoring adapters; do not hide leaked requests by clearing toast
calls or filtering errors. Preserve exact tiny-price formatter regressions.

### 7. Wrong vs Correct
Wrong: reset a form in `finally`. Correct: await save, then clear only on success;
error handling retains state and propagates the same failed completion.

