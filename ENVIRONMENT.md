# Environment

Every benchmark in this repository was run on the machine described below.
Posts in the series link here rather than restating the hardware.

## Toolchains

Both toolchains were installed via `golang.org/dl` and pinned explicitly.
No benchmark target relies on `GOTOOLCHAIN` auto-switching.

```
$ go1.27rc1 version
go version go1.27rc1 darwin/arm64

$ go1.26.5 version
go version go1.26.5 darwin/arm64
```

`go1.27rc1` reports the following in `$GOROOT/VERSION`:

```
go1.27rc1
time 2026-06-18T17:05:58Z
```

That timestamp is the cut from `release-branch.go1.27`. The release notes
shipped with this toolchain carried a draft warning.

## CPU

```
$ sysctl -n machdep.cpu.brand_string
Apple M4 Pro

$ sysctl -n hw.physicalcpu
14

$ sysctl -n hw.logicalcpu
14
```

Physical cores: 14. Logical cores: 14. There is no simultaneous
multithreading on this part, so the two counts match.

The 14 cores are not uniform:

```
$ sysctl -n hw.perflevel0.physicalcpu hw.perflevel1.physicalcpu
10
4

$ sysctl -n hw.perflevel0.name hw.perflevel1.name
Performance
Efficiency
```

10 performance cores and 4 efficiency cores. This matters when reading the
results: macOS may migrate a benchmark process between core types, which
widens the distribution relative to a homogeneous machine. Every comparison
in `results/` was therefore run with `-count=10` and reduced with
`benchstat`, so the reported deltas carry a confidence interval rather than
resting on a single sample. Where `benchstat` reports `~` the difference did
not reach significance, and the posts say so rather than quoting the raw
percentage.

Memory: 24 GB.

## Operating system

```
$ sw_vers
ProductName:		macOS
ProductVersion:		26.5.2
BuildVersion:		25F84

$ uname -sr
Darwin 25.5.0
```

Full kernel string:

```
Darwin Kernel Version 25.5.0: Tue Jun  9 22:28:34 PDT 2026; root:xnu-12377.121.10~1/RELEASE_ARM64_T6041 arm64
```

## Go environment

```
$ go1.27rc1 env GOARCH
arm64

$ go1.27rc1 env GOOS
darwin
```

`GOARCH=arm64`, `GOOS=darwin`.

Note that `crypto/mldsa`, the allocator changes and the `encoding/json/v2`
engine all have architecture-specific characteristics. Numbers here are
arm64 numbers. They should not be read as amd64 numbers.

## Power and thermal state

Benchmarks were run with the machine on AC power:

```
$ pmset -g batt
Now drawing from 'AC Power'
 -InternalBattery-0	100%; charged
```

Running on battery would engage power management and depress the results.

Sustained benchmark runs on a laptop chassis will thermally throttle. To keep
that from being misread as a toolchain regression, cross-version comparisons
in `make results` alternate between the two toolchains rather than running
all of one and then all of the other. Thermal drift then applies to both
sides roughly equally instead of loading entirely onto whichever ran second.

## Date

Benchmarks run: **2026-08-13** (IST).

```
$ date -u
2026-08-13 10:47:59 UTC
```
