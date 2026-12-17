// Package update mirrors api/auth/[actor_type]/[auth_provider]/update.
package update

import (
	"context"

	medusahttp "github.com/hitkey-io/medusago/packages/core/framework/src/http"
	authtypes "github.com/hitkey-io/medusago/packages/core/types/src/auth"
	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	utilsmodulessdk "github.com/hitkey-io/medusago/packages/core/utils/src/modules-sdk"
	"github.com/hitkey-io/medusago/packages/core/workflows-sdk/src/utils/composer"
)

type providerUpdater interface {
	UpdateProvider(ctx context.Context, provider string, data *dal.Record) authtypes.AuthenticationResponse
}

// POST mirrors POST: updates the provider identity of the token's entity.
func POST(req *medusahttp.MedusaRequest, res *medusahttp.MedusaResponse) error {
	svc, _ := req.Scope.Resolve(utilsmodulessdk.AUTH).(providerUpdater)
	data := dal.NewRecord()
	if body, ok := req.Body.(*dal.Record); ok {
		for _, k := range body.Keys() {
			v, _ := body.Get(k)
			data.Set(k, v)
		}
	}
	// the identity the validated reset-password token was issued for
	data.Set("entity_id", req.ResetPasswordEntityID)
	r := svc.UpdateProvider(req.Ctx(), req.Params["auth_provider"], data)
	if r.Success && r.AuthIdentity != nil {
		if bus, _ := req.Scope.Resolve(utilsmodulessdk.EVENT_BUS).(composer.EventBus); bus != nil {
			ev := dal.NewRecord()
			id, _ := r.AuthIdentity.Get("id")
			ev.Set("auth_identity_id", id)
			ev.Set("provider", req.Params["auth_provider"])
			if err := bus.Emit(req.Ctx(), []composer.Message{{Name: "auth.credentials_updated", Data: ev}}); err != nil {
				return err
			}
		}
		out := dal.NewRecord()
		out.Set("success", true)
		return res.Status(200).JSON(out)
	}
	msg := r.Error
	if msg == "" {
		msg = "Unauthorized"
	}
	return common.NewMedusaError(common.MedusaErrorTypes.UNAUTHORIZED, msg)
}

// Route is the route file.
var Route = medusahttp.Route{POST: POST}
