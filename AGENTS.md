# Working in this repository

## Scope

- Read the surrounding code, tests, and relevant history. Make the smallest complete change through existing entry points. Reuse package boundaries and helpers, prefer the standard library, and leave unrelated edits intact.
- Keep the Go service in `apps/api/` and the TypeScript SDK in `packages/sdk/` independently buildable. Keep research and experiments outside the indexed build. Use local package and container builds only.
- Preserve the [OpenAPI contract](docs/openapi.json) and existing caller behavior, including field types, optional values, error envelopes, and ordering. Confirm serializer changes against fixtures and consumers. Get owner approval for changes to the public API and update the spec, generated SDK types, [migration notes](docs/migration.md), and regression tests together.

## Code

- Model domain values with concrete types and validate external data at the boundary. Use typed Go structs for known payloads and generated OpenAPI types in the SDK. Keep TypeScript strict, narrow `unknown` before use, and model distinct states with discriminated unions where useful.
- Write idiomatic Go. Define small interfaces at the point of use. Handle errors explicitly, wrap them with context where it helps, propagate `context.Context` through I/O, and run `gofmt` on changed Go files.
- Consult [runtime and trust boundaries](docs/architecture.md) for upstream requests, media delivery, or state changes. Preserve authorization, signed URLs, bounded I/O, and credential isolation. Keep upstream payloads, candidate selection, and diagnostics internal.

## Tests, commits, and PRs

- Use deterministic fixtures to cover changed behavior and regressions. Add regression coverage before changing shared paths. Run `make check` and the applicable lint checks for code or contract changes.
- Keep live checks opt-in and use authorized assets. Report the checks actually run, distinguish probes from complete playback checks, and inspect decoded frames before claiming media is watermark-free.
- Use Conventional Commits with an imperative summary, such as `fix(api): reject expired delivery grants`. Give each commit one purpose.
- Keep each PR focused on one outcome. Split independently mergeable work into smaller PRs and include the implementation, tests, and contract updates needed for each change. Describe why the change is needed and how it was verified.

## Tools

Postman CLI is available for API engineering. When the user types `/graphify`, follow the installed graphify skill.
