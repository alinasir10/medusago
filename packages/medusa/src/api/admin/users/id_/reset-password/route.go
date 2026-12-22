// Package resetpassword mirrors api/admin/users/[id]/reset-password.
package resetpassword

import (
	"fmt"

	authworkflows "github.com/hitkey-io/medusago/packages/core/core-flows/src/auth/workflows"
	medusahttp "github.com/hitkey-io/medusago/packages/core/framework/src/http"
	httputils "github.com/hitkey-io/medusago/packages/core/framework/src/http/utils"
	"github.com/hitkey-io/medusago/packages/core/query/src/joiner"
	"github.com/hitkey-io/medusago/packages/core/query/src/query"
	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	authutils "github.com/hitkey-io/medusago/packages/medusa/src/api/auth/utils"
)

// POST mirrors POST: a reset token for the user's emailpass identity.
func POST(req *medusahttp.MedusaRequest, res *medusahttp.MedusaResponse) error {
	id := req.Params["id"]
	f := dal.NewRecord()
	f.Set("id", id)
	user, err := httputils.RemoteQueryFirst(req.Ctx(), req.Scope, "user", f, []string{"id"})
	if err != nil {
		return err
	}
	u, _ := user.(*dal.Record)
	if u == nil {
		return common.NewMedusaError(common.MedusaErrorTypes.NOT_FOUND, fmt.Sprintf("User with id: %s was not found", id))
	}
	af := dal.NewRecord()
	metadata := dal.NewRecord()
	metadata.Set("user_id", id)
	af.Set("app_metadata", metadata)
	identities, err := httputils.QueryOf(req.Scope).Graph(req.Ctx(), query.GraphInput{Entity: "auth_identity", Fields: []string{"provider_identities.provider", "provider_identities.entity_id"}, Filters: af}, joiner.Options{})
	if err != nil {
		return err
	}
	entityID, found := emailpassEntityID(identities.Data)
	if !found {
		return common.NewMedusaError(common.MedusaErrorTypes.INVALID_DATA, fmt.Sprintf("User with id: %s has no emailpass login", id))
	}
	token, err := authworkflows.GenerateResetPasswordTokenWorkflow.Run(req.Ctx(), req.Scope, authworkflows.GenerateResetPasswordTokenInput{
		EntityID: entityID, ActorType: "user", Provider: "emailpass", Secret: authutils.ConfigOf(req.Scope).ProjectConfig.HTTP.JwtSecret,
	})
	if err != nil {
		return err
	}
	out := dal.NewRecord()
	out.Set("token", token)
	return res.Status(200).JSON(out)
}

// emailpassEntityID returns the entity id of the first emailpass provider
// identity.
func emailpassEntityID(authIdentities []any) (string, bool) {
	for _, a := range authIdentities {
		identity, _ := a.(*dal.Record)
		if identity == nil {
			continue
		}
		v, _ := identity.Get("provider_identities")
		providers, _ := v.([]any)
		for _, p := range providers {
			provider, _ := p.(*dal.Record)
			if provider == nil {
				continue
			}
			if name, _ := provider.Get("provider"); name == "emailpass" {
				entityID, _ := provider.Get("entity_id")
				return fmt.Sprint(entityID), true
			}
		}
	}
	return "", false
}

// Route is the route file.
var Route = medusahttp.Route{POST: POST}
