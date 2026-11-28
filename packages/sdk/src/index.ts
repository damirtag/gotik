import { GotikError } from "./error.js"
import { checkedStream } from "./stream.js"
export { GotikError } from "./error.js"
import type { components } from "./schema.js"

export type Post = components["schemas"]["Post"]
export type StreamReference = components["schemas"]["StreamReference"]
export type PostResponse = components["schemas"]["PostResponse"]
export type { components, paths } from "./schema.js"

export interface ClientOptions {
  baseURL: string
  apiKey?: string | undefined
  /** Milliseconds for an entire operation, including consuming its response. */
  timeout?: number
  maxDownloadBytes?: number
  imageConcurrency?: number
  fetch?: typeof fetch
}
export interface DownloadOptions {
  signal?: AbortSignal
  maxDownloadBytes?: number
}
export interface MediaInfo {
  postId: string
  kind: "video" | "image" | "audio"
  index?: number
  width?: number
  height?: number
  duration?: number
  contentType: string
  filename: string
}
export interface StreamDownload extends MediaInfo {
  stream: ReadableStream<Uint8Array>
  size?: number
}
export interface ByteDownload extends MediaInfo {
  bytes: Uint8Array
  size: number
}
export interface DownloadedPost {
  post: Post
  video?: ByteDownload
  images?: ByteDownload[]
  audio?: ByteDownload
}

type Kind = MediaInfo["kind"]
type Operation = {
  url: string
  signal: AbortSignal
  stop: AbortController
  post: Post
  refresh?: Promise<Post>
  remaining: number
}

function positive(value: number, name: string): number {
  if (!Number.isSafeInteger(value) || value <= 0)
    throw new RangeError(name + " must be a positive integer")
  return value
}

function signalFor(timeout: number, signal?: AbortSignal): AbortSignal {
  const timer = AbortSignal.timeout(timeout)
  return signal ? AbortSignal.any([timer, signal]) : timer
}

function mediaURL(raw: string): URL {
  let u: URL
  try {
    u = new URL(raw)
  } catch {
    throw new GotikError("INVALID_REFERENCE", "Invalid direct media URL")
  }
  const domains = [
    "tiktokcdn.com",
    "tiktokcdn-us.com",
    "tiktokcdn-eu.com",
    "tiktokv.com",
    "tiktokv.us",
    "tiktok.com",
  ]
  if (
    u.protocol !== "https:" ||
    u.username ||
    u.password ||
    u.port ||
    u.hash ||
    !domains.some((d) => u.hostname === d || u.hostname.endsWith("." + d))
  ) {
    throw new GotikError("INVALID_REFERENCE", "Unrecognized media origin")
  }
  return u
}

function info(post: Post, kind: Kind, index: number, type: string): MediaInfo {
  const media =
    kind === "video"
      ? post.video
      : kind === "image"
        ? post.images?.[index]
        : post.music
  const extensions: Record<string, string> = {
    "audio/mpeg": "mp3",
    "audio/mp4": "m4a",
    "image/jpeg": "jpg",
  }
  const extension = extensions[type] ?? type.split("/")[1]
  const name =
    kind === "video"
      ? post.id
      : kind === "image"
        ? post.id + "-" + (index + 1)
        : post.id + "-audio"
  const result: MediaInfo = {
    kind,
    postId: post.id,
    filename: name + "." + extension,
    contentType: type,
  }
  if (kind === "image") result.index = index
  if (media && "width" in media && media.width !== undefined)
    result.width = media.width
  if (media && "height" in media && media.height !== undefined)
    result.height = media.height
  if (media && "duration" in media && media.duration !== undefined)
    result.duration = media.duration
  return result
}

function streamAt(
  post: Post,
  kind: Kind,
  index: number,
): Exclude<StreamReference, { mode: "unavailable" }> {
  const reference =
    kind === "video"
      ? post.media.video
      : kind === "audio"
        ? post.media.audio
        : post.media.images?.[index]
  if (!reference)
    throw new GotikError(
      "MEDIA_UNAVAILABLE",
      "Post has no requested " + kind,
    )
  if (reference.mode === "unavailable")
    throw new GotikError("MEDIA_UNAVAILABLE", reference.reason)
  if (
    (reference.mode !== "stream" && reference.mode !== "direct") ||
    typeof reference.url !== "string" ||
    !Number.isFinite(Date.parse(reference.expires_at))
  ) {
    throw new GotikError("INVALID_REFERENCE", "Malformed media reference")
  }
  return reference
}

async function bytesOf(
  result: StreamDownload,
  op: Operation,
): Promise<ByteDownload> {
  const { stream, ...metadata } = result
  const reader = stream.getReader()
  const chunks: Uint8Array[] = []
  let length = 0
  try {
    if (result.size !== undefined && result.size > op.remaining)
      throw new GotikError("SIZE_LIMIT", "Download exceeds the byte limit")
    for (;;) {
      const { value, done } = await reader.read()
      if (done) break
      if (value.byteLength > op.remaining)
        throw new GotikError(
          "SIZE_LIMIT",
          "Download exceeds the byte limit",
        )
      op.remaining -= value.byteLength
      chunks.push(value)
      length += value.byteLength
    }
  } catch (error) {
    await reader.cancel(error).catch(() => {})
    throw error
  } finally {
    reader.releaseLock()
  }
  if (!length || (result.size !== undefined && length !== result.size))
    throw new GotikError("INVALID_MEDIA", "Incomplete response body")
  const bytes = new Uint8Array(length)
  let offset = 0
  for (const chunk of chunks) {
    bytes.set(chunk, offset)
    offset += chunk.byteLength
  }
  return { ...metadata, bytes, size: length }
}

