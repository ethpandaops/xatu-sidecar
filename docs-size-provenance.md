# Decoded gossip message sizes

This converter preserves optional `message_size_provenance` on decoded blocks,
aggregates and execution payload envelopes. It forwards the existing
`message_size` unchanged. Missing fields remain absent; zero remains measured zero.

Example cache hit:

```json
{"message_size":20,"message_size_provenance":{"compressed_bytes":20,"uncompressed_bytes":100,"source":"snappy_cache"}}
```

Example cache miss:

```json
{"message_size":100,"message_size_provenance":{"uncompressed_bytes":100,"source":"decompressed_fallback"}}
```

The lengths describe Snappy payload bytes and decompressed SSZ payload bytes,
respectively, excluding RPC/protobuf/transport framing. The producer's existing
cache associates compressed size by topic and decompressed content; this is not
copy-specific wire traffic. Legacy JSON without provenance produces no new
metadata, rather than an invented compressed length.

Dependency: [Xatu #1007](https://github.com/ethpandaops/xatu/pull/1007), pinned temporarily to published fork commit `677b781187f5`.

Deploy the Xatu schema/writer/query changes before new sidecar producers. After
Xatu merges, replace the temporary fork dependency with its canonical published
commit, test and release the sidecar. Dimhouse must pin that actual release; its
currently released v0.1.2 library cannot forward these fields. No raw timestamp
change is required. Sidecar tests exercise JSON → conversion → protobuf round
trips for all three event types and cache-hit/miss/zero/legacy cases.
