package workflows

import (
	"github.com/hitkey-io/medusago/packages/core/core-flows/src/cart/steps"
	. "github.com/hitkey-io/medusago/packages/core/core-flows/src/cart/utils"
	commonsteps "github.com/hitkey-io/medusago/packages/core/core-flows/src/common/steps"
	taxsteps "github.com/hitkey-io/medusago/packages/core/core-flows/src/tax/steps"
	"github.com/hitkey-io/medusago/packages/core/query/src/joiner"
	"github.com/hitkey-io/medusago/packages/core/query/src/query"
	"github.com/hitkey-io/medusago/packages/core/utils/src/common"
	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	"github.com/hitkey-io/medusago/packages/core/workflows-sdk/src/utils/composer"
)

var updateTaxLinesCartFields = []string{"id", "completed_at", "currency_code", "email", "locale", "region.id", "region.automatic_taxes", "items.id", "items.variant_id", "items.product_id", "items.product_title", "items.product_description", "items.product_subtitle", "items.product_type", "items.product_type_id", "items.product_collection", "items.product_handle", "items.variant_sku", "items.variant_barcode", "items.variant_title", "items.title", "items.quantity", "items.unit_price", "items.is_giftcard", "items.tax_lines.id", "items.tax_lines.description", "items.tax_lines.code", "items.tax_lines.rate", "items.tax_lines.provider_id", "shipping_methods.tax_lines.id", "shipping_methods.tax_lines.description", "shipping_methods.tax_lines.code", "shipping_methods.tax_lines.rate", "shipping_methods.tax_lines.provider_id", "shipping_methods.shipping_option_id", "shipping_methods.amount", "shipping_methods.name", "shipping_methods.id", "customer.id", "customer.email", "customer.metadata", "customer.groups.id", "shipping_address.id", "shipping_address.address_1", "shipping_address.address_2", "shipping_address.city", "shipping_address.postal_code", "shipping_address.country_code", "shipping_address.region_code", "shipping_address.province", "shipping_address.metadata"}

// UpdateTaxLinesInput mirrors UpdateTaxLinesWorkflowInput.
type UpdateTaxLinesInput struct {
	CartID              string
	Cart                *dal.Record
	ForceTaxCalculation bool
	// ForceRefreshPaymentCollection refreshes the cart's payment collection
	// after updating the tax lines (force_refresh_payment_collection).
	ForceRefreshPaymentCollection bool
}

func fetchCart(e *composer.Execution, name, id string, fields []string, throwIfNotFound bool) (*dal.Record, error) {
	isList := false
	f := dal.NewRecord()
	f.Set("id", id)
	res, err := commonsteps.UseQueryGraphStep.Config(name, composer.StepOptions{}).Run(e, commonsteps.UseQueryGraphStepInput{
		GraphInput: query.GraphInput{Entity: "cart", Fields: fields, Filters: f},
		Options:    joiner.Options{ThrowIfKeyNotFound: throwIfNotFound},
		IsList:     &isList,
	})
	if err != nil {
		return nil, err
	}
	cart, _ := res.Data.(*dal.Record)
	return cart, nil
}

