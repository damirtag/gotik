# gotik

gotik is a standalone Go client for TikTok. Import it into your Go application to read public post metadata, get original audio links, and stream authorized videos without hosting a server. For HTTP integrations, gotik also provides a self-hosted API and a TypeScript SDK with support for ordered photo slideshows.

## Use the standalone Go client

Import `github.com/damirtag/gotik/apps/api` and reuse one extractor across requests. To write a video to an `io.Writer`:

```go
extractor := gotik.New()
video, err := extractor.OpenVideo(ctx, postURL)
if err != nil {
    return err
}
defer video.Close()

_, err = io.Copy(dst, video)
return err
```

For metadata and the original audio URL, call `extractor.GetPost(ctx, postURL)`. To try the [standalone example](examples/go/main.go) from a checkout, set `POST_URL` to a video you have permission to download and run the following with Go 1.26.2+:

```sh
cd examples/go
go run . "$POST_URL" > video.mp4
```

## Run the HTTP API locally

Use Go 1.26.2 or newer for the API. The examples and SDK use Node 22.13+ and pnpm 11.22.0. Run these commands at the repository root.

```sh
export API_KEY="$(openssl rand -hex 32)"
pnpm install --frozen-lockfile
make sdk-build
make api-run
```

The API listens on port 8080. Set `API_KEY` to enable bearer authentication for metadata and media delivery. Use at least 32 characters without whitespace and configure the same key in your clients. The health endpoint is always public. Use TLS for remote access. Rename `GOTIK_API_KEY` to `API_KEY` before upgrading an authenticated deployment.

An unset or empty `API_KEY` disables authentication and logs a startup warning. Use loopback-only binding in this mode. `docker compose up --build` publishes the container on `127.0.0.1` and runs it as a non-root user with a read-only filesystem. `make api-run` listens on all interfaces, so restrict access to loopback separately if you start it without a key. The Go binary and image need no database, writable data mount, or JavaScript runtime.

## Read metadata and download an asset

Set `POST_URL` to a public post you have permission to retrieve. A successful lookup returns normalized post data and the delivery capability for each media item.

```bash
API=http://localhost:8080
auth=()
if [ -n "${API_KEY:-}" ]; then
  auth=(-H "Authorization: Bearer $API_KEY")
fi
curl -fsS "$API/health"
curl -fsSG "${auth[@]}" "$API/api/v1/post" \
  --data-urlencode "url=$POST_URL" > post.json
jq '.data | {id,type,media}' post.json
```

| Mode          | How the client obtains the bytes                                                                                                                    |
| ------------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| `direct`      | Fetch the signed HTTPS URL exactly as returned, without API credentials. A same-origin `stream_url` may also be available.                          |
| `stream`      | Resolve the relative `url` against your API origin and send the bearer key if configured. The server validates the upstream response as it streams. |
| `unavailable` | Read the reason. Other assets and post metadata remain accessible.                                                                                  |

For a video with a first-party reference, the following commands inspect it and request a single byte range. Remove the range header to download the full file. An upstream that ignores Range can return a full HTTP 200.

```bash
ref=$(jq -er '.data.media.video | if .mode=="stream" then .url else .stream_url end // empty' post.json)
curl -fsSI "${auth[@]}" "$API$ref"
curl -fsS "${auth[@]}" -H 'Range: bytes=0-1023' "$API$ref" -o sample.bin
```

Slides use `media.images[i]`. For audio, `music.url` and `media.audio.url` contain the original signed TikTok URL. Indices are zero-based and follow the original slideshow order. Keep any API key in trusted backends and send it only to the API origin. Every public post is eligible automatically. An explicit creator restriction or upstream denial prevents delivery.

## Use the TypeScript SDK

Examples in this workspace import `@gotik/sdk` directly. For a separate Node project, run `make sdk-pack` here, then install the resulting tarball in that project with `pnpm add /absolute/path/to/dist/gotik-sdk-0.1.0.tgz`.

