# Interceptors and middleware — what runs where, and why

This directory holds the wiring that wraps every RPC handler before the
business logic runs. There are two categories — and the difference between
them is the most important teaching point of the whole package.

## 1. RPC interceptors (run *inside* the Connect framework)

Defined in `recovery.go` and `logging.go`. Each implements
`connectrpc.com/connect`'s `Interceptor` interface (`WrapUnary` +
`WrapStreamingClient` + `WrapStreamingHandler`). The server registers them
once via `connect.WithInterceptors(...)`; Connect threads each RPC through
the chain.

Two more interceptors come from libraries (no file in this directory):

- `connectrpc.com/otelconnect.NewInterceptor()` — opens an OTel span per
  RPC and records connect-status attributes on it.
- `connectrpc.com/validate.NewInterceptor()` — runs protovalidate on every
  request, mapping rule failures to `connect.CodeInvalidArgument`.

The chain order on the server is:

```
recovery → otelconnect → logging → validate → handler
```

Outermost first. Rationale:

- **`recovery` outermost** so it catches panics from every other
  interceptor, not just the handler. If `logging` panicked (it should not),
  we still want a Connect error back, not a dropped connection.
- **`otelconnect` before `logging`** so that `logging` observes the span
  that `otelconnect` placed on the context, and can stamp the W3C
  `trace_id` onto each log line. A Connect interceptor's `next` is called
  with the same ctx it received — outer wrappers never see ctx mutations
  made by inner wrappers, so `logging` MUST sit inside `otelconnect` to
  see its span. The cost (logging duration excludes the few microseconds
  of `otelconnect` setup) is negligible.
- **`validate` innermost** so the handler can trust its inputs. Any field
  the handler reads has already been bounds-checked by protovalidate's CEL.
  And because `validate` runs inside `otelconnect`, validation failures
  appear on the span attributes — you can find them in Tempo by trace_id.

## 2. HTTP middleware (runs *outside* Connect)

Defined in `auth.go`. `connectrpc.com/authn` is intentionally HTTP
middleware, not a `connect.Interceptor`. It wraps the whole `http.Handler`
in `main`, running before Connect parses the request body. Two consequences:

1. Unauthorised requests are rejected without paying for protobuf
   deserialisation or protovalidate's CEL evaluation. Cheap and safe.
2. Spans, logs, and validation never see the bad request — exactly the
   right behaviour for unauthenticated traffic.

## The full picture

```
HTTP request
  └─ top mux                                       (path routing)
      ├─ /healthz, /readyz                         (PUBLIC — k8s/LB probes carry no auth)
      └─ /                                         (everything else)
          └─ authn.Middleware                      (transport-level auth)
              └─ protected mux                     (path routing inside the auth boundary)
                  └─ NewGreeterServiceHandler(svc,
                       connect.WithInterceptors(
                         recovery,                 (outermost RPC interceptor)
                         otelconnect,              (creates the span)
                         logging,                  (observes the span — sees trace_id)
                         validate,                 (innermost — closest to handler)
                       ))
                       └─ svc.Greet/Stream/Batch/Chat  (your business logic)
```

Two non-obvious design choices in that tree:

- **`/healthz` and `/readyz` sit ABOVE the auth boundary** so Kubernetes
  liveness/readiness probes (and L7 load-balancer health checks) don't
  need to carry a bearer token. The gRPC health endpoint and reflection
  stay INSIDE the auth boundary — tooling that wants them can send the
  token explicitly.
- **`authn` is HTTP middleware, not a `connect.Interceptor`.** This is
  deliberate: authn rejects unauthorised calls before the Connect
  framework parses the request body. No protobuf deserialisation, no
  CEL evaluation, no telemetry span — cheap and safe.

If you swap `authn` for an OIDC token validator or for mTLS, only the
middleware constructor changes. Everything else in this picture stays put.
