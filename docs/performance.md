# Verification measurements

## Fresh live web downloads

On November 28, 2026, `make live` started the integrated Go API locally and a separate Node 24.15.0 SDK process for each approved post. Each client streamed the full video to a temporary file, computed SHA-256, and ran FFmpeg through the complete video and available audio streams. Timing includes fresh lookup and transfer and excludes decode. Both requests returned HTTP 200 from the authenticated `/api/v1/stream/{token}` endpoint. Both digests match the earlier independent downloads.

| Post ID             | Complete bytes | Metadata headers | Stream headers | Last byte | SHA-256                                                            |
| ------------------- | -------------: | ------------: | ------------: | --------: | ------------------------------------------------------------------ |
| 7695877827912076565 |      1,029,594 |      1,680 ms | 1,806 ms | 1,932 ms | `467e8821b5577efc0b156e77262c2f10d7a740971a033ab5f8007672416f5c94` |
| 7711522598219189535 |      1,812,929 |      1,289 ms | 1,311 ms | 1,470 ms | `9de53122f1ff99cef10a60ddb58789e209eb61ea4804ba68cbf9f007bec98d7c` |

Each row is one observation from the repeat run with media track validation enabled. The live run covered video. Audio and slideshow delivery have deterministic fixture coverage. Independent mobile CDN extraction remains on the roadmap.


## Go benchmarks

Apple M5, macOS arm64, Go 1.26.2. The local stream test verifies the MP4 track and writes the 30,125-byte fixture to a discard sink. Three runs before and after reusing the 4 KiB lookahead reader with `sync.Pool` gave these medians. The reader releases its upstream body reference before returning to the pool.

| Stream implementation | Time/op | Heap bytes/op | Allocations/op |
| --- | ---: | ---: | ---: |
| Allocate reader per transfer | 1.691 µs | 5,467 | 55 |
| Reuse reader | 1.464 µs | 1,267 | 53 |

Allocated bytes fell 77%. Timings varied from 1.434 to 1.717 µs after the change. A discard sink measures validation and copying in memory. Network transfer and peak process memory require separate measurements.

The concurrent HTTP handler benchmark covers bearer authentication, rate-limiter bookkeeping, parsing a captured photo page and serializing the response. It uses an in-process response recorder and raises the rate limit for the benchmark. The following rates are aggregate throughput, calculated from the median of three runs with one worker per logical processor selected.

| Workers | Completed fixture requests/s | Heap bytes/request |
| ---: | ---: | ---: |
| 1 | 42,866 | 13,649 |
| 4 | 139,353 | 13,656 |
| 10 | 101,657 | 13,714 |

Four workers gave the highest throughput in this sample. Upstream traffic and socket I/O are excluded. An initial TCP load test exhausted local ephemeral ports and was discarded. The default service rate limit remains 10 metadata requests/s.

## Where to optimize next

In both live samples, roughly 87% of elapsed time passed before metadata headers arrived. The remaining time, including the separate stream request, was 252 ms and 181 ms. The metadata path includes both fetching the public page and an anonymous candidate verification budget of up to one second. Time those two stages separately across more approved posts before changing the probe deadline or production concurrency. The live samples do not establish a p95.

Run `make live` for authorized full downloads and `make bench` for fixture benchmarks. To reproduce the worker comparison from `apps/api`, run:

```sh
go test -run '^$' -bench '^BenchmarkPostHTTP$' -benchmem -cpu=1,4,10 -benchtime=500ms -count=3 ./internal/httpapi
```
