import { GotikClient } from "@gotik/sdk"
import { mkdir, writeFile } from "node:fs/promises"
import { join } from "node:path"

const [url, directory] = process.argv.slice(2)
if (!url || !directory)
  throw new Error("Usage: node examples/download-media.mjs POST_URL DIRECTORY")
const client = new GotikClient({
  baseURL: process.env.GOTIK_API_URL ?? "http://localhost:8080",
  apiKey: process.env.API_KEY,
  maxDownloadBytes: 32 * 1024 * 1024,
  imageConcurrency: 2,
})
const result = await client.downloadPost(url)
await mkdir(directory, { recursive: true })
const files = result.images ?? (result.video ? [result.video] : [])
if (result.audio) files.push(result.audio)
for (const asset of files) {
  await writeFile(join(directory, asset.filename), asset.bytes, { flag: "wx" })
  console.log(asset.filename, asset.contentType, asset.size)
}
