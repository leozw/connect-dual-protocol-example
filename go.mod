module github.com/elven-works/connect-dual-protocol-example

// `go 1.26` is the minimum we'll compile under. connect-go v1.19+ and
// otelconnect-go v0.9+ both require Go 1.25; we pick the next minor to align
// with the latest toolchain we test against.
go 1.26

// `toolchain` pins the exact compiler/runtime this repo was developed with.
// The Go release tooling will auto-download this toolchain if the local
// `go` binary is older (see https://go.dev/doc/toolchain).
toolchain go1.26.3