// UpdateTaxLinesWorkflow mirrors updateTaxLinesWorkflow.
var UpdateTaxLinesWorkflow = composer.CreateWorkflow("update-tax-lines",
	func(e *composer.Execution, in UpdateTaxLinesInput) (any, error) {
		cart := in.Cart
		fetched, err := composer.When(e, "should-fetch-cart", cart == nil, func() (*dal.Record, error) {
			return fetchCart(e, "fetch-cart", in.CartID, updateTaxLinesCartFields, true)
		})
		if err != nil {
			return nil, err
		}
		if cart == nil {
			cart = fetched
		}
		if _, err := steps.ValidateCartStep.Run(e, cart); err != nil {
			return nil, err
		}
		if err := acquireLock(e, Str(cart, "id"), 2, 10); err != nil {
			return nil, err
		}
		hookIn := dal.NewRecord()
		hookIn.Set("cart", cart)
		hookIn.Set("items", Get(cart, "items"))
		hookIn.Set("shipping_methods", Get(cart, "shipping_methods"))
		if _, err := composer.CreateHookWithResult(e, "setTaxLineContext", hookIn); err != nil {
			return nil, err
		}
		lines, err := taxsteps.GetItemTaxLinesStep.Run(e, taxsteps.GetItemTaxLinesInput{
			OrderOrCart:         cart,
			Items:               Records(Get(cart, "items")),
			ShippingMethods:     Records(Get(cart, "shipping_methods")),
			ForceTaxCalculation: in.ForceTaxCalculation,
		})
		if err != nil {
			return nil, err
		}
		translated, err := commonsteps.GetTranslatedTaxLinesStep.Run(e, commonsteps.GetTranslatedTaxLinesStepInput{ItemTaxLines: lines.LineItemTaxLines, ShippingTaxLines: lines.ShippingMethodsTaxLines, Locale: Str(cart, "locale")})
		if err != nil {
			return nil, err
		}
		if _, err := steps.SetTaxLinesForItemsStep.Run(e, steps.SetTaxLinesInput{Cart: cart, ItemTaxLines: translated.ItemTaxLines, ShippingTaxLines: translated.ShippingTaxLines}); err != nil {
			return nil, err
		}
		// when("should-refresh-payment-collection")
		if in.ForceRefreshPaymentCollection {
			if _, err := RefreshPaymentCollectionForCartWorkflow.RunAsStep(e, RefreshPaymentCollectionInput{CartID: Str(cart, "id")}); err != nil {
				return nil, err
			}
		}
		return nil, releaseLock(e, Str(cart, "id"))
	})

// UpdateCartPromotionsInput mirrors UpdateCartPromotionsWorkflowInput & AdditionalData.
type UpdateCartPromotionsInput struct {
	CartID                        string
	Cart                          *dal.Record
	PromoCodes                    []string
	Action                        string
	ForceRefreshPaymentCollection bool
	// SkipShippingMethodsRefresh skips refreshing the shipping methods when no
	// line item promotion adjustment changed.
	SkipShippingMethodsRefresh bool
	AdditionalData             *dal.Record
}

// UpdateCartPromotionsValidateInput mirrors updateCartPromotionsValidateInput.
var UpdateCartPromotionsValidateInput = composer.CreateStep("update-cart-promotions-validate-input",
	func(ctx composer.StepExecutionContext, in UpdateCartPromotionsInput) (composer.StepResponse[any], error) {
		if in.CartID == "" && Str(in.Cart, "id") == "" {
			return composer.StepResponse[any]{}, common.NewMedusaError(common.MedusaErrorTypes.INVALID_DATA, "Either cart_id or cart must be provided to update the cart's promotions")
		}
		return composer.NewStepResponse[any](nil), nil
	}, nil)

