import { GotikClient } from "@gotik/sdk"
import { open, unlink } from "node:fs/promises"
import { Readable } from "node:stream"
import { pipeline } from "node:stream/promises"

const [url, output] = process.argv.slice(2)
if (!url || !output)
  throw new Error("Usage: node examples/stream-video.mjs POST_URL OUTPUT")
const client = new GotikClient({
  baseURL: process.env.GOTIK_API_URL ?? "http://localhost:8080",
  apiKey: process.env.API_KEY,
})
const controller = new AbortController()
process.once("SIGINT", () => controller.abort())
const file = await open(output, "wx")
try {
  const media = await client.streamVideo(url, { signal: controller.signal })
  await pipeline(Readable.fromWeb(media.stream), file.createWriteStream(), {
    signal: controller.signal,
  })
  console.log(output)
} catch (error) {
  await file.close()
  await unlink(output)
  throw error
} finally {
  await file.close()
}
