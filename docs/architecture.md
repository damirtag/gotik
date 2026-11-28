# Runtime and trust boundaries

The service runs as one process. Every metadata request resolves the submitted TikTok URL, fetches its public page, parses its embedded data and checks creator permission. The resolver, page request, and delivery grant share a new domain-scoped cookie jar. Transport connections and rate limiters are shared. Metadata, redirect mappings, negative results and media bytes are never cached or written to disk.

| Component           | Responsibility                                                                                                                                                          |
| ------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `internal/tiktok`   | Normalize posts and short links, enforce public-IP dialing and redirect rules, parse video/photo/audio metadata and creator signals, probe video candidates anonymously |
| `internal/httpapi`  | Check bearer credentials when configured, rate-limit metadata lookups and serialize post and error envelopes                                                          |
| `internal/delivery` | Select an available delivery mode, issue and expire grants, stream media and enforce transfer limits                                                                    |
| `packages/sdk`      | Consume the shared contract, acquire bytes or Web Streams, control cancellation, fail or renew expired references                                                       |
| `docs/openapi.json` | REST contract and source of generated TypeScript schema types                                                                                                           |

A direct video candidate must pass bounded structural probes without credentials. Optional video selection has a one-second budget. A first-party reference means the server can attempt delivery using its scoped session. Upstream authorization, freshness and availability are checked again at access time. Public metadata can succeed when any or all media capabilities are unavailable. All public posts are eligible by default. Explicit upstream download restrictions are enforced. Use a separate instance and key for each independent trust boundary.

First-party grants contain an exact allowlisted URL, an expiry, a media kind and filename, and a pointer to the upstream cookie jar. The client sees an opaque random token. The registry holds at most 4,096 live grants. Expired grants are rejected immediately and pruned periodically or when space is needed. Only grant state survives between requests. A restart discards it.

The upstream request carries the extraction session's domain-scoped cookies, a fixed User-Agent and TikTok referrer. Caller headers and credentials stay at the API. Allowed destinations and HTTPS redirects are checked before use, and DNS results are checked again when dialing. Upstream cookies, redirects and detailed diagnostics stay out of responses. Configure access logs and reverse proxies to redact tokens and signed URLs and to stream responses without buffering. Send the bearer key over TLS outside loopback.

Full video transfers validate the MP4 container and the video track as bytes pass through a bounded reader. The final byte is withheld until the container and length checks pass. Supported image types receive MIME, signature and length checks. HEAD provides headers. Partial GETs validate the returned byte interval and length. A 206 response cannot establish whole-file decodability. Downstream cancellation closes the upstream request. Failures after the status line abort the transfer. Complete decode is a separate integration check.

See the root environment example for configurable timeouts, concurrency and rate limits. Metadata fetches, optional probes and outstanding transfers have separate bounded work pools. Run a single replica while grant state is process-local.

Audio downloads go directly from TikTok to the consumer. The SDK’s `streamAudio` returns the CDN response as a Web Stream and `downloadAudio` reads it as bytes. Neither sends a gotik API key to TikTok.
