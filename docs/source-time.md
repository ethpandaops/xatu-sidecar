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

This local branch depends on Xatu shared-contract commit `46d6e698a8ee` (based on
open query fidelity #1001), represented by the go.mod pseudo-version. It has not
been pushed or released. For local validation place the isolated `xatu` and
`xatu-sidecar` clones under one directory with this `go.work`:

```
go 1.26.11
use (
 ./xatu
 ./xatu-sidecar
)
replace github.com/ethpandaops/xatu v1.33.2-0.20261201190351-46d6e698a8ee => ./xatu
```

Then run `go test -race ./...` and `go build -buildmode=c-shared -o
../lib/libxatu.dylib .` (use `.so` on Linux). A future published dependency/release
must make the source commit and module checksum available; no remote publication
was performed here. Do not publish a binary built from old v0.1.1 expecting this
new metadata.

Install Xatu schema/consumer support before enabling producers. Use original plus
exact-corrected ClickHouse columns or the typed query `*_unix_nano` companions for
paired analysis. Chrony accuracy improvement is an experiment, not a property
established by this preservation change.
