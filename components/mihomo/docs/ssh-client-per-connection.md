# Experimental SSH transport isolation

Local validation status (2026-12-08): `isolated-ssh.1` was enabled for a limited,
reversible trial in the validated environment. This source checkout still keeps
shared mode as the default; uploading or building it does not activate a user's
node configuration. The Go implementation is unchanged from the reviewed
experiment. See the repository's `docs/validation.md` for the bounded results.
Three paired P-I-P measurements support a controlled trial, not a guarantee of
global stability. The later acceptance had 57/58 successful HTTPS probes, with
one residual guest connection timeout.
Idle requests showed about one extra second of latency, consistent with extra
connection setup; handshake time was not separately measured. The isolated
path also timed out once at a transition in the first round.

This local build adds an opt-in mode to the SSH outbound adapter. Each forwarded
TCP connection gets its own authenticated SSH transport. A stalled transport
therefore does not also carry a different forwarded connection's packets.
The default remains the upstream shared SSH client.

Enable on an SSH proxy with `client-per-connection: true`, or set
`MIHOMO_SSH_CLIENT_PER_CONNECTION=1` in the environment of this Mihomo process.
The environment option enables it for all SSH adapters in that process. Prefer
per-proxy configuration when the application can preserve that field.

The original dialer, interface/routing options, credentials, host-key callback
and requested destination are reused. There is no direct-connection fallback.
No new listener, controller API or credentials are introduced.

At most four private SSH handshakes run concurrently per adapter. Authenticated
connections release their handshake slot, so four is not an active-connection
limit. Queued requests respect cancellation. Closing an adapter cancels pending
requests and closes all its private transports, including sockets returned late
by a dialer. Closing one forwarded stream closes only its own transport. A write
half-close sends channel EOF and keeps the receive side available.

This trades connection setup overhead and additional server SSH processes for
isolation. It does not correct packet loss, mobile-network congestion, insufficient
bandwidth or a remote application outage. Server SSH admission limits also still
apply. Compare ordinary and loaded traffic using the same endpoint before
enabling it for a workload. This is a local experimental change based on Mihomo
v1.19.34, not an official upstream release.

Run the loopback tests with `go test ./adapter/outbound -run TestSSH -count=1`.
The tests use ephemeral loopback listeners and generated test host keys; they do
not contact a real proxy server or require production credentials.
