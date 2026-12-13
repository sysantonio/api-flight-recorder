# Capture and replay boundaries

## A fixture is a projection

A recorder is built for one static path and method. Paths contain lowercase ASCII words separated by slashes or hyphens. The supported methods are GET, POST, PUT, PATCH and DELETE. Capture rejects a different method or path, query strings, encoded paths and absolute URLs. Configure only synthetic endpoints you own.

The request and response lists select top-level, lowercase snake_case fields. Both lists default to empty. Common identifier and credential names such as `id`, `customer_id`, `access_token` and `password` are rejected as a precaution. This name check cannot detect sensitive values under other names. Review every selected field.

Only JSON numbers, strings, booleans and nulls are retained. Nested unselected data is dropped. Selected arrays or objects, duplicate top-level keys and malformed nonempty payloads fail capture. Numbers keep their original JSON representation, so `1` and `1.0` compare differently. Empty payloads give empty selections.

## Execution and memory

- With request fields selected, capture reads at most 65,537 bytes before invoking the handler. It joins that prefix back to the unread stream with `io.MultiReader` and preserves `Close`. A read error aborts before the handler runs. Otherwise the handler receives the original byte stream even on overflow.
- A bounded writer records status through `httptest.ResponseRecorder` and retains at most the same prefix for the response. A selected body or its compact JSON projection over 64 KiB fails the operation. This bounds the recorder's input, without limiting what a handler can read, write or allocate.
- Replay builds a fresh `httptest.NewRequest` with the configured method and path. A nonempty request allowlist produces a JSON object and a fixed JSON content type. An empty list produces no body. No original headers, cookies, identity, query, host or context are restored.
- Replay returns selected changes in a stable order. If the response projection fails, callers must handle the error even if a status change was also returned.

## Storage and trust

The policy fingerprint is SHA-256 over the method, path and both sorted field lists. It catches accidental fixture reuse with a different configuration. Anyone editing a fixture can recompute it. Only load reviewed test data. Files are limited to 1 MiB, and Load checks the schema version, policy, status and allowed field sets.

A recorder can be shared across goroutines. Use fresh requests and separate writers. Handler state, clocks and side effects remain the caller's responsibility. Real authentication, streaming, redirects across services, transport behavior and middleware that requires optional HTTP writer interfaces need separate tests.

The fixture loader requires exactly the five canonical field names, rejects duplicate decoded keys (including Unicode-escaped equivalents), case aliases and duplicate keys in request/response selections. The on-disk fixture version and valid round-trip representation are unchanged.
