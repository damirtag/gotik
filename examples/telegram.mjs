// Send one authorized video to the chat selected by the bot operator.
import { GotikClient } from "@gotik/sdk"

const [url] = process.argv.slice(2)
const { TELEGRAM_BOT_TOKEN, TELEGRAM_CHAT_ID, API_KEY } = process.env
if (!url || !TELEGRAM_BOT_TOKEN || !TELEGRAM_CHAT_ID) {
  throw new Error(
    "Set TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID and supply one post URL",
  )
}
const client = new GotikClient({
  baseURL: process.env.GOTIK_API_URL ?? "http://localhost:8080",
  apiKey: API_KEY,
  maxDownloadBytes: 20 * 1024 * 1024,
})
const video = await client.downloadVideo(url)
const form = new FormData()
form.set("chat_id", TELEGRAM_CHAT_ID)
form.set(
  "video",
  new Blob([video.bytes], { type: video.contentType }),
  video.filename,
)
const response = await fetch(
  "https://api.telegram.org/bot" + TELEGRAM_BOT_TOKEN + "/sendVideo",
  {
    method: "POST",
    redirect: "error",
    body: form,
    signal: AbortSignal.timeout(60_000),
  },
)
const result = await response.json()
if (!response.ok || !result.ok)
  throw new Error("Telegram rejected the upload (HTTP " + response.status + ")")
console.log("Sent message", result.result.message_id)
