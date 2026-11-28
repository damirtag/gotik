# Migrating to the media service

1. Build the Go module in `apps/api` or run `make api-build` from the root. Docker builds now use `apps/api` as their context.
2. To enable authentication, set `API_KEY` to a private key of at least 32 characters without whitespace. Rename any existing `GOTIK_API_KEY` setting to `API_KEY` before upgrading. Send the key as `Authorization: Bearer …` to post and stream endpoints. Unset or empty `API_KEY` disables authentication. Health is public in both modes. Restart the process after changing the key.
3. Keep using `GET /api/v1/post?url=…`. IDs remain strings, supplied zero counts remain visible, and missing optional values stay absent. Metadata success now includes `data.media`. A missing download by itself can yield HTTP 200 with an unavailable capability. Private posts and extraction failures still use the error envelope.
4. Update clients that assumed every media URL was absolute and anonymously reusable. Video and image URLs may now be relative first-party asset references. Unavailable required URL fields use an empty string, and optional fields may be omitted. Read the per-item capability before downloading. Only send the API bearer to the configured API origin.
5. Retire any dependency on experimental direct/PoC routes and fields such as `artwork`, `media_access`, and `embed_url`. Native research settings apply only to the isolated tagged tests.
6. Remove cache TTL settings, `DB_PATH` and SQLite volume mounts from service configuration. The application leaves existing database files alone. `meta.cached` remains present and always equals `false`. Each lookup issues fresh references and process restarts invalidate outstanding tokens.

## gotik naming

Update clients to `GotikClient` from `@gotik/sdk`. Pass the server's `API_KEY` as `apiKey` for authenticated deployments. Fetch a new post to obtain references under `/api/v1/stream/{token}`. Direct references may include `stream_url` and expired references return `STREAM_EXPIRED`.

Build locally with `make api-build docker sdk-pack`. API and SDK versions remain independent. CI runs checks only.

Audio downloads go directly from TikTok to the consumer. The SDK’s `streamAudio` returns the CDN response as a Web Stream and `downloadAudio` reads it as bytes. Neither sends a gotik API key to TikTok.