export class GotikClient {
  private readonly origin: URL
  private readonly key: string | undefined
  private readonly timeout: number
  private readonly maxBytes: number
  private readonly concurrency: number
  private readonly send: typeof fetch

  constructor(options: ClientOptions) {
    this.origin = new URL(options.baseURL)
    const loopback = ["localhost", "127.0.0.1", "[::1]"].includes(
      this.origin.hostname,
    )
    if (
      (this.origin.protocol !== "https:" &&
        !(loopback && this.origin.protocol === "http:")) ||
      this.origin.username ||
      this.origin.password ||
      this.origin.search ||
      this.origin.hash ||
      this.origin.pathname !== "/"
    ) {
      throw new TypeError(
        "baseURL must be an HTTPS API origin or an HTTP loopback origin",
      )
    }
    this.key = options.apiKey?.trim() ? options.apiKey : undefined
    this.timeout = positive(options.timeout ?? 120_000, "timeout")
    this.maxBytes = positive(
      options.maxDownloadBytes ?? 64 * 1024 * 1024,
      "maxDownloadBytes",
    )
    this.concurrency = positive(
      options.imageConcurrency ?? 3,
      "imageConcurrency",
    )
    this.send = options.fetch ?? globalThis.fetch.bind(globalThis)
  }

  private async request(
    url: URL,
    firstParty: boolean,
    signal: AbortSignal,
  ): Promise<Response> {
    for (let attempt = 0; ; attempt++) {
      signal.throwIfAborted()
      const res = await this.send(url, {
        method: "GET",
        signal,
        credentials: "omit",
        cache: "no-store",
        referrerPolicy: "no-referrer",
        redirect: "error",
        headers: firstParty && this.key ? { Authorization: "Bearer " + this.key } : {},
      }).catch(() => {
        signal.throwIfAborted()
        throw new GotikError(
          "NETWORK_ERROR",
          "Could not reach the media or API origin",
        )
      })
      if (res.status === 200) return res
      // Retry once before consuming media bytes. Honor explicit upstream backoff.
      if (
        !attempt &&
        [503, 504].includes(res.status) &&
        !res.headers.has("Retry-After")
      ) {
        await res.body?.cancel()
        continue
      }
      let code = "HTTP_" + res.status,
        message = "Request failed with HTTP " + res.status
      if (
        firstParty &&
        res.headers.get("Content-Type")?.startsWith("application/json")
      ) {
        const data = await res.json().catch(() => null)
        if (typeof data?.error?.code === "string") code = data.error.code
        if (typeof data?.error?.message === "string")
          message = data.error.message
      } else await res.body?.cancel()
      throw new GotikError(code, message, res.status)
    }
  }

  private async lookup(url: string, signal: AbortSignal): Promise<Post> {
    const endpoint = new URL("/api/v1/post", this.origin)
    endpoint.searchParams.set("url", url)
    const res = await this.request(endpoint, true, signal)
    const payload: PostResponse = await res.json().catch(() => {
      signal.throwIfAborted()
      throw new GotikError(
        "INVALID_RESPONSE",
        "Expected a JSON post envelope",
      )
    })
    if (
      !payload?.success ||
      typeof payload.data?.id !== "string" ||
      !/^\d{1,20}$/.test(payload.data.id) ||
      !payload.data.media ||
      !["video", "photo"].includes(payload.data.type)
    )
      throw new GotikError("INVALID_RESPONSE", "Invalid post envelope")
    return payload.data
  }

  getPost(
    url: string,
    options: Pick<DownloadOptions, "signal"> = {},
  ): Promise<Post> {
    return this.lookup(url, signalFor(this.timeout, options.signal))
  }

  private async operation(
    url: string,
    options: DownloadOptions,
  ): Promise<Operation> {
    const stop = new AbortController()
    const signal = AbortSignal.any([
      stop.signal,
      signalFor(this.timeout, options.signal),
    ])
    const remaining = positive(
      options.maxDownloadBytes ?? this.maxBytes,
      "maxDownloadBytes",
    )
    const post = await this.lookup(url, signal)
    return { url, post, stop, signal, remaining }
  }

  private async refresh(op: Operation): Promise<Post> {
    op.refresh ??= this.lookup(op.url, op.signal).then((post) => {
      if (post.id !== op.post.id || post.type !== op.post.type)
        throw new GotikError("POST_CHANGED", "Post changed during renewal")
      return post
    })
    return op.refresh
  }

