// Package session mirrors api/auth/session/route.ts.
package session

import (
	medusahttp "github.com/hitkey-io/medusago/packages/core/framework/src/http"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	utilsmodulessdk "github.com/hitkey-io/medusago/packages/core/utils/src/modules-sdk"
	authutils "github.com/hitkey-io/medusago/packages/medusa/src/api/auth/utils"
)

// POST mirrors POST: the auth context is stored in the session.
func POST(req *medusahttp.MedusaRequest, res *medusahttp.MedusaResponse) error {
	// Read from the database, not the token, so a token issued before MFA was
	// enabled can't be turned into a session that skips MFA.
	enabled := false
	if id := req.AuthString("auth_identity_id"); id != "" {
		if svc, ok := req.Scope.Resolve(utilsmodulessdk.AUTH).(authutils.MfaFactorLister); ok {
			var err error
			if enabled, err = svc.HasEnabledMfa(req.Ctx(), id); err != nil {
				return err
			}
		}
	}
	authContext := dal.NewRecord()
	for _, k := range req.AuthContext.Keys() {
		v, _ := req.AuthContext.Get(k)
		authContext.Set(k, v)
	}
	authContext.Set("mfa_enabled", enabled)
	req.Session.Set("auth_context", authContext)
	out := dal.NewRecord()
	out.Set("user", authContext)
	return res.Status(200).JSON(out)
}

// DELETE mirrors DELETE.
func DELETE(req *medusahttp.MedusaRequest, res *medusahttp.MedusaResponse) error {
	cfg := authutils.ConfigOf(req.Scope).ProjectConfig
	name := "connect.sid"
	if cfg.SessionOptions != nil && cfg.SessionOptions.Name != "" {
		name = cfg.SessionOptions.Name
	}
	err := req.Session.Destroy()
	res.ClearCookie(name, medusahttp.CookieOptionsFromConfig(cfg.CookieOptions))
	if err != nil {
		return err
	}
	out := dal.NewRecord()
	out.Set("success", true)
	return res.JSON(out)
}

// Route is the route file.
var Route = medusahttp.Route{POST: POST, DELETE: DELETE}
