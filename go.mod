module github.com/elven-works/connect-dual-protocol-example

// `go 1.26` is the minimum we'll compile under. connect-go v1.19+ and
// otelconnect-go v0.9+ both require Go 1.25; we pick the next minor to align
// with the latest toolchain we test against.
go 1.26

// `toolchain` pins the exact compiler/runtime this repo was developed with.
// The Go release tooling will auto-download this toolchain if the local
// `go` binary is older (see https://go.dev/doc/toolchain).
toolchain go1.26.3

require (
	buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go v1.36.11-20260415201107-50325440f8f2.1
	connectrpc.com/authn v0.2.0
	connectrpc.com/connect v1.19.2
	go.opentelemetry.io/otel/trace v1.43.0
	google.golang.org/protobuf v1.36.11
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	go.opentelemetry.io/otel v1.43.0 // indirect
)
