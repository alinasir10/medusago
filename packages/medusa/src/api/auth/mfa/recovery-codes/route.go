// Package recoverycodes mirrors api/auth/mfa/recovery-codes.
package recoverycodes

import (
	medusahttp "github.com/hitkey-io/medusago/packages/core/framework/src/http"
	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	"github.com/hitkey-io/medusago/packages/medusa/src/api/auth/mfa"
)

// POST mirrors POST: regenerates the recovery codes.
func POST(req *medusahttp.MedusaRequest, res *medusahttp.MedusaResponse) error {
	svc := mfa.AuthService(req)
	f := dal.NewRecord()
	f.Set("auth_identity_id", mfa.AuthIdentityID(req))
	f.Set("status", "enabled")
	factors, err := svc.ListAuthMfa(req.Ctx(), f)
	if err != nil {
		return err
	}
	if len(factors) == 0 {
		return common.NewMedusaError(common.MedusaErrorTypes.NOT_ALLOWED, "Recovery codes require an enabled MFA factor")
	}
	var count *int
	if v, ok := mfa.Body(req).Get("count"); ok && v != nil {
		if n, ok := v.(float64); ok {
			c := int(n)
			count = &c
		}
	}
	// Replacing recovery codes needs a current code, so a stolen token alone
	// can't mint codes that get past MFA.
	b := mfa.Body(req)
	codes, err := svc.GenerateAuthMfaRecoveryCodes(req.Ctx(), mfa.AuthIdentityID(req), count, mfa.Str(b, "method"), mfa.Str(b, "code"))
	if err != nil {
		return err
	}
	if err := mfa.EmitRecoveryCodesGenerated(req, len(codes)); err != nil {
		return err
	}
	out := dal.NewRecord()
	out.Set("recovery_codes", mfa.CodeList(codes))
	return res.Status(200).JSON(out)
}

// Route is the route file.
var Route = medusahttp.Route{POST: POST}
