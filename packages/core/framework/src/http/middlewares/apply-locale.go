package middlewares

import (
	medusahttp "github.com/hitkey-io/medusago/packages/core/framework/src/http"
	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
)

// NormalizeLocale mirrors normalizeLocale.
func NormalizeLocale(locale string) string { return common.NormalizeLocale(locale) }

// ApplyLocale mirrors applyLocale: ?locale= (removed from the query) or the
// x-medusa-locale header.
func ApplyLocale(req *medusahttp.MedusaRequest, res *medusahttp.MedusaResponse, next medusahttp.NextFunction) error {
	if req.Query != nil {
		if v, ok := req.Query.Get("locale"); ok {
			s, ok := v.(string)
			if !ok && v != nil {
				return common.NewMedusaError(common.MedusaErrorTypes.INVALID_DATA, "Invalid locale query parameter. Expected a single string.")
			}
			if s != "" {
				req.Locale = NormalizeLocale(s)
				req.Query.Delete("locale")
				next(nil)
				return nil
			}
		}
	}
	if h := req.Header.Get("x-medusa-locale"); h != "" {
		req.Locale = NormalizeLocale(h)
	}
	next(nil)
	return nil
}
