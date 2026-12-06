# Cloudflare TCP controller

An administrator-run command pins the embedded CO-RE `tcp_congestion_ops` implementation in bpffs. A separate systemd oneshot updates the expiring pressure map. The ordinary privileged service retains only CAP_NET_ADMIN. It never changes the system default congestion algorithm.
The server identifies active CF relay UDP sockets; the helper resolves those
ports against authenticated WireGuard peer endpoints. Only corresponding owned
WireGuard IPv4 host routes select `fncpn_cf`. Route changes terminate matching
NAS-local TCP sockets, so fresh sockets use the selected policy. Exiting CF
removes the route policy. Recovery removes stale owned routes and sockets.

The initial supported kernel contract is Linux 6.10+ with BTF, BPF struct_ops,
TCP congestion-control struct_ops and privileged BPF loading. Unsupported
kernels or denied loading cause the manual command to fail. The tunnel uses the system algorithm when the expected pinned program is unavailable.
Actual compatibility must be verified on each supported fnOS kernel. The embedded
object is little-endian and shared by Linux AMD64/ARM64; target field offsets are
resolved from the running kernel BTF.

Rebuild after changing C source:

```sh
BPF_CLANG=/path/to/llvm/bin/clang scripts/build-cloudflare-tcp.sh
```

Keep the object and source in the same commit. Build/release checks must verify
the object matches its sources. NAS installation/runtime requires no compiler,
headers, bpftool or downloads. The BPF source is GPL-2.0-only to use kernel BPF
helpers; the Go loader uses the repository license.

Baseline input ranges: 64 KiB–32 MiB, 1–1000 Mbps. Dynamic per-socket targets
are bounded by 64 MiB and 2000 Mbps. These are engineering resource limits,
not measured throughput promises. Baseline targets do not override TCP receive
flow control, recovery or actual send eligibility.

Opt-in kernel tests (register/unregister plus an isolated loopback socket):

```sh
sudo env FNCPN_TEST_BPF=1 go test ./internal/cftcp -run TestKernel -v
```

These tests do not alter production routes or the system default algorithm.
