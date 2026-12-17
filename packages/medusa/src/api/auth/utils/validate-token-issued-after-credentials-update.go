package utils

import (
	"context"
	"time"

	"github.com/hitkey-io/medusago/packages/core/framework/src/http/middlewares"
	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
)

// credentialsUpdatedAtService is the part of the auth module the check uses.
type credentialsUpdatedAtService interface {
	GetCredentialsUpdatedAt(ctx context.Context, provider string, providerIdentity *dal.Record) *time.Time
}

// ValidateTokenIssuedAfterCredentialsUpdate mirrors
// validateTokenIssuedAfterCredentialsUpdate: it fails when the token was
// issued before the credentials of the auth identity were last updated in its
// provider, so that a password reset invalidates earlier tokens. authContext
// carries the token's iat (seconds since the epoch).
func ValidateTokenIssuedAfterCredentialsUpdate(ctx context.Context, authService credentialsUpdatedAtService, authContext *dal.Record, authIdentity *dal.Record, authProvider string) error {
	if authProvider == "" || authIdentity == nil {
		return nil
	}
	var providerIdentity *dal.Record
	identities, _ := authIdentity.Get("provider_identities")
	switch list := identities.(type) {
	case []*dal.Record:
		for _, pi := range list {
			if p, _ := pi.Get("provider"); p == authProvider {
				providerIdentity = pi
				break
			}
		}
	case []any:
		for _, x := range list {
			if pi, ok := x.(*dal.Record); ok {
				if p, _ := pi.Get("provider"); p == authProvider {
					providerIdentity = pi
					break
				}
			}
		}
	}
	if providerIdentity == nil {
		return nil
	}

	if middlewares.IsTokenIssuedBeforeCredentialsUpdate(ctx, authService, authContext, authProvider, providerIdentity) {
		return common.NewMedusaError(common.MedusaErrorTypes.UNAUTHORIZED, "The token was issued before the credentials were updated")
	}
	return nil
}
