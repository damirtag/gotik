// Fixture and opt-in live verification run as a separate SDK consumer process.
import { GotikClient } from "../dist/index.js"
import { createHash } from "node:crypto"
import { spawnSync } from "node:child_process"
import { createWriteStream } from "node:fs"
import { mkdtemp, rm } from "node:fs/promises"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { Readable, Transform } from "node:stream"
import { pipeline } from "node:stream/promises"
const [baseURL, post, expected] = process.argv.slice(2)
const audioOnly = process.env.GOTIK_VERIFY_AUDIO === "1"
let delivery, status, metadataMs
const client = new GotikClient({
  baseURL,
  apiKey: process.env.API_KEY,
  async fetch(url, init) {
    if (audioOnly && url.pathname !== "/api/v1/post" &&
        (url.origin === baseURL || new Headers(init.headers).has("Authorization"))) {
      throw new Error("Unexpected audio proxy or credentials")
    }
    const start = performance.now()
    const response = await fetch(url, init)
    if (url.pathname === "/api/v1/post") metadataMs = Math.round(performance.now() - start)
    if (url.origin !== baseURL || url.pathname.startsWith("/api/v1/stream/")) {
      delivery = url.origin === baseURL ? "stream" : "direct"
      status = response.status
    }
    return response
  },
})
const dir = await mkdtemp(join(tmpdir(), "media-sdk-"))
try {
  const start = performance.now()
  const { stream } = audioOnly ? await client.streamAudio(post) : await client.streamVideo(post)
  const headersMs = Math.round(performance.now() - start)
  const hash = createHash("sha256")
  let bytes = 0
  const file = join(dir, "verified.mp4")
  await pipeline(
    Readable.fromWeb(stream),
    new Transform({
      transform(chunk, _, next) {
        hash.update(chunk)
        bytes += chunk.length
        next(null, chunk)
      },
    }),
    createWriteStream(file),
  )
  const elapsedMs = Math.round(performance.now() - start)
  const sha256 = hash.digest("hex")
  if (expected && sha256 !== expected) throw new Error("Fixture hash mismatch")
  const decode = process.env.VERIFY_DECODE === "true"
  if (decode) {
    const result = spawnSync(
      "ffmpeg",
      [
        "-nostdin",
        "-v",
        "error",
        "-xerror",
        "-i",
        file,
        ...(audioOnly ? ["-map", "0:a:0"] : ["-map", "0:v:0", "-map", "0:a:0?"]),
        "-f",
        "null",
        "-",
      ],
      { stdio: "inherit" },
    )
    if (result.error || result.status !== 0)
      throw new Error("Complete decode failed")
  }
  console.log(
    JSON.stringify({ delivery, status, metadataMs, bytes, sha256, headersMs, elapsedMs, decoded: decode }),
  )
} catch (e) {
  console.error(e.code ?? e.name, e.status ?? "", e.message)
  process.exitCode = 1
} finally {
  await rm(dir, { recursive: true, force: true })
}
