package middlewares

import (
	"context"
	"math"
	"time"

	medusahttp "github.com/hitkey-io/medusago/packages/core/framework/src/http"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	utilsmodulessdk "github.com/hitkey-io/medusago/packages/core/utils/src/modules-sdk"
)

// CredentialsUpdatedAtService is the part of the auth module the credentials
// check uses.
type CredentialsUpdatedAtService interface {
	GetCredentialsUpdatedAt(ctx context.Context, provider string, providerIdentity *dal.Record) *time.Time
}

// IsTokenIssuedBeforeCredentialsUpdate mirrors isTokenIssuedBeforeCredentialsUpdate:
// whether a token or session was issued before the credentials of its provider
// identity, such as its password, were last updated. A password reset
// invalidates earlier tokens and sessions.
func IsTokenIssuedBeforeCredentialsUpdate(ctx context.Context, authService CredentialsUpdatedAtService, authContext *dal.Record, authProvider string, providerIdentity *dal.Record) bool {
	if authProvider == "" || providerIdentity == nil {
		return false
	}
	updatedAt := authService.GetCredentialsUpdatedAt(ctx, authProvider, providerIdentity)
	if updatedAt == nil {
		return false
	}
	updatedAtSeconds := math.Floor(float64(updatedAt.UnixMilli()) / 1000)
	v, _ := authContext.Get("iat")
	var iat float64
	switch n := v.(type) {
	case float64:
		iat = n
	case int:
		iat = float64(n)
	case int64:
		iat = float64(n)
	default:
		return true
	}
	return iat < updatedAtSeconds
}

// sessionAuthService is what the session check needs from the auth module.
type sessionAuthService interface {
	CredentialsUpdatedAtService
	Internal(className string) *utilsmodulessdk.InternalService
}

// isSessionIssuedBeforeCredentialsUpdate mirrors isSessionIssuedBeforeCredentialsUpdate.
func isSessionIssuedBeforeCredentialsUpdate(req *medusahttp.MedusaRequest, authContext *dal.Record) bool {
	identityID := stringOf(authContext, "auth_identity_id")
	provider := stringOf(authContext, "auth_provider")
	if identityID == "" || provider == "" {
		return false
	}
	svc, ok := req.Scope.Resolve(utilsmodulessdk.AUTH).(sessionAuthService)
	if !ok {
		return false
	}
	f := dal.NewRecord()
	f.Set("auth_identity_id", identityID)
	f.Set("provider", provider)
	take := 1
	identities, err := svc.Internal("ProviderIdentity").List(req.Ctx(), f, utilsmodulessdk.FindConfig{Take: &take})
	if err != nil || len(identities) == 0 {
		return false
	}
	return IsTokenIssuedBeforeCredentialsUpdate(req.Ctx(), svc, authContext, provider, identities[0])
}
