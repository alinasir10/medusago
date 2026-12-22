// Package verify mirrors api/auth/mfa/challenges/[id]/verify.
package verify

import (
	"fmt"

	medusahttp "github.com/hitkey-io/medusago/packages/core/framework/src/http"
	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	utilsmodulessdk "github.com/hitkey-io/medusago/packages/core/utils/src/modules-sdk"
	"github.com/hitkey-io/medusago/packages/medusa/src/api/auth/mfa"
	authutils "github.com/hitkey-io/medusago/packages/medusa/src/api/auth/utils"
)

// POST mirrors POST: completes the challenge and issues a token.
func POST(req *medusahttp.MedusaRequest, res *medusahttp.MedusaResponse) error {
	svc := mfa.AuthService(req)
	b := mfa.Body(req)
	id := req.Params["id"]
	// Only the token issued by the login that created the challenge can
	// complete it, not another login of the same identity.
	if req.AuthString("mfa_challenge_id") != id {
		return common.NewMedusaError(common.MedusaErrorTypes.NOT_FOUND, fmt.Sprintf(`MFA challenge with id "%s" was not found`, id))
	}
	identity, err := svc.Internal("AuthIdentity").Retrieve(req.Ctx(), mfa.AuthIdentityID(req), utilsmodulessdk.FindConfig{Relations: []string{"provider_identities"}})
	if err != nil {
		return err
	}
	actorType := req.AuthString("actor_type")
	authProvider := req.AuthString("auth_provider")
	// Checked before the code, so a token from before a password update can't
	// use up the code.
	if err := authutils.ValidateTokenIssuedAfterCredentialsUpdate(req.Ctx(), svc, req.AuthContext, identity, authProvider); err != nil {
		return err
	}
	if authProvider != "" {
		required, verification, err := authutils.ValidateVerification(req.Ctx(), req.Scope, actorType, authProvider, identity)
		if err != nil {
			return err
		}
		if required && !authutils.IsVerified(verification) {
			return common.NewMedusaError(common.MedusaErrorTypes.UNAUTHORIZED, "Verification is required before completing the MFA challenge")
		}
	}
	challenge, err := svc.VerifyAuthMfaChallenge(req.Ctx(), id, mfa.Str(b, "method"), mfa.Str(b, "code"), mfa.AuthIdentityID(req))
	if err != nil {
		return err
	}
	aid, _ := challenge.Get("auth_identity_id")
	if aid == nil || aid == "" {
		return common.NewMedusaError(common.MedusaErrorTypes.INVALID_DATA, "MFA challenge is missing an auth identity")
	}
	challengeProvider, _ := challenge.Get("auth_provider")
	if p, ok := challengeProvider.(string); ok && p != "" {
		found := false
		pis, _ := identity.Get("provider_identities")
		for _, x := range recordList(pis) {
			if v, _ := x.Get("provider"); v == p {
				found = true
			}
		}
		if !found {
			return common.NewMedusaError(common.MedusaErrorTypes.INVALID_DATA, fmt.Sprintf(`Auth identity does not have a provider identity for "%s"`, p))
		}
	}
	if authProvider == "" {
		authProvider, _ = challengeProvider.(string)
	}
	enabled := true
	completed, _ := challenge.Get("completed_at")
	token, err := authutils.GenerateJwtTokenForAuthIdentity(req.Ctx(), req.Scope, authutils.TokenInput{AuthIdentity: identity, ActorType: actorType, AuthProvider: authProvider, MfaEnabled: &enabled, MfaChallengeCompletedAt: completed})
	if err != nil {
		return err
	}
	out := dal.NewRecord()
	out.Set("token", token)
	return res.Status(200).JSON(out)
}

func recordList(v any) []*dal.Record {
	switch t := v.(type) {
	case []*dal.Record:
		return t
	case []any:
		var out []*dal.Record
		for _, x := range t {
			if r, ok := x.(*dal.Record); ok {
				out = append(out, r)
			}
		}
		return out
	}
	return nil
}

// Route is the route file.
var Route = medusahttp.Route{POST: POST}