```ts
import { GotikClient } from "@gotik/sdk";
import { createWriteStream } from "node:fs";
import { Readable } from "node:stream";
import { pipeline } from "node:stream/promises";

const client = new GotikClient({
  baseURL: "http://localhost:8080",
  apiKey: process.env.API_KEY, // optional
  timeout: 120_000,
  maxDownloadBytes: 16 * 1024 * 1024,
  imageConcurrency: 3,
});

const post = await client.getPost(postURL);
if (
  post.media.video?.mode === "stream" ||
  post.media.video?.mode === "direct"
) {
  const clip = await client.streamVideo(postURL);
  await pipeline(
    Readable.fromWeb(clip.stream),
    createWriteStream(clip.filename, { flags: "wx" }),
  );
}
```

Omit `apiKey` when the server has authentication disabled. Each SDK operation starts a fresh lookup. A byte download returns `bytes: Uint8Array`, `size`, `filename`, `contentType`, post ID, and available dimensions or duration. Stream methods return Web Streams and an optional known size. Use `{signal}` for caller cancellation. `downloadImages` preserves order while downloading concurrently. `downloadPost` downloads the primary video or slides and any available audio under one aggregate byte limit. It rejects if a requested slide fails. `streamImage` can consume an individual available slide.

| Runnable example                                           | Purpose                                                                        |
| ---------------------------------------------------------- | ------------------------------------------------------------------------------ |
| `node examples/stream-video.mjs "$POST_URL" output.mp4`    | Stream to a new file with backpressure and remove a partial transfer           |
| `node examples/download-media.mjs "$POST_URL" ./downloads` | Save video, slides, and audio with a bounded total size                        |
| `node examples/telegram.mjs "$POST_URL"`                   | Upload an authorized video to a configured Telegram chat using multipart bytes |

The Telegram example reads `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID` from the server environment. It sends the bytes as a multipart upload, so Telegram receives neither the API key nor a session-bound link. [Telegram sendVideo](https://core.telegram.org/bots/api#sendvideo)

## Expiration, errors and operating limits

References are valid for up to 90 seconds or an earlier published upstream expiry. Start the request before it expires. A running transfer has a two-minute deadline. A process restart invalidates existing first-party references. Make a new post lookup on `410 STREAM_EXPIRED`. The SDK renews once. It makes at most one retry on HTTP 503/504 without a `Retry-After` header. Access denials and rate limits are returned to the caller.

HTTP error envelopes contain `success: false` and `error.code` and `error.message`. A missing or invalid key on an authenticated endpoint returns HTTP 401 with code `UNAUTHORIZED` and `WWW-Authenticate: Bearer`. HEAD returns the status and headers without a body. Catch `GotikError` for service failures, unavailable media, and SDK size limits. Cancellation and timeouts propagate through the signal. A stream can fail after headers have arrived. Treat it as complete only when the reader or pipeline finishes.

Request validation and limits apply in both authentication modes. Default limits are 10 metadata requests/s with a burst of 20, 20 simultaneous media transfers, a 10 MiB metadata response limit, and 64 MiB per streamed asset. SDK byte methods also default to a 64 MiB aggregate limit. Choose streaming to avoid retaining entire files in client memory. At the server, a streamed 20 MiB file uses about 20 MiB of upstream bandwidth and 20 MiB of downstream bandwidth each time it is requested. Browser clients must keep any operator key behind a trusted application backend.

## Project and verification

| Path            | Contents                                                                       |
| --------------- | ------------------------------------------------------------------------------ |
| `apps/api/`     | Independently buildable Go module, Dockerfile and test fixtures                |
| `packages/sdk/` | Independently versioned ESM package and generated declarations                 |
| `examples/`     | Node and Telegram integrations                                                 |
| `docs/`         | Shared OpenAPI contract, operating model, migration, measurements, and roadmap |

Run `make check` for formatting, vet, race tests, SDK tests, schema drift and an API-to-SDK fixture download. Run `make bench` for local measurements. The opt-in `make live` uses fresh web lookups for the two project-approved posts and decodes the results with a development installation of FFmpeg.

[OpenAPI](docs/openapi.json) · [Architecture](docs/architecture.md) · [Migration](docs/migration.md) · [Measured results](docs/performance.md) · [Roadmap](docs/roadmap.md)

Audio downloads go directly from TikTok to the consumer. The SDK’s `streamAudio` returns the CDN response as a Web Stream and `downloadAudio` reads it as bytes. Neither sends a gotik API key to TikTok.

Run `GOTIK_VERIFY_AUDIO=1 make live` to test and decode direct audio for the two approved integration posts.