// UpdateCartPromotionsWorkflow mirrors updateCartPromotionsWorkflow.
var UpdateCartPromotionsWorkflow = composer.CreateWorkflow("update-cart-promotions",
	func(e *composer.Execution, in UpdateCartPromotionsInput) (*dal.Record, error) {
		if _, err := UpdateCartPromotionsValidateInput.Run(e, in); err != nil {
			return nil, err
		}
		cartID := in.CartID
		if cartID == "" {
			cartID = Str(in.Cart, "id")
		}
		if err := acquireLock(e, cartID, 2, 10); err != nil {
			return nil, err
		}
		cart := in.Cart
		fetched, err := composer.When(e, "should-fetch-cart", cart == nil, func() (*dal.Record, error) {
			return fetchCart(e, "fetch-cart", cartID, CartFieldsForRefreshSteps, false)
		})
		if err != nil {
			return nil, err
		}
		if cart == nil {
			cart = fetched
		}
		if _, err := steps.ValidateCartStep.Run(e, cart); err != nil {
			return nil, err
		}
		validateIn := dal.NewRecord()
		validateIn.Set("input", in)
		validateIn.Set("cart", cart)
		if err := composer.CreateHook(e, "validate", validateIn); err != nil {
			return nil, err
		}
		action := in.Action
		if action == "" {
			action = steps.PromotionActionAdd
		}
		codes := in.PromoCodes
		if codes == nil {
			codes = []string{}
		}
		promotionIn := dal.NewRecord()
		promotionIn.Set("cart", cart)
		promotionIn.Set("action", action)
		promotionIn.Set("promo_codes", codes)
		promotionResult, err := composer.CreateHookWithResult(e, "setPromotionContext", promotionIn)
		if err != nil {
			return nil, err
		}
		additionalContext, _ := promotionResult.(*dal.Record)
		toApply, err := steps.GetPromotionCodesToApply.Run(e, steps.PromotionCodesInput{Cart: cart, PromoCodes: codes, Action: action})
		if err != nil {
			return nil, err
		}
		adjustments, err := RefreshCartPromotionAdjustmentsWorkflow.RunAsStep(e, RefreshCartPromotionAdjustmentsInput{
			CartID: cartID, Cart: cart, PromoCodes: toApply, AdditionalPromotionContext: additionalContext,
		})
		if err != nil {
			return nil, err
		}
		// Shipping prices can depend on the discounted item total, and
		// shipping adjustments on the shipping price, so recompute once if
		// shipping changed.
		var shippingRefresh *dal.Record
		if len(Records(Get(cart, "shipping_methods"))) > 0 &&
			(!in.SkipShippingMethodsRefresh || Truthy(Get(adjustments, "has_item_adjustment_changes"))) {
			shippingRefresh, err = RefreshCartShippingMethodsWorkflow.RunAsStep(e, RefreshShippingMethodsInput{Cart: cart, AdditionalData: in.AdditionalData})
			if err != nil {
				return nil, err
			}
		}
		var recomputed *dal.Record
		if Truthy(Get(shippingRefresh, "has_changes")) {
			recomputed, err = RefreshCartPromotionAdjustmentsWorkflow.RunAsStepNamed(e, "refresh-cart-promotion-adjustments-after-shipping", RefreshCartPromotionAdjustmentsInput{
				CartID: cartID, PromoCodes: toApply, AdditionalPromotionContext: additionalContext,
			})
			if err != nil {
				return nil, err
			}
		}
		if in.ForceRefreshPaymentCollection {
			if _, err := RefreshPaymentCollectionForCartWorkflow.RunAsStep(e, RefreshPaymentCollectionInput{Cart: cart}); err != nil {
				return nil, err
			}
		}
		if err := releaseLock(e, cartID); err != nil {
			return nil, err
		}
		result := adjustments
		if recomputed != nil {
			result = recomputed
		}
		out := dal.NewRecord()
		out.Set("skipped_promo_codes", Get(result, "skipped_promo_codes"))
		return out, nil
	})

// RefreshPaymentCollectionInput mirrors RefreshPaymentCollectionForCartWorklowInput.
type RefreshPaymentCollectionInput struct {
	CartID string
	Cart   *dal.Record
}

// RefreshPaymentCollectionForCartWorkflow mirrors refreshPaymentCollectionForCartWorkflow.
var RefreshPaymentCollectionForCartWorkflow = composer.CreateWorkflow("refresh-payment-collection-for-cart",
	func(e *composer.Execution, in RefreshPaymentCollectionInput) (any, error) {
		shouldExecute := in.CartID != ""
		if in.Cart != nil {
			shouldExecute = Truthy(Get(in.Cart, "payment_collection"))
		}
		cartID := in.CartID
		if cartID == "" {
			cartID = Str(in.Cart, "id")
		}
		cart := in.Cart
		fetched, err := composer.When(e, "should-fetch-cart", shouldExecute, func() (*dal.Record, error) {
			return fetchCart(e, "fetch-cart", cartID, []string{"id", "region_id", "currency_code", "total", "raw_total", "payment_collection.id", "payment_collection.raw_amount", "payment_collection.amount", "payment_collection.currency_code", "payment_collection.payment_sessions.id"}, true)
		})
		if err != nil {
			return nil, err
		}
		if fetched != nil {
			cart = fetched
		}
		if _, err := steps.ValidateCartStep.Run(e, cart); err != nil {
			return nil, err
		}
		if err := acquireLock(e, Str(cart, "id"), 2, 10); err != nil {
			return nil, err
		}
		hookIn := dal.NewRecord()
		hookIn.Set("cart", cart)
		if err := composer.CreateHook(e, "validate", hookIn); err != nil {
			return nil, err
		}
		pc := Rec(cart, "payment_collection")
		var rawAmount any = -1
		if pc != nil && Get(pc, "raw_amount") != nil {
			rawAmount = Get(pc, "raw_amount")
		}
		update := shouldExecute
		if equalBN(rawAmount, Get(cart, "raw_total")) {
			update = Get(pc, "currency_code") != Get(cart, "currency_code")
		}
		if update {
			if err := refreshPaymentCollection(e, cart); err != nil {
				return nil, err
			}
		}
		return nil, releaseLock(e, Str(cart, "id"))
	})