  private async open(
    op: Operation,
    kind: Kind,
    index = 0,
  ): Promise<StreamDownload> {
    let post = op.refresh ? await op.refresh : op.post
    for (let round = 0; ; round++) {
      const reference = streamAt(post, kind, index)
      const expired = Date.parse(reference.expires_at) <= Date.now()
      let res: Response
      try {
        if (expired)
          throw new GotikError(
            "STREAM_EXPIRED",
            "Media reference expired",
            410,
          )
        if (kind === "audio" && reference.mode !== "direct")
          throw new GotikError("INVALID_REFERENCE", "Expected a direct TikTok audio URL")
        if (reference.mode === "stream") {
          res = await this.fromStream(reference.url, op.signal)
        } else {
          try {
            res = await this.request(mediaURL(reference.url), false, op.signal)
          } catch (error) {
            // A transport/CORS failure may use the same-origin reference.
            if (
              !(error instanceof GotikError) ||
              error.code !== "NETWORK_ERROR" ||
              kind === "audio" ||
              !reference.stream_url
            )
              throw error
            res = await this.fromStream(reference.stream_url, op.signal)
          }
        }
      } catch (error) {
        if (
          round ||
          !(error instanceof GotikError) ||
          error.code !== "STREAM_EXPIRED"
        )
          throw error
        post = await this.refresh(op)
        continue
      }
      const type = (res.headers.get("Content-Type") ?? "")
        .split(";")[0]!
        .trim()
        .toLowerCase()
      const contentType =
        type === "application/octet-stream" && kind === "video"
          ? "video/mp4"
          : kind === "audio" && type === "audio/x-m4a" ? "audio/mp4" : type
      const validTypes = {
        video: ["video/mp4", "application/mp4"],
        image: [
          "image/jpeg",
          "image/png",
          "image/webp",
          "image/gif",
          "image/heic",
          "image/avif",
        ],
        audio: [
          "audio/mpeg",
          "audio/mp4",
          "audio/aac",
          "audio/ogg",
          "audio/wav",
        ],
      }
      if (
        !res.body ||
        !validTypes[kind].includes(contentType) ||
        res.headers.has("Content-Range")
      ) {
        await res.body?.cancel()
        throw new GotikError("INVALID_MEDIA", "Unexpected media response")
      }
      const length = res.headers.get("Content-Length")
      const size =
        length !== null &&
        !res.headers.has("Content-Encoding") &&
        /^\d+$/.test(length)
          ? Number(length)
          : undefined
      const stream = checkedStream(res.body, contentType, size, op.signal)
      const result: StreamDownload = {
        ...info(post, kind, index, contentType),
        stream,
      }
      if (size !== undefined) result.size = size
      return result
    }
  }

  private fromStream(path: string, signal: AbortSignal): Promise<Response> {
    if (!/^\/api\/v1\/stream\/[a-zA-Z0-9_-]+$/.test(path))
      throw new GotikError(
        "INVALID_REFERENCE",
        "Invalid first-party stream path",
      )
    return this.request(new URL(path, this.origin), true, signal)
  }

  async streamVideo(
    url: string,
    options: Pick<DownloadOptions, "signal"> = {},
  ) {
    return this.open(await this.operation(url, options), "video")
  }
  async streamAudio(
    url: string,
    options: Pick<DownloadOptions, "signal"> = {},
  ) {
    return this.open(await this.operation(url, options), "audio")
  }
  async streamImage(
    url: string,
    index: number,
    options: Pick<DownloadOptions, "signal"> = {},
  ) {
    if (!Number.isSafeInteger(index) || index < 0)
      throw new RangeError("index must be a non-negative integer")
    return this.open(await this.operation(url, options), "image", index)
  }

  private async read(op: Operation, kind: Kind, index = 0) {
    return bytesOf(await this.open(op, kind, index), op)
  }
  async downloadVideo(url: string, options: DownloadOptions = {}) {
    return this.read(await this.operation(url, options), "video")
  }
  async downloadAudio(url: string, options: DownloadOptions = {}) {
    return this.read(await this.operation(url, options), "audio")
  }

  private async images(op: Operation): Promise<ByteDownload[]> {
    const count = op.post.media.images?.length ?? 0
    if (!count)
      throw new GotikError("MEDIA_UNAVAILABLE", "Post has no images")
    const output = new Array<ByteDownload>(count)
    let next = 0
    const worker = async () => {
      while (next < count) {
        op.signal.throwIfAborted()
        const index = next++
        output[index] = await this.read(op, "image", index)
      }
    }
    try {
      await Promise.all(
        Array.from({ length: Math.min(this.concurrency, count) }, worker),
      )
    } catch (error) {
      op.stop.abort(error)
      throw error
    }
    return output
  }
  async downloadImages(url: string, options: DownloadOptions = {}) {
    return this.images(await this.operation(url, options))
  }
  async downloadPost(
    url: string,
    options: DownloadOptions = {},
  ): Promise<DownloadedPost> {
    const op = await this.operation(url, options)
    const result: DownloadedPost = { post: op.post }
    if (op.post.type === "photo") result.images = await this.images(op)
    else result.video = await this.read(op, "video")
    if (op.post.media.audio && op.post.media.audio.mode !== "unavailable")
      result.audio = await this.read(op, "audio")
    return result
  }
}
