# Custom DNS follow-up

`0066-dns-all-opcodes-transport.patch` closes the non-QUERY bypass left by
`0010-cage-proxy-egress.patch`. Apply it after the existing patch series, from
the Lima repository root. It updates `pkg/hostagent/dns/dns.go` and adds the
loopback-only transport regression test.

The follow-up was checked against the vendored Lima state in public
Claude-Cage commit `181d28f`; applying it produces the same Git-normalized
contents as this release's two vendored DNS files. No personal configuration
or machine-specific paths are needed.
