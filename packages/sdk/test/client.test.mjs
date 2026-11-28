import test from "node:test"
import assert from "node:assert/strict"
import { readFile } from "node:fs/promises"
import { setTimeout as wait } from "node:timers/promises"
import { GotikClient, GotikError } from "../dist/index.js"

const mp4 = await readFile(
  new URL("../../../apps/api/testdata/delivery.mp4", import.meta.url),
)
const input = "https://www.tiktok.com/@fixture/video/123"
const audio = Buffer.from("ID3fixture-audio-data")
const image = (i) =>
  Buffer.concat([Buffer.from([255, 216, 255]), Buffer.alloc(16, i)])
const path = (token) => "/api/v1/stream/" + token
const stream = (token) => ({
  mode: "stream",
  url: path(token),
  expires_at: "2099-01-01T00:00:00Z",
})
const directAudio = { mode: "direct", url: "https://v16.tiktokcdn.com/music?sig=A%2Bb&v=1", expires_at: stream("a").expires_at }
const video = {
  id: "123",
  type: "video",
  video: { width: 160, duration: 2 },
  media: { video: stream("v"), audio: directAudio },
}
const photo = {
  id: "124",
  type: "photo",
  media: {
    images: [stream("0"), stream("1"), stream("2")],
    audio: directAudio,
  },
}
const failure = (status, code) =>
  Response.json({ success: false, error: { code, message: code } }, { status })
const media = (bytes, type, headers = {}) =>
  new Response(bytes, { headers: { "Content-Type": type, ...headers } })
