# streampoint.farmer Kick worker

`src/api.rs` and `src/watcher.rs` derive from jakeayy/kick-level-farm 0.2.1,
commit `89c1027f99df9cd6fcb96270990dd4ec4dd55e7b` (GPL-3.0-only).
The API retry handler additionally respects Retry-After. TLS uses Mozilla webpki
roots with explicit HTTP/2 and HTTP/1.1 ALPN for Android compatibility. The stdin/stdout supervisor is adapted for standalone use. Distribute this source, Cargo.lock, and LICENSE with built executables.

Build with `cargo build --release --locked`. The worker accepts bounded JSON
lines on stdin and emits public JSON observations on stdout. No token is written
to disk, arguments, or logs. Closing stdin stops the worker. There is no logging
subscriber for the upstream transport, so signed URLs cannot enter output.

The first line contains action `inspect`, `verify`, or `start`, the session token, expected
login, and optional expected userId. Start additionally supplies channels (1-8),
pointsInterval (60-3600), lookupInterval (300-86400), and noGainSeconds (1800).
`inspect` verifies the session without an expected login, emits identity and exits. State observations include cumulative `watchEvents` and current `tracking`; tracking clears when the socket closes.
Later lines accept `stop`, `lookup`, or `configure`. Up to three live channels are allocated for this limit test. Each must demonstrate fresh gains separately; a successful watch send is not proof of point credit. Each stream has its own 30-minute no-gain pause. No claims, betting, drops, chat, or followed-channel expansion run.

Reward IPC actions `reward-read` and `reward-redeem` use HTTP without starting a watch socket. A redemption emits `reward-ready`, waits for parent authorization carrying the durable transaction ID, then rechecks the quote and sends exactly one POST. Missing delivery acknowledgement is uncertain and must not be retried automatically. Credentials remain on stdin; reward responses contain no session token.
