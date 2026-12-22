package utils

import (
	"context"

	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	utilsmodulessdk "github.com/hitkey-io/medusago/packages/core/utils/src/modules-sdk"
)

// verificationService is the part of the auth module the check uses.
type verificationService interface {
	Internal(model string) *utilsmodulessdk.InternalService
}

// ValidateVerification mirrors validateVerification: whether the provider
// requires a verification for the actor type (authVerificationsPerActor), and
// the verification of the auth identity (nil: none was requested yet).
func ValidateVerification(ctx context.Context, c Resolver, actorType, authProvider string, authIdentity *dal.Record) (bool, *dal.Record, error) {
	entityType := ""
	found := false
	for _, v := range ConfigOf(c).ProjectConfig.HTTP.AuthVerificationsPerActor[actorType] {
		if v.AuthProvider == authProvider {
			entityType, found = v.EntityType, true
			break
		}
	}
	if !found {
		return false, nil, nil
	}
	var providerIdentity *dal.Record
	pis, _ := authIdentity.Get("provider_identities")
	for _, pi := range records(pis) {
		if p, _ := pi.Get("provider"); p == authProvider {
			providerIdentity = pi
			break
		}
	}
	if providerIdentity == nil {
		return false, nil, common.NewMedusaError(common.MedusaErrorTypes.NOT_FOUND, "Provider identity not found while checking verification")
	}
	svc, ok := c.Resolve(utilsmodulessdk.AUTH).(verificationService)
	if !ok {
		return true, nil, nil
	}
	f := dal.NewRecord()
	id, _ := authIdentity.Get("id")
	entityID, _ := providerIdentity.Get("entity_id")
	f.Set("auth_identity_id", id)
	f.Set("entity_id", entityID)
	f.Set("entity_type", entityType)
	list, err := svc.Internal("AuthVerification").List(ctx, f, utilsmodulessdk.FindConfig{})
	if err != nil {
		return false, nil, err
	}
	if len(list) == 0 {
		return true, nil, nil
	}
	return true, list[0], nil
}

// IsVerified reports whether the verification is completed.
func IsVerified(verification *dal.Record) bool {
	if verification == nil {
		return false
	}
	v, _ := verification.Get("verified_at")
	return v != nil
}
