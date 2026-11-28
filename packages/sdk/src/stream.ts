import { GotikError } from "./error.js"

function validSignature(type: string, p: Uint8Array): boolean {
  const ascii = (offset: number, value: string) =>
    [...value].every((c, i) => p[offset + i] === c.charCodeAt(0))
  switch (type) {
    case "video/mp4":
    case "application/mp4":
    case "audio/mp4":
      return ascii(4, "ftyp")
    case "image/heic":
      return ascii(4, "ftyp") && (ascii(8, "heic") || ascii(8, "mif1"))
    case "image/avif":
      return (
        ascii(4, "ftyp") &&
        (ascii(8, "avif") || ascii(8, "avis") || ascii(8, "mif1"))
      )
    case "image/jpeg":
      return p[0] === 255 && p[1] === 216 && p[2] === 255
    case "image/png":
      return ascii(0, "\x89PNG\r\n\x1a\n")
    case "image/gif":
      return ascii(0, "GIF87a") || ascii(0, "GIF89a")
    case "image/webp":
      return ascii(0, "RIFF") && ascii(8, "WEBP")
    case "audio/wav":
      return ascii(0, "RIFF") && ascii(8, "WAVE")
    case "audio/ogg":
      return ascii(0, "OggS")
    case "audio/aac":
      return p[0] === 255 && (p[1]! & 0xf6) === 0xf0
    case "audio/mpeg":
      return ascii(0, "ID3") || (p[0] === 255 && (p[1]! & 0xe0) === 0xe0)
    default:
      return false
  }
}

// Hold only the signature until verified. A downstream read drives each subsequent read.
export function checkedStream(
  body: ReadableStream<Uint8Array>,
  type: string,
  size: number | undefined,
  signal: AbortSignal,
) {
  const reader = body.getReader()
  const prefix = new Uint8Array(16)
  let count = 0
  let detach = () => {}
  const invalid = () =>
    new GotikError("INVALID_MEDIA", "Incomplete or unexpected media body")
  return new ReadableStream<Uint8Array>(
    {
      start(controller) {
        const abort = () => {
          controller.error(signal.reason)
          void reader.cancel(signal.reason).catch(() => {})
        }
        signal.addEventListener("abort", abort, { once: true })
        detach = () => signal.removeEventListener("abort", abort)
        if (signal.aborted) abort()
      },
      async pull(controller) {
        try {
          for (;;) {
            const { value, done } = await reader.read()
            signal.throwIfAborted()
            if (done) {
              if (
                count < prefix.length ||
                (size !== undefined && count !== size)
              )
                throw invalid()
              detach()
              controller.close()
              return
            }
            const before = count
            count += value.byteLength
            if (size !== undefined && count > size) throw invalid()
            if (before >= prefix.length) {
              if (!value.length) continue
              controller.enqueue(value)
              return
            }
            const end = Math.min(prefix.length - before, value.length)
            prefix.set(value.subarray(0, end), before)
            if (count < prefix.length) continue
            if (!validSignature(type, prefix)) throw invalid()
            controller.enqueue(prefix)
            if (end < value.length) controller.enqueue(value.subarray(end))
            return
          }
        } catch (error) {
          detach()
          controller.error(error)
          await reader.cancel(error).catch(() => {})
        }
      },
      cancel(reason) {
        detach()
        return reader.cancel(reason)
      },
    },
    { highWaterMark: 0 },
  )
}