const code = (value) => (e) => e instanceof GotikError && e.code === value
function fixture(
  post = video,
  serve = (url) =>
    url.href === directAudio.url
      ? media(audio, "audio/mpeg")
      : media(mp4, "video/mp4"),
  options = {},
) {
  const calls = []
  const client = new GotikClient({
    baseURL: "http://localhost",
    apiKey: "test-key",
    ...options,
    fetch: async (url, init) => {
      calls.push(url.pathname)
      assert.equal(
        init.headers.Authorization,
        url.origin === "http://localhost" ? "Bearer test-key" : undefined,
      )
      assert.equal(init.redirect, "error")
      if (url.pathname === "/api/v1/post") {
        assert.equal(url.searchParams.get("url"), input)
        return Response.json({
          success: true,
          data: typeof post === "function" ? post() : post,
          meta: { cached: false, latency_ms: 1 },
        })
      }
      return serve(url, init)
    },
  })
  return { client, calls }
}
test("fresh metadata, complete video bytes, streaming, audio and downloadPost", async () => {
  const { client, calls } = fixture()
  assert.deepEqual(await client.getPost(input), video)
  assert.deepEqual(await client.getPost(input), video)
  const clip = await client.downloadVideo(input)
  assert.deepEqual(Buffer.from(clip.bytes), mp4)
  assert.equal(clip.filename, "123.mp4")
  assert.equal(clip.size, mp4.length)
  assert.equal(clip.width, 160)
  const opened = await client.streamVideo(input)
  assert.deepEqual(
    Buffer.from(await new Response(opened.stream).arrayBuffer()),
    mp4,
  )
  assert.equal((await client.downloadAudio(input)).filename, "123-audio.mp3")
  assert.deepEqual(
    Buffer.from(
      await new Response(
        (await client.streamAudio(input)).stream,
      ).arrayBuffer(),
    ),
    audio,
  )
  const downloaded = await client.downloadPost(input)
  assert.deepEqual(Buffer.from(downloaded.audio.bytes), audio)
  assert.equal(downloaded.video.size, mp4.length)
  assert.equal(calls.filter((p) => p === "/api/v1/post").length, 7)
})
test("optional API key leaves metadata and stream requests without Authorization", async () => {
  for (const options of [{}, { apiKey: "" }]) {
    const calls = []
    const client = new GotikClient({
      baseURL: "http://localhost",
      ...options,
      async fetch(url, init) {
        assert.equal(new Headers(init.headers).has("Authorization"), false)
        calls.push(url.pathname)
        return url.pathname === "/api/v1/post"
          ? Response.json({ success: true, data: video })
          : media(mp4, "video/mp4")
      },
    })
    assert.deepEqual(Buffer.from((await client.downloadVideo(input)).bytes), mp4)
    assert.deepEqual(calls, ["/api/v1/post", path("v")])
  }
})
test("a missing API key preserves the service's typed unauthorized error", async () => {
  const client = new GotikClient({
    baseURL: "http://localhost",
    fetch: async () => failure(401, "UNAUTHORIZED"),
  })
  await assert.rejects(client.getPost(input), (error) =>
    code("UNAUTHORIZED")(error) && error.status === 401,
  )
})
test("ordered slides, bounded concurrency and shared byte budget", async () => {
  let active = 0,
    peak = 0
  const { client } = fixture(
    photo,
    async (url) => {
      const i = Number(url.pathname.split("/").pop())
      active++
      peak = Math.max(peak, active)
      await wait(i === 0 ? 15 : 2)
      active--
      return media(image(i), "image/jpeg")
    },
    { imageConcurrency: 2 },
  )
  const slides = await client.downloadImages(input)
  assert.equal(peak, 2)
  assert.deepEqual(
    slides.map((s) => [s.index, s.bytes.at(-1), s.filename]),
    [
      [0, 0, "124-1.jpg"],
      [1, 1, "124-2.jpg"],
      [2, 2, "124-3.jpg"],
    ],
  )
  assert.deepEqual(
    Buffer.from(
      await new Response(
        (await client.streamImage(input, 2)).stream,
      ).arrayBuffer(),
    ),
    image(2),
  )
  await assert.rejects(
    client.downloadImages(input, { maxDownloadBytes: image(0).length * 2 }),
    code("SIZE_LIMIT"),
  )
  await assert.rejects(client.streamImage(input, -1), RangeError)
})
test("one renewal across concurrent expired assets, both local and server expiry", async () => {
  for (const local of [false, true]) {
    let lookups = 0
    const post = () => {
      lookups++
      const images = photo.media.images.map((_, i) => {
        if (lookups > 1) return stream(String(i))
        const old = stream("old" + i)
        if (local) old.expires_at = "2000-01-01T00:00:00Z"
        return old
      })
      return { ...photo, media: { images } }
    }
    const { client } = fixture(post, (url) =>
      url.pathname.includes("old")
        ? failure(410, "STREAM_EXPIRED")
        : media(image(1), "image/jpeg"),
    )
    assert.equal((await client.downloadImages(input)).length, 3)
    assert.equal(lookups, 2)
  }
})
test("transient retry, explicit backoff, access denial and unavailable metadata", async () => {
  for (const [status, header, count] of [
    [401, false, 1],
    [403, false, 1],
    [429, false, 1],
    [502, false, 1],
    [503, true, 1],
    [503, false, 2],
    [504, false, 2],
  ]) {
    let n = 0
    const { client } = fixture(video, () => {
      n++
      const r = failure(status, "EXAMPLE")
      if (header) r.headers.set("Retry-After", "1")
      return r
    })
    await assert.rejects(client.downloadVideo(input), code("EXAMPLE"))
    assert.equal(n, count)
  }
  const { client, calls } = fixture({
    ...video,
    media: { video: { mode: "unavailable", reason: "download_permission" } },
  })
  await assert.rejects(client.downloadVideo(input), code("MEDIA_UNAVAILABLE"))
  assert.equal(calls.length, 1)
})
test("rejects invalid media, truncated body and oversized buffered downloads", async () => {
  for (const response of [
    () => media(mp4, "text/html"),
    () => media("denial masquerading as a video", "video/mp4"),
    () => media(mp4, "video/mp4", { "Content-Length": String(mp4.length + 1) }),
    () => media(mp4, "video/mp4", { "Content-Range": "bytes 0-15/16" }),
  ]) {
    await assert.rejects(
      fixture(video, response).client.downloadVideo(input),
      code("INVALID_MEDIA"),
    )
  }
  for (const headers of [{}, { "Content-Length": String(mp4.length) }]) {
    const { client } = fixture(video, () => media(mp4, "video/mp4", headers))
    await assert.rejects(
      client.downloadVideo(input, { maxDownloadBytes: 20 }),
      code("SIZE_LIMIT"),
    )
  }
})
test("streams on demand, preserves split signatures, forwards cancellation and deadlines", async () => {
  let reads = 0,
    canceled = false
  const { client } = fixture(video, () =>
    media(
      new ReadableStream(
        {
          pull(c) {
            reads++
            c.enqueue(
              reads === 1
                ? mp4.subarray(0, 4)
                : reads === 2
                  ? mp4.subarray(4, 32)
                  : mp4,
            )
          },
          cancel() {
            canceled = true
          },
        },
        { highWaterMark: 0 },
      ),
      "video/mp4",
    ),
  )
  const ac = new AbortController()
  const { stream: body } = await client.streamVideo(input, {
    signal: ac.signal,
  })
  assert.equal(reads, 0)
  const reader = body.getReader()
  assert.deepEqual(
    Buffer.from((await reader.read()).value),
    mp4.subarray(0, 16),
  )
  assert.equal(reads, 2)
  ac.abort()
  await assert.rejects(reader.read(), { name: "AbortError" })
  assert.equal(canceled, true)
  const stalled = fixture(
    video,
    () => media(new ReadableStream({}), "video/mp4"),
    { timeout: 15 },
  )
  const keepAlive = wait(40)
  await assert.rejects(stalled.client.downloadVideo(input), {
    name: "TimeoutError",
  })
  await keepAlive
})
test("direct links receive no key, transport failure uses a vetted first-party fallback", async () => {
  const direct = {
    ...video,
    media: {
      video: {
        ...stream("v"),
        mode: "direct",
        url: "https://v16.tiktokcdn.com/signed",
        stream_url: path("v"),
      },
    },
  }
  const { client, calls } = fixture(direct, (url) => {
    if (url.hostname !== "localhost") throw new TypeError("transport failure")
    return media(mp4, "video/mp4")
  })
  assert.equal((await client.downloadVideo(input)).size, mp4.length)
  assert.equal(calls.at(-1), path("v"))
  const denied = fixture(direct, () => failure(403, "private"))
  await assert.rejects(denied.client.downloadVideo(input), code("HTTP_403"))
  assert.equal(denied.calls.length, 2)
  for (const ref of [
    { ...stream("v"), url: "//other.example/api/v1/stream/v" },
    { ...direct.media.video, url: "https://evil.example/v" },
  ]) {
    await assert.rejects(
      fixture({ ...video, media: { video: ref } }).client.downloadVideo(input),
      code("INVALID_REFERENCE"),
    )
  }
})
test("invalid metadata, invalid expiry and network failures have typed errors", async () => {
  await assert.rejects(
    fixture({ ...video, id: "../escape" }).client.getPost(input),
    code("INVALID_RESPONSE"),
  )
  const expired = { ...stream("v"), expires_at: "not-a-date" }
  await assert.rejects(
    fixture({ ...video, media: { video: expired } }).client.downloadVideo(
      input,
    ),
    code("INVALID_REFERENCE"),
  )
  await assert.rejects(
    fixture(video, () => {
      throw new TypeError("connection failed")
    }).client.downloadVideo(input),
    code("NETWORK_ERROR"),
  )
})

test("audio rejects a proxy reference and never tries a proxy on CDN failure", async () => {
  const legacy = fixture({...video, media:{audio:stream("a")}})
  await assert.rejects(legacy.client.downloadAudio(input),code("INVALID_REFERENCE"))
  assert.deepEqual(legacy.calls, ["/api/v1/post"])
  const broken = fixture({...video, media:{audio:{...directAudio, stream_url:path("fallback")}}}, () => {
    throw new TypeError("connection failed")
  })
  await assert.rejects(broken.client.streamAudio(input),code("NETWORK_ERROR"))
  assert.deepEqual(broken.calls, ["/api/v1/post", "/music"])
})
