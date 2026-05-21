package interceptors

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"

	"connectrpc.com/authn"
)

// NewAuthMiddleware returns an HTTP middleware that requires a bearer token
// matching `expectedToken` on every request. Rejections are produced via
// authn.Errorf so they serialise correctly across Connect, gRPC, and
// gRPC-Web (mapped to Unauthenticated).
//
// IMPORTANT: this is *HTTP* middleware, not a connect.Interceptor. authn
// is intentionally designed to run OUTSIDE the Connect interceptor chain:
// it rejects unauthorised requests before the body is parsed. That means
// no protovalidate or otel-span work is done for an unauthorised caller —
// a real performance and security win.
//
// In production, replace this static check with OIDC token validation,
// mTLS peer authentication, or a call out to an identity service. The
// shape of the wiring stays the same; only authFunc changes.
func NewAuthMiddleware(expectedToken string) *authn.Middleware {
	return authn.NewMiddleware(func(_ context.Context, req *http.Request) (any, error) {
		const prefix = "Bearer "
		header := req.Header.Get("Authorization")
		if !strings.HasPrefix(header, prefix) {
			return nil, authn.Errorf("missing bearer token")
		}
		got := header[len(prefix):]
		// Constant-time compare to defeat timing oracles. A naive `==`
		// would leak a few bytes of the token over thousands of probes.
		if subtle.ConstantTimeCompare([]byte(got), []byte(expectedToken)) != 1 {
			return nil, authn.Errorf("invalid bearer token")
		}
		// The returned value is attached to the request context and can be
		// read by RPC handlers via authn.GetInfo(ctx). For static-token auth
		// there is no meaningful identity to attach — return a placeholder.
		return "static-bearer", nil
	})
}
