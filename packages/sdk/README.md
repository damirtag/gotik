# @gotik/sdk

An ESM TypeScript client for the self-hosted gotik. It uses the platform fetch API and Web Streams and has zero runtime dependencies. Use Node 22.13+. Set `apiKey` when the API requires a bearer key and omit it when authentication is disabled.

```ts
import { GotikClient, GotikError } from "@gotik/sdk"

const client = new GotikClient({
  baseURL: "https://media.example.com",
  apiKey: process.env.API_KEY,
  maxDownloadBytes: 16 * 1024 * 1024,
  timeout: 120_000,
  imageConcurrency: 3
})

try {
  const clip = await client.downloadVideo(postURL)
  console.log(clip.filename, clip.size, clip.contentType)
} catch (error) {
  if (error instanceof GotikError) console.error(error.status, error.code)
  else throw error
}
```

| Method | Result |
| --- | --- |
| `getPost(url)` | Fresh post metadata, including media capabilities |
| `downloadVideo(url)`, `downloadAudio(url)` | Bytes, filename, MIME type, size and available media metadata |
| `streamVideo(url)`, `streamAudio(url)`, `streamImage(url, index)` | Metadata and a cancellable `ReadableStream<Uint8Array>` |
| `downloadImages(url)` | Byte downloads in original slide order |
| `downloadPost(url)` | Post, video or ordered slides, and available audio |

All methods accept an optional final options object with an AbortSignal. Byte methods also accept a per-call `maxDownloadBytes`. The limit is shared across assets downloaded in one operation. Expired grants trigger at most one metadata renewal. A stream error or rejected buffered download means the transfer failed. Protect your API key in server-side code.

Node writers can consume a Web Stream with `await pipeline(Readable.fromWeb(result.stream), destination)` using `node:stream/promises` and `node:stream`. Browser use requires an appropriate trusted same-origin application boundary. Never ship an operator key in a public bundle.

Audio downloads go directly from TikTok to the consumer. The SDK’s `streamAudio` returns the CDN response as a Web Stream and `downloadAudio` reads it as bytes. Neither sends a gotik API key to TikTok.
