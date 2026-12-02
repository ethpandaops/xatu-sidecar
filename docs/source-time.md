# Preserving the source timestamp

Every handled gossip/partial event preserves the optional original integer
`timestamp_ms`, before the existing sidecar NTP correction, in
`Event.source_time`. Existing `Event.date_time` and unsigned drift metadata keep
their meaning. The exact signed applied adjustment can be recovered by subtracting
the two protobuf timestamps. A zero adjustment does not establish sample freshness
or the availability of an NTP estimate.

The input representation remains **milliseconds**. This patch does not reconstruct
nanoseconds already discarded by a producer. Missing/null input is not labeled a
raw epoch-zero timestamp; explicit zero is preserved. Unknown producer identity
is not inferred from sidecar collector identity.

The optional additive processor config is:

```yaml
sourceClock:
  basis: system_wall       # or external_unknown / derived; omission is unknown
  sameProcess: true        # explicit embedding assertion, not a default
  hostId: actual-vm-host   # optional; must map to the originating host's Chrony
  capture: dimhouse.event_timestamp_ms
```

With `sameProcess: true`, the handler UUID supplies a producer-instance identity
within the process lifetime and a `process:<uuid>` clock mapping ID. Without this
assertion, an external producer may explicitly provide `clockId`, `processId` and
`hostId`; absent values stay unknown. Never use a remote collector host as the
source. Config is immutable after initialization. `system_wall` is an assertion
of unadjusted source wall time; do not use it for already corrected timestamps.

Old configs remain valid and preserve the input as `external_unknown`. Old
Dimhouse builds do not automatically acquire a proven source clock. A new
Dimhouse embedding adds the declaration through existing Init JSON; the C ABI and
event payload fields are unchanged. Rust's batch queue remains bounded and this
patch adds no network requests, sample-history service or duty-path waits. The Go
export path reads the optional timestamp header and copies a small immutable
source descriptor into each exported event.

This branch depends on [Xatu source-time preservation #1003](https://github.com/ethpandaops/xatu/pull/1003),
including the merged size provenance contract from #1007. `go.mod` pins the
published source commit
[`acd11234bbd8`](https://github.com/ethDreamer/xatu/commit/acd11234bbd8878d9996da80d8940eab20c2e6b1)
through a temporary public-fork replacement, with checksums in `go.sum`. The
upstream module path cannot resolve this unmerged fork revision yet. After #1003
lands, replace this temporary pin with the canonical merged/released version.
A local workspace override is not required for reproduction.

Run `GOWORK=off go test -race ./...` and build the shared library with:

```sh
GOWORK=off go build -buildmode=c-shared -o libxatu.dylib .
```

Use `libxatu.so` on Linux. Build from a pinned sidecar source revision containing
this change, or use a future real sidecar release that includes it. Released
v0.1.3 forwards size provenance but does not emit source timestamp metadata.
Publishing this PR does not publish a shared library release or deploy an image.

Install Xatu schema/consumer support before enabling producers. Use original plus
exact-corrected ClickHouse columns or the typed query `*_unix_nano` companions for
paired analysis. Chrony accuracy improvement is an experiment, not a property
established by this preservation change.
