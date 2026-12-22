package steps

import (
	"fmt"
	"strings"

	. "github.com/hitkey-io/medusago/packages/core/core-flows/src/cart/utils"
	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	"github.com/hitkey-io/medusago/packages/core/workflows-sdk/src/utils/composer"
)

// ValidateCartShippingCountryStepInput mirrors ValidateCartShippingCountryStepInput.
type ValidateCartShippingCountryStepInput struct {
	Cart *dal.Record `json:"cart"`
}

// ValidateCartShippingCountryStepID mirrors validateCartShippingCountryStepId.
const ValidateCartShippingCountryStepID = "validate-cart-shipping-country"

// ValidateCartShippingCountryStep mirrors validateCartShippingCountryStep: the
// country of the cart's shipping address must be one of the region's countries.
var ValidateCartShippingCountryStep = composer.CreateStep(ValidateCartShippingCountryStepID,
	func(ctx composer.StepExecutionContext, in ValidateCartShippingCountryStepInput) (composer.StepResponse[any], error) {
		code := Str(Rec(in.Cart, "shipping_address"), "country_code")
		region := Rec(in.Cart, "region")
		if !IsCountryInRegion(region, code) {
			return composer.StepResponse[any]{}, CountryNotInRegionError(region, code)
		}
		return composer.NewStepResponse[any](nil), nil
	}, nil)

// IsCountryInRegion reports whether the region has the country. A missing
// country, or a region without countries, is not validated.
func IsCountryInRegion(region *dal.Record, countryCode string) bool {
	countries := Records(Get(region, "countries"))
	if countryCode == "" || len(countries) == 0 {
		return true
	}
	code := strings.ToLower(countryCode)
	for _, c := range countries {
		if strings.ToLower(Str(c, "iso_2")) == code {
			return true
		}
	}
	return false
}

// CountryNotInRegionError is the error of a country outside the region.
func CountryNotInRegionError(region *dal.Record, countryCode string) error {
	return common.NewMedusaError(common.MedusaErrorTypes.INVALID_DATA, fmt.Sprintf("Country with code %s is not within region %v", countryCode, Get(region, "name")))
}
